package controller

import (
	"net/url"
	"strconv"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestDiscoversServices(t *testing.T) {
	t.Parallel()

	logstash := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	exporter := harness.StartController(t, api, harness.Kubernetes{Pods: new(false), Services: new(true)}, nil)
	api.WaitForWatch(t, harness.ServicesResource, "")

	target, err := url.Parse(logstash.URL())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseInt(target.Port(), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	service := harness.LogstashService("logstash", "logstash-api", map[string]string{harness.URLAnnotation: logstash.URL()})

	service.Spec = corev1.ServiceSpec{ClusterIP: target.Hostname(), Selector: map[string]string{"app": "logstash"}, Ports: []corev1.ServicePort{{Port: int32(port)}}}
	t.Run("discovers_an_annotated_service", func(t *testing.T) {
		api.ApplyService(service)
		api.ApplyService(harness.LogstashService("logstash", "not-annotated", nil))
		exporter.WaitForInstanceNames("logstash/logstash-api")
	})

	t.Run("ignores_pods_when_pod_discovery_is_disabled", func(t *testing.T) {
		api.ApplyPod(harness.LogstashPod("logstash", "logstash-0", harness.PodIP, map[string]string{harness.URLAnnotation: logstash.PodIPURL(t)}))
		for _, request := range api.Requests() {
			if request.Resource == harness.PodsResource {
				t.Errorf("expected pods not to be watched, got %+v", request)
			}
		}
	})

	t.Run("removes_a_service_that_loses_its_annotation", func(t *testing.T) {
		service.Annotations = nil
		api.ApplyService(service)
		exporter.WaitForInstanceNames()
	})

	t.Run("removes_a_deleted_service", func(t *testing.T) {
		service.Annotations = map[string]string{harness.URLAnnotation: logstash.URL()}
		api.ApplyService(service)
		exporter.WaitForInstanceNames("logstash/logstash-api")

		api.DeleteService("logstash", "logstash-api")
		exporter.WaitForInstanceNames()
	})
}
