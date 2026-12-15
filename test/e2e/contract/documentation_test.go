package contract

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"

	dto "github.com/prometheus/client_model/go"

	"gopkg.in/yaml.v2"

	"github.com/kuskoman/logstash-exporter/internal/config"
	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

// TestDocumentation checks that the documented public interface matches the
// binary
func TestDocumentation(t *testing.T) {
	t.Parallel()

	t.Run("example_config_uses_only_known_keys", func(t *testing.T) {
		t.Parallel()

		data, err := os.ReadFile(harness.RepoPath("config.example.yml"))
		if err != nil {
			t.Fatal(err)
		}
		var cfg config.Config
		if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
			t.Errorf("config.example.yml does not match the configuration: %v", err)
		}
	})

	mockLogstash := newMockLogstashWithAllMetrics(t)
	exporter := harness.StartExporter(t, harness.NewConfigBuilder().AddInstance(mockLogstash.URL()))
	metrics := exporter.WaitForInstances(1)

	exported := map[string]string{}
	for _, name := range exportedMetricNames(metrics) {
		exported[name] = strings.ToLower(metrics.Family(name).GetType().String())
	}

	t.Run("readme_lists_the_exported_metrics", func(t *testing.T) {
		documented := readmeMetrics(t)
		for name, metricType := range exported {
			if documentedType, found := documented[name]; !found {
				t.Errorf("%s is exported but missing from the metrics table in README.md", name)
			} else if documentedType != metricType {
				t.Errorf("%s is a %s, but README.md documents a %s", name, metricType, documentedType)
			}
		}
		for name := range documented {
			if _, found := exported[name]; !found {
				t.Errorf("%s is in the metrics table in README.md but not exported", name)
			}
		}
	})

	t.Run("metric_names_snapshot_lists_the_exported_metrics", func(t *testing.T) {
		// The snapshot holds the names Prometheus stores, so a summary
		// appears as its _sum and _count series
		series := map[string]bool{}
		for _, name := range exportedMetricNames(metrics) {
			for _, seriesName := range seriesNames(metrics, name) {
				series[seriesName] = true
			}
		}

		data, err := os.ReadFile(harness.RepoPath("scripts", "snapshots", "metric_names.txt"))
		if err != nil {
			t.Fatal(err)
		}
		listed := map[string]bool{}
		for _, name := range strings.Fields(string(data)) {
			listed[name] = true
			if !series[name] {
				t.Errorf("%s is in scripts/snapshots/metric_names.txt but not exported", name)
			}
		}
		for name := range series {
			if !listed[name] {
				t.Errorf("%s is exported but missing from scripts/snapshots/metric_names.txt", name)
			}
		}
	})
}

// newMockLogstashWithAllMetrics returns a mock Logstash server whose node
// stats report a successful and a failed pipeline reload. The fixtures were
// captured before any reload, and the exporter leaves out the reload
// timestamps until Logstash reports them.
func newMockLogstashWithAllMetrics(t *testing.T) *harness.MockLogstashServer {
	t.Helper()

	nodeStats := string(harness.ReadFixture(t, "node_stats.json"))
	for _, field := range []string{"last_success_timestamp", "last_failure_timestamp"} {
		null := fmt.Sprintf("%q: null", field)
		if strings.Count(nodeStats, null) != 1 {
			t.Fatalf("expected one %s in the node stats fixture", null)
		}
		nodeStats = strings.Replace(nodeStats, null, fmt.Sprintf("%q: \"2026-01-01T00:00:00.000Z\"", field), 1)
	}

	mock := harness.NewMockLogstashServer(t)
	mock.SetResponse(harness.NodeStatsPath, []byte(nodeStats))
	return mock
}

// seriesNames returns the names of the series of a metric family as
// Prometheus stores them
func seriesNames(metrics *harness.Metrics, name string) []string {
	family := metrics.Family(name)
	switch family.GetType() {
	case dto.MetricType_SUMMARY:
		names := []string{name + "_sum", name + "_count"}
		for _, metric := range family.GetMetric() {
			if len(metric.GetSummary().GetQuantile()) > 0 {
				return append(names, name)
			}
		}
		return names
	case dto.MetricType_HISTOGRAM:
		return []string{name + "_bucket", name + "_sum", name + "_count"}
	default:
		return []string{name}
	}
}

// readmeMetrics returns the metric names and types in the metrics table of
// README.md
func readmeMetrics(t *testing.T) map[string]string {
	t.Helper()

	file, err := os.Open(harness.RepoPath("README.md"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()

	metrics := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		columns := strings.Split(scanner.Text(), "|")
		if len(columns) < 4 {
			continue
		}
		name := strings.TrimSpace(columns[1])
		if strings.HasPrefix(name, "logstash_") {
			metrics[name] = strings.TrimSpace(columns[2])
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return metrics
}
