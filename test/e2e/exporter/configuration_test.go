package exporter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestInvalidConfiguration(t *testing.T) {
	t.Parallel()

	t.Run("missing_config_file_fails", func(t *testing.T) {
		t.Parallel()

		missing := filepath.Join(t.TempDir(), "missing.yml")
		result := harness.RunExporter(t, cliTimeout, "-config", missing)
		if result.ExitCode == 0 {
			t.Errorf("expected a non-zero exit code\n%s", result.Output)
		}
		if !strings.Contains(result.Output, "missing.yml") {
			t.Errorf("expected the error to name the missing file, got:\n%s", result.Output)
		}
	})

	t.Run("invalid_yaml_fails", func(t *testing.T) {
		t.Parallel()

		configPath := harness.WriteConfigFile(t, "logstash: [this is not valid")
		result := harness.RunExporter(t, cliTimeout, "-config", configPath)
		if result.ExitCode == 0 {
			t.Errorf("expected a non-zero exit code\n%s", result.Output)
		}
		if !strings.Contains(result.Output, "yaml") {
			t.Errorf("expected a YAML error, got:\n%s", result.Output)
		}
	})

	t.Run("kubernetes_discovery_without_the_controller_fails", func(t *testing.T) {
		t.Parallel()

		configPath := harness.WriteConfigFile(t, "kubernetes:\n  enabled: true\n")
		result := harness.RunExporter(t, cliTimeout, "-config", configPath)
		if result.ExitCode != 1 {
			t.Errorf("expected exit code 1, got %d", result.ExitCode)
		}
		if !strings.Contains(result.Output, "logstash-exporter-controller") {
			t.Errorf("expected the error to point to the controller, got:\n%s", result.Output)
		}
	})

	t.Run("port_already_in_use_fails", func(t *testing.T) {
		t.Parallel()

		mockLogstash := harness.NewMockLogstashServer(t)
		running := harness.StartExporter(t, harness.NewConfigBuilder().AddInstance(mockLogstash.URL()))

		configPath := harness.WriteConfigFile(t, harness.NewConfigBuilder().
			AddInstance(mockLogstash.URL()).
			WithServerPort(running.Port).
			Build())
		result := harness.RunExporter(t, cliTimeout, "-config", configPath)
		if result.ExitCode == 0 {
			t.Errorf("expected a non-zero exit code\n%s", result.Output)
		}
		if !strings.Contains(result.Output, "address already in use") {
			t.Errorf("expected an address in use error, got:\n%s", result.Output)
		}
	})
}

func TestConfigurationSources(t *testing.T) {
	t.Parallel()

	t.Run("config_location_from_environment", func(t *testing.T) {
		t.Parallel()

		mockLogstash := harness.NewMockLogstashServer(t)
		port, err := harness.GetFreePort()
		if err != nil {
			t.Fatal(err)
		}
		configPath := harness.WriteConfigFile(t, harness.NewConfigBuilder().
			AddInstance(mockLogstash.URL()).
			WithServerPort(port).
			Build())

		// Start without -config so the location comes from the environment
		exporter := harness.LaunchExporter(t, "", port, harness.WithEnv("EXPORTER_CONFIG_LOCATION="+configPath))
		if err := exporter.WaitUntilServing(); err != nil {
			t.Fatalf("exporter did not start: %v\n%s", err, exporter.Logs())
		}

		exporter.WaitForInstances(1)
	})

	t.Run("removed_keys_are_ignored", func(t *testing.T) {
		t.Parallel()

		mockLogstash := harness.NewMockLogstashServer(t)
		configPath := filepath.Join(t.TempDir(), "config.yml")

		// servers and httpTimeout were removed before v2.0.0. Configurations
		// that still set them must load, without applying them.
		exporter := harness.StartExporterWithConfigFile(t, configPath, func(port int) {
			config := harness.NewConfigBuilder().AddInstance(mockLogstash.URL()).WithServerPort(port).Build()
			config = strings.Replace(config, "logstash:\n", "logstash:\n  servers:\n  - url: http://removed:9600\n  httpTimeout: 1ms\n", 1)
			if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
				t.Fatal(err)
			}
		})

		metrics := exporter.WaitForInstances(1)
		up, err := metrics.Value("logstash_info_up", map[string]string{"instance_name": harness.InstanceName(mockLogstash.URL())})
		if err != nil {
			t.Fatal(err)
		}
		if up != 1 {
			t.Error("expected the instance to be scraped with the default timeout, not the removed httpTimeout")
		}
	})

	t.Run("empty_config_file_uses_defaults", func(t *testing.T) {
		t.Parallel()

		// The default port 9198 may be taken on the machine running the
		// tests, so only check that the defaults are applied.
		configPath := harness.WriteConfigFile(t, "")
		exporter := harness.LaunchExporter(t, configPath, 9198)

		harness.Eventually(t, harness.StartupTimeout, func() error {
			logs := exporter.Logs()
			if strings.Contains(logs, "port=9198") || strings.Contains(logs, "address already in use") {
				return nil
			}
			return fmt.Errorf("exporter did not try the default port yet")
		})
	})
}
