package e2e

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests run the controller binary against a mock Kubernetes API, so
// they cover discovery from the outside: annotations in, scraped instances
// out. The kind job in CI checks the same in a real cluster.

const (
	urlAnnotation      = "logstash-exporter.io/url"
	usernameAnnotation = "logstash-exporter.io/username"
	passwordAnnotation = "logstash-exporter.io/password"

	podIP = "127.0.0.1"
)

// startController starts the controller binary with the given Kubernetes
// configuration, pointed at the mock API
func startController(t *testing.T, api *MockKubernetesAPI, kubernetes Kubernetes, cb *ConfigBuilder) *Exporter {
	t.Helper()

	kubernetes.KubeConfig = api.KubeConfig(t)
	if cb == nil {
		cb = NewConfigBuilder()
	}
	return StartExporter(t, cb.WithKubernetes(kubernetes), WithController())
}

// podIPURL returns the annotation URL for a mock Logstash server, with the
// host replaced by the $(pod_ip) placeholder
func podIPURL(t *testing.T, mock *MockLogstashServer) string {
	t.Helper()

	parsed, err := url.Parse(mock.URL())
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("http://$(pod_ip):%s", port)
}

// waitForInstances waits until exactly the given instances are scraped and up
func waitForInstances(e *Exporter, expected ...string) *Metrics {
	e.t.Helper()

	slices.Sort(expected)
	return e.WaitForMetrics(func(m *Metrics) error {
		instances := m.Instances()
		if !slices.Equal(instances, expected) {
			return fmt.Errorf("expected instances %v, got %v", expected, instances)
		}
		for _, instance := range expected {
			up, err := m.Value("logstash_info_up", map[string]string{"instance_name": instance})
			if err != nil {
				return err
			}
			if up != 1 {
				return fmt.Errorf("expected %s to be up", instance)
			}
		}
		return nil
	})
}

func boolPtr(value bool) *bool { return &value }

func TestController_DiscoversAnnotatedPodsWithDefaultSettings(t *testing.T) {
	t.Parallel()

	logstash := NewMockLogstashServer(t)
	api := NewMockKubernetesAPI(t)
	annotations := map[string]string{urlAnnotation: podIPURL(t, logstash)}

	api.ApplyPod(LogstashPod("logstash", "logstash-0", podIP, annotations))
	api.ApplyPod(LogstashPod("logstash", "not-annotated", podIP, nil))
	pending := LogstashPod("logstash", "pending", "", annotations)
	pending.Status.Phase = "Pending"
	api.ApplyPod(pending)

	// Only `enabled: true`: pod discovery is on by default
	exporter := startController(t, api, Kubernetes{}, nil)

	t.Run("scrapes_only_the_running_annotated_pod", func(t *testing.T) {
		metrics := waitForInstances(exporter, "logstash/logstash-0")
		if _, err := metrics.Value("logstash_info_node", map[string]string{
			"instance_name": "logstash/logstash-0",
			"version":       "9.5.5",
		}); err != nil {
			t.Error(err)
		}
	})

	t.Run("replaces_the_pod_ip_placeholder", func(t *testing.T) {
		if logstash.RequestCount(nodeStatsPath) == 0 {
			t.Error("expected the mock Logstash behind $(pod_ip) to be scraped")
		}
	})

	t.Run("watches_pods_in_all_namespaces_and_no_services", func(t *testing.T) {
		for _, request := range api.Requests() {
			if request.Resource == servicesResource {
				t.Errorf("expected services not to be watched by default, got %+v", request)
			}
			if request.Namespace != "" {
				t.Errorf("expected requests for all namespaces, got %+v", request)
			}
		}
	})
}

