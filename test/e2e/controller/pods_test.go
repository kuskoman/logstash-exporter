package controller

import (
	"fmt"
	"testing"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestDiscoversAnnotatedPodsWithDefaultSettings(t *testing.T) {
	t.Parallel()

	logstash := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	annotations := map[string]string{harness.URLAnnotation: logstash.PodIPURL(t)}

	api.ApplyPod(harness.LogstashPod("logstash", "logstash-0", harness.PodIP, annotations))
	api.ApplyPod(harness.LogstashPod("logstash", "not-annotated", harness.PodIP, nil))
	pending := harness.LogstashPod("logstash", "pending", "", annotations)
	pending.Status.Phase = "Pending"
	api.ApplyPod(pending)

	// Only `enabled: true`: pod discovery is on by default
	exporter := harness.StartController(t, api, harness.Kubernetes{}, nil)

	t.Run("scrapes_only_the_running_annotated_pod", func(t *testing.T) {
		metrics := exporter.WaitForInstanceNames("logstash/logstash-0")
		if _, err := metrics.Value("logstash_info_node", map[string]string{
			"instance_name": "logstash/logstash-0",
			"version":       "9.5.5",
		}); err != nil {
			t.Error(err)
		}
	})

	t.Run("replaces_the_pod_ip_placeholder", func(t *testing.T) {
		if logstash.RequestCount(harness.NodeStatsPath) == 0 {
			t.Error("expected the mock Logstash behind $(pod_ip) to be scraped")
		}
	})

	t.Run("watches_pods_in_all_namespaces_and_no_services", func(t *testing.T) {
		for _, request := range api.Requests() {
			if request.Resource == harness.ServicesResource {
				t.Errorf("expected services not to be watched by default, got %+v", request)
			}
			if request.Namespace != "" {
				t.Errorf("expected requests for all namespaces, got %+v", request)
			}
		}
	})
}

func TestFollowsPodLifecycle(t *testing.T) {
	t.Parallel()

	first := harness.NewMockLogstashServer(t)
	second := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	exporter := harness.StartController(t, api, harness.Kubernetes{}, nil)
	api.WaitForWatch(t, harness.PodsResource, "")

	annotations := map[string]string{harness.URLAnnotation: first.PodIPURL(t)}
	pod := harness.LogstashPod("logstash", "logstash-0", "", annotations)
	pod.Status.Phase = "Pending"
	api.ApplyPod(pod)

	t.Run("discovers_a_pod_when_it_starts_running", func(t *testing.T) {
		pod.Status.Phase = "Running"
		pod.Status.PodIP = harness.PodIP
		api.ApplyPod(pod)
		exporter.WaitForInstanceNames("logstash/logstash-0")
	})

	t.Run("discovers_more_pods", func(t *testing.T) {
		api.ApplyPod(harness.LogstashPod("logstash", "logstash-1", harness.PodIP, annotations))
		exporter.WaitForInstanceNames("logstash/logstash-0", "logstash/logstash-1")
	})

	t.Run("follows_a_changed_url", func(t *testing.T) {
		pod.Annotations = map[string]string{harness.URLAnnotation: second.PodIPURL(t)}
		api.ApplyPod(pod)

		harness.Eventually(t, harness.DefaultWaitTimeout, func() error {
			if _, err := exporter.Metrics(); err != nil {
				return err
			}
			if second.RequestCount(harness.NodeStatsPath) == 0 {
				return fmt.Errorf("the new URL was not scraped yet")
			}
			return nil
		})

		// Both pods pointed at the first server, now only logstash-1 does
		first.ResetRequests()
		if _, err := exporter.Metrics(); err != nil {
			t.Fatal(err)
		}
		if count := first.RequestCount(harness.NodeStatsPath); count != 1 {
			t.Errorf("expected one request for logstash-1 to the old URL, got %d", count)
		}
	})

	t.Run("removes_a_pod_that_loses_its_annotation", func(t *testing.T) {
		pod.Annotations = nil
		api.ApplyPod(pod)
		exporter.WaitForInstanceNames("logstash/logstash-1")
	})

	t.Run("removes_a_pod_that_stops_running", func(t *testing.T) {
		stopped := harness.LogstashPod("logstash", "logstash-1", harness.PodIP, annotations)
		stopped.Status.Phase = "Failed"
		api.ApplyPod(stopped)
		exporter.WaitForInstanceNames()
	})

	t.Run("discovers_a_restarted_pod_and_removes_a_deleted_one", func(t *testing.T) {
		api.ApplyPod(harness.LogstashPod("logstash", "logstash-1", harness.PodIP, annotations))
		exporter.WaitForInstanceNames("logstash/logstash-1")

		api.DeletePod("logstash", "logstash-1")
		exporter.WaitForInstanceNames()
	})
}

func TestWatchesOnlyConfiguredNamespaces(t *testing.T) {
	t.Parallel()

	logstash := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	annotations := map[string]string{harness.URLAnnotation: logstash.PodIPURL(t)}
	for _, namespace := range []string{"team-a", "team-b", "team-c"} {
		api.ApplyPod(harness.LogstashPod(namespace, "logstash", harness.PodIP, annotations))
	}

	exporter := harness.StartController(t, api, harness.Kubernetes{Namespaces: []string{"team-a", "team-b"}}, nil)
	exporter.WaitForInstanceNames("team-a/logstash", "team-b/logstash")

	for _, request := range api.Requests() {
		if request.Namespace != "team-a" && request.Namespace != "team-b" {
			t.Errorf("expected requests only for the configured namespaces, got %+v", request)
		}
	}
}

func TestScrapesStaticAndDiscoveredInstances(t *testing.T) {
	t.Parallel()

	static := harness.NewMockLogstashServer(t)
	discovered := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	api.ApplyPod(harness.LogstashPod("logstash", "logstash-0", harness.PodIP, map[string]string{harness.URLAnnotation: discovered.PodIPURL(t)}))

	exporter := harness.StartController(t, api, harness.Kubernetes{},
		harness.NewConfigBuilder().AddInstanceWith(harness.Instance{URL: static.URL(), Name: "static"}))
	exporter.WaitForInstanceNames("static", "logstash/logstash-0")
}
