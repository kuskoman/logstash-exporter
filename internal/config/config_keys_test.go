package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const snakeCaseConfig = `
logstash:
  http_timeout: 5s
kubernetes:
  enabled: true
  kubeconfig: /etc/kube/config
  resync_period: 1m
  scrape_interval: 30s
  logstash_url_annotation: example.com/url
  logstash_username_annotation: example.com/user
  logstash_password_annotation: example.com/pass
  resources:
    pods:
      annotation_prefix: example.com/pods
    services:
      annotation_prefix: example.com/services
`

// camelCaseConfig uses the key names of the v2 pre-releases, which were
// removed. Like other unknown keys, they are ignored.
const camelCaseConfig = `
logstash:
  httpTimeout: 5s
kubernetes:
  enabled: true
  kubeConfig: /etc/kube/config
  resyncPeriod: 1m
  scrapeInterval: 30s
  logstashURLAnnotation: example.com/url
  logstashUsernameAnnotation: example.com/user
  logstashPasswordAnnotation: example.com/pass
  resources:
    pods:
      annotationPrefix: example.com/pods
    services:
      annotationPrefix: example.com/services
`

func loadConfigFromString(t *testing.T, content string) *Config {
	t.Helper()

	location := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(location, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	config, err := GetConfig(location)
	if err != nil {
		t.Fatalf("got an error %v", err)
	}
	return config
}

func assertRenamedSettings(t *testing.T, config *Config) {
	t.Helper()

	k := config.Kubernetes
	checks := []struct {
		name     string
		actual   any
		expected any
	}{
		{"logstash.http_timeout", config.Logstash.HttpTimeout, 5 * time.Second},
		{"kubernetes.kubeconfig", k.KubeConfig, "/etc/kube/config"},
		{"kubernetes.resync_period", k.ResyncPeriod, time.Minute},
		{"kubernetes.scrape_interval", k.ScrapeInterval, 30 * time.Second},
		{"kubernetes.logstash_url_annotation", k.LogstashURLAnnotation, "example.com/url"},
		{"kubernetes.logstash_username_annotation", k.LogstashUsernameAnnotation, "example.com/user"},
		{"kubernetes.logstash_password_annotation", k.LogstashPasswordAnnotation, "example.com/pass"},
		{"kubernetes.resources.pods.annotation_prefix", k.Resources.Pods.AnnotationPrefix, "example.com/pods"},
		{"kubernetes.resources.services.annotation_prefix", k.Resources.Services.AnnotationPrefix, "example.com/services"},
	}
	for _, check := range checks {
		if check.actual != check.expected {
			t.Errorf("expected %s to be %v, got %v", check.name, check.expected, check.actual)
		}
	}
	// Renaming must not drop the settings next to the renamed keys
	if !k.Resources.Pods.Enabled {
		t.Error("expected pod discovery to stay enabled by default")
	}
}

func TestConfigKeys(t *testing.T) {
	t.Parallel()

	t.Run("loads_the_snake_case_keys", func(t *testing.T) {
		t.Parallel()
		assertRenamedSettings(t, loadConfigFromString(t, snakeCaseConfig))
	})

	t.Run("ignores_the_removed_camel_case_keys", func(t *testing.T) {
		t.Parallel()

		config := loadConfigFromString(t, camelCaseConfig)
		defaults := DefaultKubernetesConfig()
		if config.Logstash.HttpTimeout != defaultHttpTimeout {
			t.Errorf("expected the default http timeout, got %v", config.Logstash.HttpTimeout)
		}
		if config.Kubernetes.ResyncPeriod != defaults.ResyncPeriod {
			t.Errorf("expected the default resync period, got %v", config.Kubernetes.ResyncPeriod)
		}
		if config.Kubernetes.LogstashURLAnnotation != defaults.LogstashURLAnnotation {
			t.Errorf("expected the default URL annotation, got %v", config.Kubernetes.LogstashURLAnnotation)
		}
		if config.Kubernetes.KubeConfig != "" {
			t.Errorf("expected no kubeconfig, got %v", config.Kubernetes.KubeConfig)
		}
	})

	t.Run("ignores_the_removed_servers_key", func(t *testing.T) {
		t.Parallel()

		config := loadConfigFromString(t, "logstash:\n  servers:\n    - url: http://removed:9600\n")
		if len(config.Logstash.Instances) != 1 || config.Logstash.Instances[0].Host != defaultLogstashURL {
			t.Errorf("expected only the default instance, got %v", config.Logstash.Instances)
		}
	})
}
