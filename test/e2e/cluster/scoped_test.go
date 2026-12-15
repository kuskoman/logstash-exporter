package cluster

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNamespaceScopedController(t *testing.T) {
	t.Parallel()

	client, cfg := setup(t)
	scoped := cfg.scopedNamespace
	createNamedNamespace(t, scoped)
	other := newNamespace(t, "unscoped")

	deployMockLogstash(t, scoped, "logstash", 1, podIPAnnotations())
	deployMockLogstash(t, other, "logstash", 1, podIPAnnotations())

	t.Run("scrapes_only_its_namespace", func(t *testing.T) {
		expectInstances(t, cfg.scopedController, scoped, 1, runningPods(client, scoped, "app=logstash", 1))
		// The controller that watches all namespaces sees the other pod, so
		// it is running and annotated
		expectInstances(t, cfg.controller, other, 1, runningPods(client, other, "app=logstash", 1))
		expectInstances(t, cfg.scopedController, other, 1, exactly())
	})

	t.Run("rediscovers_the_pods_after_a_controller_restart", func(t *testing.T) {
		ctrl := cfg.scopedController
		before := podNames(t, ctrl.namespace, ctrl.podSelector())
		if len(before) == 0 {
			t.Fatalf("no pods for %s", ctrl.podSelector())
		}
		for _, pod := range before {
			if err := client.CoreV1().Pods(ctrl.namespace).Delete(context.Background(), pod, metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
		}

		// Wait for a new controller pod, so that the metrics do not come from
		// the old one while it shuts down
		eventually(t, waitTimeout, func(ctx context.Context) error {
			pods, err := client.CoreV1().Pods(ctrl.namespace).List(ctx, metav1.ListOptions{LabelSelector: ctrl.podSelector()})
			if err != nil {
				return err
			}
			for _, pod := range pods.Items {
				for _, old := range before {
					if pod.Name == old {
						return errorf("controller pod %s still exists", old)
					}
				}
				if !podReady(&pod) {
					return errorf("controller pod %s is not ready", pod.Name)
				}
			}
			if len(pods.Items) == 0 {
				return errors.New("no controller pod yet")
			}
			return nil
		})

		expectInstances(t, ctrl, scoped, 1, runningPods(client, scoped, "app=logstash", 1))
	})
}

func podReady(pod *corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}
