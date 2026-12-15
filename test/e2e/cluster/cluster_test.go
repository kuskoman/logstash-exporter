package cluster

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

const (
	// waitTimeout covers pulling nothing (the images are loaded into kind),
	// scheduling, starting nginx and the next informer event
	waitTimeout  = 3 * time.Minute
	pollInterval = 2 * time.Second

	mockPort          = 9600
	mockConfigMapName = "mock-logstash"
)

// mockNginxConfig serves the Logstash API fixtures, like the mock Logstash
// server of the other e2e tests
const mockNginxConfig = `server {
    listen 9600;
    root /fixtures;
    default_type application/json;

    location = / {
        try_files /node_info.json =404;
    }
    location = /_node/stats {
        try_files /node_stats.json =404;
    }
}
`

// clusterConfig holds the settings of the cluster under test
type clusterConfig struct {
	// controller watches all namespaces, with service discovery enabled
	controller controller
	// scopedController watches only scopedNamespace
	scopedController controller
	scopedNamespace  string
	// mockImage serves the Logstash API fixtures
	mockImage string
}

func envOrDefault(name, defaultValue string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return defaultValue
}

var (
	setupOnce sync.Once
	client    kubernetes.Interface
	settings  clusterConfig
	setupErr  error
)

// setup connects to the cluster of the current kubectl context, or the one
// in KUBECONFIG
func setup(t *testing.T) (kubernetes.Interface, clusterConfig) {
	t.Helper()

	setupOnce.Do(func() {
		settings = clusterConfig{
			controller: controller{
				namespace: envOrDefault("E2E_CONTROLLER_NAMESPACE", "default"),
				release:   envOrDefault("E2E_CONTROLLER_RELEASE", "e2e-all"),
			},
			scopedController: controller{
				namespace: envOrDefault("E2E_CONTROLLER_NAMESPACE", "default"),
				release:   envOrDefault("E2E_SCOPED_CONTROLLER_RELEASE", "e2e-scoped"),
			},
			scopedNamespace: envOrDefault("E2E_SCOPED_NAMESPACE", "e2e-scoped"),
			mockImage:       envOrDefault("E2E_MOCK_IMAGE", "nginx:1.27-alpine"),
		}

		loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
			clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{})
		restConfig, err := loader.ClientConfig()
		if err != nil {
			setupErr = fmt.Errorf("failed to load the kubeconfig: %w", err)
			return
		}
		client, setupErr = kubernetes.NewForConfig(restConfig)
	})
	if setupErr != nil {
		t.Fatal(setupErr)
	}
	return client, settings
}

// controller is a controller installed from the Helm chart
type controller struct {
	namespace string
	release   string
}

// service is the name of the controller's service and deployment
func (c controller) service() string {
	return c.release + "-logstash-exporter"
}

// podSelector selects the controller's pods
func (c controller) podSelector() string {
	return "app=logstash-exporter,release=" + c.release
}

// metrics fetches the controller's metrics through the API server
func (c controller) metrics(ctx context.Context, client kubernetes.Interface) (*harness.Metrics, error) {
	body, err := client.CoreV1().Services(c.namespace).
		ProxyGet("http", c.service(), "9198", "/metrics", nil).
		DoRaw(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch the metrics of %s: %w", c.release, err)
	}
	return harness.ParseMetrics(string(body))
}

// errorf is fmt.Errorf, for conditions that are not met yet
func errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }

// instancesIn returns the scraped instances in the namespace
func instancesIn(metrics *harness.Metrics, namespace string) []string {
	var instances []string
	for _, instance := range metrics.Instances() {
		if strings.HasPrefix(instance, namespace+"/") {
			instances = append(instances, instance)
		}
	}
	return instances
}

// eventually calls condition until it returns nil, and fails the test with
// the last error after the timeout
func eventually(t *testing.T, timeout time.Duration, condition func(ctx context.Context) error) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := condition(ctx)
		cancel()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within %s: %v", timeout, err)
		}
		time.Sleep(pollInterval)
	}
}

// expectInstances waits until the controller scrapes exactly the expected
// instances in the namespace, and logstash_info_up has the given value for
// each. expected is called on every attempt, so it can follow pods that
// Kubernetes replaces.
func expectInstances(t *testing.T, ctrl controller, namespace string, up float64, expected func(ctx context.Context) ([]string, error)) {
	t.Helper()

	client, _ := setup(t)
	eventually(t, waitTimeout, func(ctx context.Context) error {
		want, err := expected(ctx)
		if err != nil {
			return err
		}
		slices.Sort(want)

		metrics, err := ctrl.metrics(ctx, client)
		if err != nil {
			return err
		}
		got := instancesIn(metrics, namespace)
		if !slices.Equal(got, want) {
			return fmt.Errorf("%s: expected instances %v in %s, got %v", ctrl.release, want, namespace, got)
		}
		for _, instance := range want {
			value, err := metrics.Value("logstash_info_up", map[string]string{"instance_name": instance})
			if err != nil {
				return err
			}
			if value != up {
				return fmt.Errorf("%s: expected logstash_info_up %v for %s, got %v", ctrl.release, up, instance, value)
			}
		}
		return nil
	})
}

// exactly returns an expectation for a fixed list of instances
func exactly(instances ...string) func(context.Context) ([]string, error) {
	return func(context.Context) ([]string, error) { return instances, nil }
}

