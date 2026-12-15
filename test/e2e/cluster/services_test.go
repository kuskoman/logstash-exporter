package cluster

import (
	"context"
	"fmt"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestDiscoversServices(t *testing.T) {
	t.Parallel()

	client, cfg := setup(t)
	namespace := newNamespace(t, "services")
	// The pods are not annotated: they are only reached through the service
	deployMockLogstash(t, namespace, "logstash", 2, nil)

	instance := namespace + "/logstash-api"
	annotations := map[string]string{
		harness.URLAnnotation: fmt.Sprintf("http://logstash-api.%s.svc:%d", namespace, mockPort),
	}
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "logstash-api", Annotations: annotations},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": "logstash"},
			Ports:    []corev1.ServicePort{{Name: "api", Port: mockPort, TargetPort: intstr.FromString("api")}},
		},
	}
	if _, err := client.CoreV1().Services(namespace).Create(context.Background(), service, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	t.Run("scrapes_an_annotated_service", func(t *testing.T) {
		expectInstances(t, cfg.controller, namespace, 1, exactly(instance))
	})

	t.Run("forgets_a_service_that_loses_its_annotation", func(t *testing.T) {
		updateService(t, namespace, "logstash-api", func(s *corev1.Service) { s.Annotations = nil })
		expectInstances(t, cfg.controller, namespace, 1, exactly())
	})

	t.Run("forgets_a_deleted_service", func(t *testing.T) {
		updateService(t, namespace, "logstash-api", func(s *corev1.Service) { s.Annotations = annotations })
		expectInstances(t, cfg.controller, namespace, 1, exactly(instance))

		if err := client.CoreV1().Services(namespace).Delete(context.Background(), "logstash-api", metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		expectInstances(t, cfg.controller, namespace, 1, exactly())
	})
}
