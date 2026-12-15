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

// camelCaseConfig uses the key names of the v2 pre-releases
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

func TestRenamedKeys(t *testing.T) {
	t.Parallel()

	t.Run("loads_the_snake_case_keys", func(t *testing.T) {
		t.Parallel()
		assertRenamedSettings(t, loadConfigFromString(t, snakeCaseConfig))
	})

	t.Run("still_loads_the_deprecated_camel_case_keys", func(t *testing.T) {
		t.Parallel()
		assertRenamedSettings(t, loadConfigFromString(t, camelCaseConfig))
	})

	t.Run("prefers_the_new_key_when_both_are_set", func(t *testing.T) {
		t.Parallel()

		config := loadConfigFromString(t, "logstash:\n  httpTimeout: 9s\n  http_timeout: 5s\n")
		if config.Logstash.HttpTimeout != 5*time.Second {
			t.Errorf("expected http_timeout to win, got %v", config.Logstash.HttpTimeout)
		}
	})

	t.Run("renames_nothing_in_unrelated_sections", func(t *testing.T) {
		t.Parallel()

		renamed, err := renameDeprecatedKeys([]byte("server:\n  httpTimeout: 5s\n"))
		if err != nil {
			t.Fatal(err)
		}
		if string(renamed) != "server:\n  httpTimeout: 5s\n" {
			t.Errorf("expected the content to be unchanged, got %q", renamed)
		}
	})
}
