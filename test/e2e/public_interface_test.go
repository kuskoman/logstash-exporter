package e2e

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gkampitakis/go-snaps/snaps"
	dto "github.com/prometheus/client_model/go"
	"gopkg.in/yaml.v2"

	"github.com/kuskoman/logstash-exporter/internal/config"
)

// TestPublicInterface pins what users of v2 depend on: the command-line
// flags, the configuration keys, the HTTP endpoints and the metrics. A change
// to the snapshot is a change to the public interface. After v2.0.0, renaming
// or removing anything in it is a breaking change that needs a new major
// version, and every change must be mentioned in the release notes.
//
// Update the snapshot with
// UPDATE_SNAPS=true go test ./test/e2e -run TestPublicInterface
func TestPublicInterface(t *testing.T) {
	t.Parallel()

	t.Run("flags", func(t *testing.T) {
		t.Parallel()

		for _, run := range []struct {
			name string
			run  func(*testing.T, time.Duration, ...string) RunResult
		}{
			{"exporter", RunExporter},
			{"controller", RunController},
		} {
			result := run.run(t, 10*time.Second, "-help")
			if result.ExitCode != 0 {
				t.Fatalf("%s -help exited with %d:\n%s", run.name, result.ExitCode, result.Output)
			}
			snaps.MatchSnapshot(t, run.name, normalizeUsage(result.Output))
		}
	})

	t.Run("configuration_keys", func(t *testing.T) {
		t.Parallel()

		var keys []string
		collectConfigKeys(reflect.TypeFor[config.Config](), "", &keys)
		snaps.MatchSnapshot(t, strings.Join(keys, "\n"))
	})

	t.Run("endpoints", func(t *testing.T) {
		t.Parallel()

		mockLogstash := NewMockLogstashServer(t)
		exporter := StartExporter(t, NewConfigBuilder().AddInstance(mockLogstash.URL()))

		var lines []string
		for _, path := range []string{"/", "/metrics", "/healthcheck", "/version", "/does-not-exist"} {
			resp, err := exporter.Get(path)
			if err != nil {
				t.Fatal(err)
			}
			line := strings.TrimSpace(fmt.Sprintf("GET %s: %d %s", path, resp.StatusCode, mediaType(resp.Header)))
			if location := resp.Header.Get("Location"); location != "" {
				line += " -> " + location
			}
			lines = append(lines, line)
		}
		snaps.MatchSnapshot(t, strings.Join(lines, "\n"))
	})

	t.Run("metrics", func(t *testing.T) {
		t.Parallel()

		mockLogstash := newMockLogstashWithAllMetrics(t)
		exporter := StartExporter(t, NewConfigBuilder().AddInstance(mockLogstash.URL()))
		metrics := exporter.WaitForInstances(1)

		var lines []string
		for _, name := range exportedMetricNames(metrics) {
			family := metrics.Family(name)
			lines = append(lines, fmt.Sprintf("%s %s {%s}",
				name, strings.ToLower(family.GetType().String()), strings.Join(labelNames(metrics, name), ",")))
		}
		snaps.MatchSnapshot(t, strings.Join(lines, "\n"))
	})
}

// TestDocumentation checks that the documented public interface matches the
// binary
func TestDocumentation(t *testing.T) {
	t.Parallel()

	t.Run("example_config_uses_only_known_keys", func(t *testing.T) {
		t.Parallel()

		data, err := os.ReadFile(filepath.Join("..", "..", "config.example.yml"))
		if err != nil {
			t.Fatal(err)
		}
		var cfg config.Config
		if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
			t.Errorf("config.example.yml does not match the configuration: %v", err)
		}
	})

	mockLogstash := newMockLogstashWithAllMetrics(t)
	exporter := StartExporter(t, NewConfigBuilder().AddInstance(mockLogstash.URL()))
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

		data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "snapshots", "metric_names.txt"))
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
func newMockLogstashWithAllMetrics(t *testing.T) *MockLogstashServer {
	t.Helper()

	nodeStats := string(readFixture(t, "node_stats.json"))
	for _, field := range []string{"last_success_timestamp", "last_failure_timestamp"} {
		null := fmt.Sprintf("%q: null", field)
		if strings.Count(nodeStats, null) != 1 {
			t.Fatalf("expected one %s in the node stats fixture", null)
		}
		nodeStats = strings.Replace(nodeStats, null, fmt.Sprintf("%q: \"2026-01-01T00:00:00.000Z\"", field), 1)
	}

	mock := NewMockLogstashServer(t)
	mock.SetResponse(nodeStatsPath, []byte(nodeStats))
	return mock
}

// seriesNames returns the names of the series of a metric family as
// Prometheus stores them
func seriesNames(metrics *Metrics, name string) []string {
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

// exportedMetricNames returns the names of the exporter's own metrics,
// without the Go runtime, process and promhttp metrics of the client library
func exportedMetricNames(metrics *Metrics) []string {
	var names []string
	for _, name := range metrics.Names() {
		if strings.HasPrefix(name, "logstash_") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// labelNames returns the sorted names of all labels of a metric family
func labelNames(metrics *Metrics, name string) []string {
	var names []string
	for _, metric := range metrics.Family(name).GetMetric() {
		for _, label := range metric.GetLabel() {
			if !slices.Contains(names, label.GetName()) {
				names = append(names, label.GetName())
			}
		}
	}
	slices.Sort(names)
	return names
}

// readmeMetrics returns the metric names and types in the metrics table of
// README.md
func readmeMetrics(t *testing.T) map[string]string {
	t.Helper()

	file, err := os.Open(filepath.Join("..", "..", "README.md"))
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

// collectConfigKeys lists the YAML keys of a configuration type with their
// types, e.g. "logstash.instances[].url: string"
func collectConfigKeys(typ reflect.Type, prefix string, keys *[]string) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}

	switch {
	case typ == reflect.TypeFor[time.Duration]():
		*keys = append(*keys, prefix+": duration")
	case typ.Kind() == reflect.Struct:
		for field := range typ.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			if name == "-" || !field.IsExported() {
				continue
			}
			if name == "" {
				name = strings.ToLower(field.Name)
			}
			key := name
			if prefix != "" {
				key = prefix + "." + name
			}
			collectConfigKeys(field.Type, key, keys)
		}
	case typ.Kind() == reflect.Slice && typ.Elem().Kind() != reflect.Struct && typ.Elem().Kind() != reflect.Pointer:
		*keys = append(*keys, fmt.Sprintf("%s: list of %s", prefix, typ.Elem().Kind()))
	case typ.Kind() == reflect.Slice:
		collectConfigKeys(typ.Elem(), prefix+"[]", keys)
	case typ.Kind() == reflect.Map:
		*keys = append(*keys, fmt.Sprintf("%s: map of %s to %s", prefix, typ.Key().Kind(), typ.Elem().Kind()))
	default:
		*keys = append(*keys, fmt.Sprintf("%s: %s", prefix, typ.Kind()))
	}
}

// normalizeUsage replaces the binary path in the usage line
func normalizeUsage(output string) string {
	first, rest, _ := strings.Cut(output, "\n")
	if strings.HasPrefix(first, "Usage of ") {
		first = "Usage of BINARY:"
	}
	return first + "\n" + rest
}

// mediaType returns the media type of a response without its parameters
func mediaType(header http.Header) string {
	mediaType, _, _ := strings.Cut(header.Get("Content-Type"), ";")
	return mediaType
}