// runningPods returns an expectation for the running pods that match the
// selector, as namespace/name. count is the number of pods to wait for, so
// that an expectation is not met while Kubernetes still creates or deletes
// pods.
func runningPods(client kubernetes.Interface, namespace, selector string, count int) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			return nil, err
		}
		var names []string
		for _, pod := range pods.Items {
			if pod.DeletionTimestamp != nil {
				// A terminating pod is still listed and may still run
				return nil, fmt.Errorf("pod %s/%s is terminating", pod.Namespace, pod.Name)
			}
			if pod.Status.Phase == corev1.PodRunning && pod.Status.PodIP != "" {
				names = append(names, pod.Namespace+"/"+pod.Name)
			}
		}
		if len(names) != count {
			return nil, fmt.Errorf("expected %d running pods for %q in %s, got %v", count, selector, namespace, names)
		}
		return names, nil
	}
}

// newNamespace creates a namespace with a generated name and the mock
// Logstash configuration. It is deleted when the test ends, unless the test
// failed, so that its state can be inspected.
func newNamespace(t *testing.T, prefix string) string {
	t.Helper()

	client, _ := setup(t)
	ctx := context.Background()
	namespace, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "e2e-" + prefix + "-"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("failed to create a namespace: %v", err)
	}
	t.Cleanup(func() { deleteNamespace(t, namespace.Name) })

	createMockConfig(t, namespace.Name)
	return namespace.Name
}

// createNamedNamespace creates a namespace with a fixed name, for the
// namespace that a controller was configured to watch
func createNamedNamespace(t *testing.T, name string) {
	t.Helper()

	client, _ := setup(t)
	_, err := client.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("failed to create namespace %s: %v", name, err)
	}
	t.Cleanup(func() { deleteNamespace(t, name) })

	createMockConfig(t, name)
}

func deleteNamespace(t *testing.T, name string) {
	if t.Failed() {
		t.Logf("keeping namespace %s of the failed test", name)
		return
	}
	client, _ := setup(t)
	err := client.CoreV1().Namespaces().Delete(context.Background(), name, metav1.DeleteOptions{})
	// A namespace that a test already deleted is gone or still terminating
	if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
		t.Errorf("failed to delete namespace %s: %v", name, err)
	}
}

func createMockConfig(t *testing.T, namespace string) {
	t.Helper()

	client, _ := setup(t)
	_, err := client.CoreV1().ConfigMaps(namespace).Create(context.Background(), &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: mockConfigMapName},
		Data: map[string]string{
			"default.conf":    mockNginxConfig,
			"node_info.json":  string(harness.ReadFixture(t, "node_info.json")),
			"node_stats.json": string(harness.ReadFixture(t, "node_stats.json")),
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("failed to create the mock Logstash configuration in %s: %v", namespace, err)
	}
}

// podIPAnnotations makes the controller scrape the mock Logstash in each pod
func podIPAnnotations() map[string]string {
	return map[string]string{harness.URLAnnotation: fmt.Sprintf("http://$(pod_ip):%d", mockPort)}
}

// deployMockLogstash creates a deployment of mock Logstash pods labelled
// app=<name>, with the given pod annotations
func deployMockLogstash(t *testing.T, namespace, name string, replicas int32, annotations map[string]string, customize ...func(*appsv1.Deployment)) {
	t.Helper()

	client, cfg := setup(t)
	labels := map[string]string{"app": name}
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: annotations},
				Spec: corev1.PodSpec{
					// Stop quickly when the test deletes or replaces pods
					TerminationGracePeriodSeconds: new(int64(1)),
					Containers: []corev1.Container{{
						Name:            "logstash",
						Image:           cfg.mockImage,
						ImagePullPolicy: corev1.PullIfNotPresent,
						Ports:           []corev1.ContainerPort{{Name: "api", ContainerPort: mockPort}},
						ReadinessProbe: &corev1.Probe{
							ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{
								Path: "/",
								Port: intstr.FromString("api"),
							}},
							PeriodSeconds: 2,
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "mock", MountPath: "/etc/nginx/conf.d/default.conf", SubPath: "default.conf"},
							{Name: "mock", MountPath: "/fixtures/node_info.json", SubPath: "node_info.json"},
							{Name: "mock", MountPath: "/fixtures/node_stats.json", SubPath: "node_stats.json"},
						},
					}},
					Volumes: []corev1.Volume{{
						Name: "mock",
						VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
							LocalObjectReference: corev1.LocalObjectReference{Name: mockConfigMapName},
						}},
					}},
				},
			},
		},
	}
	for _, apply := range customize {
		apply(deployment)
	}

	if _, err := client.AppsV1().Deployments(namespace).Create(context.Background(), deployment, metav1.CreateOptions{}); err != nil {
		t.Fatalf("failed to create deployment %s/%s: %v", namespace, name, err)
	}
}

// updateDeployment changes a deployment, retrying on conflicts with the
// deployment controller
func updateDeployment(t *testing.T, namespace, name string, change func(*appsv1.Deployment)) {
	t.Helper()

	client, _ := setup(t)
	eventually(t, 30*time.Second, func(ctx context.Context) error {
		deployment, err := client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		change(deployment)
		_, err = client.AppsV1().Deployments(namespace).Update(ctx, deployment, metav1.UpdateOptions{})
		return err
	})
}

// updateService changes a service, retrying on conflicts
func updateService(t *testing.T, namespace, name string, change func(*corev1.Service)) {
	t.Helper()

	client, _ := setup(t)
	eventually(t, 30*time.Second, func(ctx context.Context) error {
		service, err := client.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		change(service)
		_, err = client.CoreV1().Services(namespace).Update(ctx, service, metav1.UpdateOptions{})
		return err
	})
}

// podNames lists the names of the pods that match the selector
func podNames(t *testing.T, namespace, selector string) []string {
	t.Helper()

	client, _ := setup(t)
	pods, err := client.CoreV1().Pods(namespace).List(context.Background(), metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, pod := range pods.Items {
		names = append(names, pod.Name)
	}
	return names
}