func TestController_FollowsPodLifecycle(t *testing.T) {
	t.Parallel()

	first := NewMockLogstashServer(t)
	second := NewMockLogstashServer(t)
	api := NewMockKubernetesAPI(t)
	exporter := startController(t, api, Kubernetes{}, nil)
	api.WaitForWatch(t, podsResource, "")

	annotations := map[string]string{urlAnnotation: podIPURL(t, first)}
	pod := LogstashPod("logstash", "logstash-0", "", annotations)
	pod.Status.Phase = "Pending"
	api.ApplyPod(pod)

	t.Run("discovers_a_pod_when_it_starts_running", func(t *testing.T) {
		pod.Status.Phase = "Running"
		pod.Status.PodIP = podIP
		api.ApplyPod(pod)
		waitForInstances(exporter, "logstash/logstash-0")
	})

	t.Run("discovers_more_pods", func(t *testing.T) {
		api.ApplyPod(LogstashPod("logstash", "logstash-1", podIP, annotations))
		waitForInstances(exporter, "logstash/logstash-0", "logstash/logstash-1")
	})

	t.Run("follows_a_changed_url", func(t *testing.T) {
		pod.Annotations = map[string]string{urlAnnotation: podIPURL(t, second)}
		api.ApplyPod(pod)

		Eventually(t, defaultWaitTimeout, func() error {
			if _, err := exporter.Metrics(); err != nil {
				return err
			}
			if second.RequestCount(nodeStatsPath) == 0 {
				return fmt.Errorf("the new URL was not scraped yet")
			}
			return nil
		})

		// Both pods pointed at the first server, now only logstash-1 does
		first.ResetRequests()
		if _, err := exporter.Metrics(); err != nil {
			t.Fatal(err)
		}
		if count := first.RequestCount(nodeStatsPath); count != 1 {
			t.Errorf("expected one request for logstash-1 to the old URL, got %d", count)
		}
	})

	t.Run("removes_a_pod_that_loses_its_annotation", func(t *testing.T) {
		pod.Annotations = nil
		api.ApplyPod(pod)
		waitForInstances(exporter, "logstash/logstash-1")
	})

	t.Run("removes_a_pod_that_stops_running", func(t *testing.T) {
		stopped := LogstashPod("logstash", "logstash-1", podIP, annotations)
		stopped.Status.Phase = "Failed"
		api.ApplyPod(stopped)
		waitForInstances(exporter)
	})

	t.Run("discovers_a_restarted_pod_and_removes_a_deleted_one", func(t *testing.T) {
		api.ApplyPod(LogstashPod("logstash", "logstash-1", podIP, annotations))
		waitForInstances(exporter, "logstash/logstash-1")

		api.DeletePod("logstash", "logstash-1")
		waitForInstances(exporter)
	})
}

func TestController_UsesCredentialsFromAnnotations(t *testing.T) {
	t.Parallel()

	logstash := NewMockLogstashServer(t)
	api := NewMockKubernetesAPI(t)
	api.ApplyPod(LogstashPod("logstash", "logstash-0", podIP, map[string]string{
		urlAnnotation:      podIPURL(t, logstash),
		usernameAnnotation: "monitor",
		passwordAnnotation: "s3cret",
	}))

	exporter := startController(t, api, Kubernetes{}, nil)
	waitForInstances(exporter, "logstash/logstash-0")

	for _, request := range logstash.Requests() {
		if !request.HasAuth || request.Username != "monitor" || request.Password != "s3cret" {
			t.Errorf("expected basic auth monitor:s3cret, got %+v", request)
		}
	}
}

func TestController_UsesCustomAnnotations(t *testing.T) {
	t.Parallel()

	logstash := NewMockLogstashServer(t)
	api := NewMockKubernetesAPI(t)
	api.ApplyPod(LogstashPod("logstash", "custom", podIP, map[string]string{
		"example.com/logstash": podIPURL(t, logstash),
		"example.com/user":     "monitor",
		"example.com/pass":     "s3cret",
	}))
	api.ApplyPod(LogstashPod("logstash", "default", podIP, map[string]string{
		urlAnnotation: podIPURL(t, logstash),
	}))

	exporter := startController(t, api, Kubernetes{
		URLAnnotation:      "example.com/logstash",
		UsernameAnnotation: "example.com/user",
		PasswordAnnotation: "example.com/pass",
	}, nil)
	waitForInstances(exporter, "logstash/custom")

	// Both pods are in the initial list, so the default annotation would
	// have been picked up by now
	Consistently(t, time.Second, func() error {
		metrics, err := exporter.Metrics()
		if err != nil {
			return err
		}
		if instances := metrics.Instances(); !slices.Equal(instances, []string{"logstash/custom"}) {
			return fmt.Errorf("expected only logstash/custom, got %v", instances)
		}
		return nil
	})

	for _, request := range logstash.Requests() {
		if request.Username != "monitor" || request.Password != "s3cret" {
			t.Errorf("expected credentials from the custom annotations, got %+v", request)
		}
	}
}

