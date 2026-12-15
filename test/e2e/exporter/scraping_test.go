package exporter

import (
	"fmt"
	"testing"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestSingleInstance(t *testing.T) {
	t.Parallel()

	mockLogstash := harness.NewMockLogstashServer(t)
	exporter := harness.StartExporter(t, harness.NewConfigBuilder().AddInstance(mockLogstash.URL()))

	metrics := exporter.WaitForInstances(1)

	t.Run("exports_logstash_and_exporter_metrics", func(t *testing.T) {
		for _, name := range []string{
			"logstash_info_build",
			"logstash_info_up",
			"logstash_stats_jvm_threads_count",
			"logstash_stats_pipeline_up",
			"logstash_exporter_build_info",
			"logstash_exporter_scrape_duration_seconds",
		} {
			if !metrics.Has(name) {
				t.Errorf("expected metric %s to be exported", name)
			}
		}
	})

	t.Run("labels_metrics_with_the_instance", func(t *testing.T) {
		instances := metrics.Instances()
		if len(instances) != 1 || instances[0] != harness.InstanceName(mockLogstash.URL()) {
			t.Errorf("expected instance_name label %q, got %v", harness.InstanceName(mockLogstash.URL()), instances)
		}
	})

	t.Run("queries_both_logstash_endpoints", func(t *testing.T) {
		for _, path := range []string{harness.NodeInfoPath, harness.NodeStatsPath} {
			if mockLogstash.RequestCount(path) == 0 {
				t.Errorf("expected exporter to query %s", path)
			}
		}
	})

	t.Run("reports_successful_scrapes", func(t *testing.T) {
		for _, collector := range []string{"nodeinfo", "nodestats"} {
			count, err := metrics.Value("logstash_exporter_scrape_duration_seconds", map[string]string{
				"collector": collector,
				"result":    "success",
			})
			if err != nil {
				t.Errorf("collector %s: %v", collector, err)
				continue
			}
			if count == 0 {
				t.Errorf("expected successful scrapes for collector %s", collector)
			}
		}
	})

	t.Run("scrapes_logstash_on_every_request", func(t *testing.T) {
		before := mockLogstash.RequestCount(harness.NodeStatsPath)
		if _, err := exporter.Metrics(); err != nil {
			t.Fatal(err)
		}
		if after := mockLogstash.RequestCount(harness.NodeStatsPath); after <= before {
			t.Errorf("expected a new request to Logstash, request count stayed at %d", before)
		}
	})
}

func TestNamedInstance(t *testing.T) {
	t.Parallel()

	mockLogstash := harness.NewMockLogstashServer(t)
	exporter := harness.StartExporter(t, harness.NewConfigBuilder().AddInstanceWith(harness.Instance{
		URL:  mockLogstash.URL(),
		Name: "primary",
	}))

	exporter.WaitForMetrics(func(m *harness.Metrics) error {
		instances := m.Instances()
		if len(instances) != 1 || instances[0] != "primary" {
			return fmt.Errorf("expected instance_name label %q, got %v", "primary", instances)
		}
		return nil
	})
}

func TestMultiInstance(t *testing.T) {
	t.Parallel()

	mockLogstash1 := harness.NewMockLogstashServer(t)
	mockLogstash2 := harness.NewMockLogstashServer(t)

	exporter := harness.StartExporter(t, harness.NewConfigBuilder().
		AddInstance(mockLogstash1.URL()).
		AddInstance(mockLogstash2.URL()))

	metrics := exporter.WaitForInstances(2)

	t.Run("exports_metrics_for_each_instance", func(t *testing.T) {
		for _, mock := range []*harness.MockLogstashServer{mockLogstash1, mockLogstash2} {
			if _, err := metrics.Value("logstash_info_build", map[string]string{"instance_name": harness.InstanceName(mock.URL())}); err != nil {
				t.Errorf("instance %s: %v", mock.URL(), err)
			}
		}
	})

	t.Run("queries_every_instance", func(t *testing.T) {
		for _, mock := range []*harness.MockLogstashServer{mockLogstash1, mockLogstash2} {
			if mock.RequestCount(harness.NodeStatsPath) == 0 {
				t.Errorf("instance %s received no requests", mock.URL())
			}
		}
	})
}
