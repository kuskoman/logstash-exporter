package exporter

import (
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

const cliTimeout = 10 * time.Second

func TestCLIFlags(t *testing.T) {
	t.Parallel()

	t.Run("version_prints_the_version_and_exits", func(t *testing.T) {
		t.Parallel()

		result := harness.RunExporter(t, cliTimeout, "-version")
		if result.ExitCode != 0 {
			t.Errorf("expected exit code 0, got %d\n%s", result.ExitCode, result.Output)
		}
		if strings.TrimSpace(result.Output) == "" {
			t.Error("expected the version to be printed")
		}
	})

	t.Run("help_lists_the_flags_and_exits", func(t *testing.T) {
		t.Parallel()

		result := harness.RunExporter(t, cliTimeout, "-help")
		if result.ExitCode != 0 {
			t.Errorf("expected exit code 0, got %d\n%s", result.ExitCode, result.Output)
		}
		for _, flag := range []string{"-config", "-watch", "-version", "-help"} {
			if !strings.Contains(result.Output, flag) {
				t.Errorf("expected help to describe %s, got:\n%s", flag, result.Output)
			}
		}
	})

	t.Run("unknown_flag_fails", func(t *testing.T) {
		t.Parallel()

		result := harness.RunExporter(t, cliTimeout, "-does-not-exist")
		if result.ExitCode == 0 {
			t.Errorf("expected a non-zero exit code for an unknown flag\n%s", result.Output)
		}
		if !strings.Contains(result.Output, "does-not-exist") {
			t.Errorf("expected the error to name the unknown flag, got:\n%s", result.Output)
		}
	})
}

func TestGracefulShutdown(t *testing.T) {
	t.Parallel()

	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(signal.String(), func(t *testing.T) {
			t.Parallel()

			mockLogstash := harness.NewMockLogstashServer(t)
			exporter := harness.StartExporter(t, harness.NewConfigBuilder().AddInstance(mockLogstash.URL()), harness.WithWatch())
			exporter.WaitForInstances(1)

			if err := exporter.Signal(signal); err != nil {
				t.Fatal(err)
			}

			code, err := exporter.WaitForExit(harness.ShutdownTimeout)
			if err != nil {
				t.Fatal(err)
			}
			if code != 0 {
				t.Errorf("expected exit code 0 after %s, got %d", signal, code)
			}
			if !strings.Contains(exporter.Logs(), "shutting down") {
				t.Errorf("expected the exporter to log its shutdown")
			}
			if strings.Contains(exporter.Logs(), `"level":"ERROR"`) {
				t.Errorf("expected a graceful shutdown to log no errors")
			}
			if _, err := exporter.Get("/version"); err == nil {
				t.Error("expected the server to stop after shutdown")
			}
		})
	}
}