func TestController_DiscoversServices(t *testing.T) {
	t.Parallel()

	logstash := NewMockLogstashServer(t)
	api := NewMockKubernetesAPI(t)
	exporter := startController(t, api, Kubernetes{Pods: boolPtr(false), Services: boolPtr(true)}, nil)
	api.WaitForWatch(t, servicesResource, "")

	// The service URL is used as it is, there is no pod IP to substitute
	service := LogstashService("logstash", "logstash-api", map[string]string{urlAnnotation: logstash.URL()})

	t.Run("discovers_an_annotated_service", func(t *testing.T) {
		api.ApplyService(service)
		api.ApplyService(LogstashService("logstash", "not-annotated", nil))
		waitForInstances(exporter, "logstash/logstash-api")
	})

	t.Run("ignores_pods_when_pod_discovery_is_disabled", func(t *testing.T) {
		api.ApplyPod(LogstashPod("logstash", "logstash-0", podIP, map[string]string{urlAnnotation: podIPURL(t, logstash)}))
		for _, request := range api.Requests() {
			if request.Resource == podsResource {
				t.Errorf("expected pods not to be watched, got %+v", request)
			}
		}
	})

	t.Run("removes_a_service_that_loses_its_annotation", func(t *testing.T) {
		service.Annotations = nil
		api.ApplyService(service)
		waitForInstances(exporter)
	})

	t.Run("removes_a_deleted_service", func(t *testing.T) {
		service.Annotations = map[string]string{urlAnnotation: logstash.URL()}
		api.ApplyService(service)
		waitForInstances(exporter, "logstash/logstash-api")

		api.DeleteService("logstash", "logstash-api")
		waitForInstances(exporter)
	})
}

func TestController_WatchesOnlyConfiguredNamespaces(t *testing.T) {
	t.Parallel()

	logstash := NewMockLogstashServer(t)
	api := NewMockKubernetesAPI(t)
	annotations := map[string]string{urlAnnotation: podIPURL(t, logstash)}
	for _, namespace := range []string{"team-a", "team-b", "team-c"} {
		api.ApplyPod(LogstashPod(namespace, "logstash", podIP, annotations))
	}

	exporter := startController(t, api, Kubernetes{Namespaces: []string{"team-a", "team-b"}}, nil)
	waitForInstances(exporter, "team-a/logstash", "team-b/logstash")

	for _, request := range api.Requests() {
		if request.Namespace != "team-a" && request.Namespace != "team-b" {
			t.Errorf("expected requests only for the configured namespaces, got %+v", request)
		}
	}
}

func TestController_ScrapesStaticAndDiscoveredInstances(t *testing.T) {
	t.Parallel()

	static := NewMockLogstashServer(t)
	discovered := NewMockLogstashServer(t)
	api := NewMockKubernetesAPI(t)
	api.ApplyPod(LogstashPod("logstash", "logstash-0", podIP, map[string]string{urlAnnotation: podIPURL(t, discovered)}))

	exporter := startController(t, api, Kubernetes{},
		NewConfigBuilder().AddInstanceWith(Instance{URL: static.URL(), Name: "static"}))
	waitForInstances(exporter, "static", "logstash/logstash-0")
}

func TestController_ShutsDownGracefully(t *testing.T) {
	t.Parallel()

	logstash := NewMockLogstashServer(t)
	api := NewMockKubernetesAPI(t)
	api.ApplyPod(LogstashPod("logstash", "logstash-0", podIP, map[string]string{urlAnnotation: podIPURL(t, logstash)}))

	exporter := startController(t, api, Kubernetes{}, nil)
	waitForInstances(exporter, "logstash/logstash-0")

	if err := exporter.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	code, err := exporter.WaitForExit(shutdownTimeout)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Errorf("expected exit code 0, got %d", code)
	}
	if !strings.Contains(exporter.Logs(), "stopping Kubernetes controller") {
		t.Error("expected the controller to be stopped")
	}
	if strings.Contains(exporter.Logs(), `"level":"ERROR"`) {
		t.Error("expected a graceful shutdown to log no errors")
	}
}
