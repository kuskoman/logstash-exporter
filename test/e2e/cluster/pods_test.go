package cluster

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestDiscoversAnnotatedPodsInSeveralNamespaces(t *testing.T) {
	t.Parallel()

	client, cfg := setup(t)
	first := newNamespace(t, "pods")
	second := newNamespace(t, "pods")

	deployMockLogstash(t, first, "logstash", 2, podIPAnnotations())
	deployMockLogstash(t, second, "logstash", 2, podIPAnnotations())
	deployMockLogstash(t, first, "not-annotated", 1, nil)

	// The pod without the annotation must be running before the check, so
	// that it would have been discovered if the annotation were ignored
	expectInstances(t, cfg.controller, first, 1, func(ctx context.Context) ([]string, error) {
		if _, err := runningPods(client, first, "app=not-annotated", 1)(ctx); err != nil {
			return nil, err
		}
		return runningPods(client, first, "app=logstash", 2)(ctx)
	})
	expectInstances(t, cfg.controller, second, 1, runningPods(client, second, "app=logstash", 2))
}

func TestFollowsDeploymentChanges(t *testing.T) {
	t.Parallel()

	client, cfg := setup(t)
	namespace := newNamespace(t, "deployment")
	deployMockLogstash(t, namespace, "logstash", 1, podIPAnnotations())
	expectInstances(t, cfg.controller, namespace, 1, runningPods(client, namespace, "app=logstash", 1))

	t.Run("scale_up", func(t *testing.T) {
		updateDeployment(t, namespace, "logstash", func(d *appsv1.Deployment) { d.Spec.Replicas = new(int32(3)) })
		expectInstances(t, cfg.controller, namespace, 1, runningPods(client, namespace, "app=logstash", 3))
	})

	t.Run("rollout_restart_replaces_every_pod", func(t *testing.T) {
		before := podNames(t, namespace, "app=logstash")
		updateDeployment(t, namespace, "logstash", func(d *appsv1.Deployment) {
			if d.Spec.Template.Annotations == nil {
				d.Spec.Template.Annotations = map[string]string{}
			}
			d.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] = time.Now().Format(time.RFC3339)
		})

		expectInstances(t, cfg.controller, namespace, 1, func(ctx context.Context) ([]string, error) {
			pods, err := runningPods(client, namespace, "app=logstash", 3)(ctx)
			if err != nil {
				return nil, err
			}
			for _, pod := range pods {
				for _, old := range before {
					if pod == namespace+"/"+old {
						return nil, errorf("pod %s was not replaced yet", pod)
					}
				}
			}
			return pods, nil
		})
	})

	t.Run("scale_down", func(t *testing.T) {
		updateDeployment(t, namespace, "logstash", func(d *appsv1.Deployment) { d.Spec.Replicas = new(int32(1)) })
		expectInstances(t, cfg.controller, namespace, 1, runningPods(client, namespace, "app=logstash", 1))
	})

	t.Run("scale_to_zero", func(t *testing.T) {
		updateDeployment(t, namespace, "logstash", func(d *appsv1.Deployment) { d.Spec.Replicas = new(int32(0)) })
		expectInstances(t, cfg.controller, namespace, 1, runningPods(client, namespace, "app=logstash", 0))
	})
}

func TestRemovesDeletedPodsAndNamespaces(t *testing.T) {
	t.Parallel()

	client, cfg := setup(t)
	namespace := newNamespace(t, "delete")
	deployMockLogstash(t, namespace, "logstash", 2, podIPAnnotations())
	expectInstances(t, cfg.controller, namespace, 1, runningPods(client, namespace, "app=logstash", 2))

	t.Run("deleted_pod_is_replaced", func(t *testing.T) {
		deleted := podNames(t, namespace, "app=logstash")[0]
		if err := client.CoreV1().Pods(namespace).Delete(context.Background(), deleted, metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}

		expectInstances(t, cfg.controller, namespace, 1, func(ctx context.Context) ([]string, error) {
			pods, err := runningPods(client, namespace, "app=logstash", 2)(ctx)
			if err != nil {
				return nil, err
			}
			for _, pod := range pods {
				if pod == namespace+"/"+deleted {
					return nil, errorf("pod %s was not deleted yet", pod)
				}
			}
			return pods, nil
		})
	})

	t.Run("deleted_namespace_is_forgotten", func(t *testing.T) {
		if err := client.CoreV1().Namespaces().Delete(context.Background(), namespace, metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		expectInstances(t, cfg.controller, namespace, 1, exactly())
	})
}

func TestReportsUnreachableLogstashAsDown(t *testing.T) {
	t.Parallel()

	client, cfg := setup(t)
	namespace := newNamespace(t, "unreachable")
	// Nothing listens on this port in the pod
	deployMockLogstash(t, namespace, "logstash", 1, map[string]string{
		harness.URLAnnotation: "http://$(pod_ip):9601",
	})

	expectInstances(t, cfg.controller, namespace, 0, runningPods(client, namespace, "app=logstash", 1))
}

func TestIgnoresPodsThatAreNotRunning(t *testing.T) {
	t.Parallel()

	client, cfg := setup(t)
	namespace := newNamespace(t, "pending")
	deployMockLogstash(t, namespace, "pending", 1, podIPAnnotations(), func(d *appsv1.Deployment) {
		// No node has this label, so the pod stays pending
		d.Spec.Template.Spec.NodeSelector = map[string]string{"logstash-exporter.io/e2e": "nowhere"}
	})
	deployMockLogstash(t, namespace, "logstash", 1, podIPAnnotations())

	// Wait until the pending pod exists, so that the controller has seen it
	// when it discovers the running one
	expectInstances(t, cfg.controller, namespace, 1, func(ctx context.Context) ([]string, error) {
		pending, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "app=pending"})
		if err != nil {
			return nil, err
		}
		if len(pending.Items) != 1 || pending.Items[0].Status.Phase != corev1.PodPending {
			return nil, errorf("expected one pending pod, got %d", len(pending.Items))
		}
		return runningPods(client, namespace, "app=logstash", 1)(ctx)
	})
}
