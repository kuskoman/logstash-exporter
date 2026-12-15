package controller

import (
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

// waitForReloads waits until the binary logged the given number of reloads
func waitForReloads(t *testing.T, exporter *harness.Exporter, count int) {
	t.Helper()

	harness.Eventually(t, harness.DefaultWaitTimeout, func() error {
		if reloads := strings.Count(exporter.Logs(), "application reloaded"); reloads < count {
			return fmt.Errorf("expected %d reloads, got %d", count, reloads)
		}
		return nil
	})
}

func TestConfigReload(t *testing.T) {
	t.Parallel()

	logstash := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	annotations := map[string]string{harness.URLAnnotation: logstash.PodIPURL(t)}
	api.ApplyPod(harness.LogstashPod("logstash", "logstash-0", harness.PodIP, annotations))
	api.ApplyPod(harness.LogstashPod("other", "logstash-0", harness.PodIP, annotations))

	kubernetes := harness.Kubernetes{KubeConfig: api.KubeConfig(t), Namespaces: []string{"logstash"}}
	exporter := harness.StartExporter(t, harness.NewConfigBuilder().WithKubernetes(kubernetes),
		harness.WithController(), harness.WithWatch())
	exporter.WaitForInstanceNames("logstash/logstash-0")

	t.Run("keeps_scraping_discovered_pods", func(t *testing.T) {
		exporter.WriteConfig(harness.NewConfigBuilder().WithKubernetes(kubernetes).WithHTTPTimeout("3s"))
		waitForReloads(t, exporter, 1)

		exporter.WaitForInstanceNames("logstash/logstash-0")
	})

	t.Run("discovers_pods_added_after_the_reload", func(t *testing.T) {
		api.ApplyPod(harness.LogstashPod("logstash", "logstash-1", harness.PodIP, annotations))
		exporter.WaitForInstanceNames("logstash/logstash-0", "logstash/logstash-1")
	})

	t.Run("applies_changed_kubernetes_settings", func(t *testing.T) {
		kubernetes.Namespaces = []string{"other"}
		exporter.WriteConfig(harness.NewConfigBuilder().WithKubernetes(kubernetes))
		waitForReloads(t, exporter, 2)

		exporter.WaitForInstanceNames("other/logstash-0")
	})

	t.Run("stops_discovery_when_kubernetes_is_disabled_and_shuts_down", func(t *testing.T) {
		exporter.WriteConfig(harness.NewConfigBuilder().AddInstanceWith(harness.Instance{URL: logstash.URL(), Name: "static"}))
		waitForReloads(t, exporter, 3)
		exporter.WaitForInstanceNames("static")

		// The controller was stopped by the reload and must not be stopped again
		if err := exporter.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		code, err := exporter.WaitForExit(harness.ShutdownTimeout)
		if err != nil {
			t.Fatal(err)
		}
		if code != 0 {
			t.Errorf("expected exit code 0, got %d", code)
		}
		if strings.Contains(exporter.Logs(), "panic") {
			t.Error("expected no panic during shutdown")
		}
	})
}
