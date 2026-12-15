package contract

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/kuskoman/logstash-exporter/internal/config"
	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

// TestPublicInterface pins what users of v2 depend on: the command-line
// flags, the configuration keys, the HTTP endpoints and the metrics. A change
// to the snapshot is a change to the public interface. After v2.0.0, renaming
// or removing anything in it is a breaking change that needs a new major
// version, and every change must be mentioned in the release notes.
//
// Update the snapshot with
// UPDATE_SNAPS=true go test ./test/e2e/contract -run TestPublicInterface
func TestPublicInterface(t *testing.T) {
	t.Parallel()

	t.Run("flags", func(t *testing.T) {
		t.Parallel()

		for _, run := range []struct {
			name string
			run  func(*testing.T, time.Duration, ...string) harness.RunResult
		}{
			{"exporter", harness.RunExporter},
			{"controller", harness.RunController},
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

		mockLogstash := harness.NewMockLogstashServer(t)
		exporter := harness.StartExporter(t, harness.NewConfigBuilder().AddInstance(mockLogstash.URL()))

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
		exporter := harness.StartExporter(t, harness.NewConfigBuilder().AddInstance(mockLogstash.URL()))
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

// exportedMetricNames returns the names of the exporter's own metrics,
// without the Go runtime, process and promhttp metrics of the client library
func exportedMetricNames(metrics *harness.Metrics) []string {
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
func labelNames(metrics *harness.Metrics, name string) []string {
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
