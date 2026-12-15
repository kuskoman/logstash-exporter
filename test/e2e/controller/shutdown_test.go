package controller

import (
	"strings"
	"syscall"
	"testing"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestShutsDownGracefully(t *testing.T) {
	t.Parallel()

	logstash := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	api.ApplyPod(harness.LogstashPod("logstash", "logstash-0", harness.PodIP, map[string]string{harness.URLAnnotation: logstash.PodIPURL(t)}))

	exporter := harness.StartController(t, api, harness.Kubernetes{}, nil)
	exporter.WaitForInstanceNames("logstash/logstash-0")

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
	if !strings.Contains(exporter.Logs(), "stopping Kubernetes controller") {
		t.Error("expected the controller to be stopped")
	}
	if strings.Contains(exporter.Logs(), `"level":"ERROR"`) {
		t.Error("expected a graceful shutdown to log no errors")
	}
}
