package nodestats

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/kuskoman/logstash-exporter/internal/fetcher/logstash_client"
	"github.com/kuskoman/logstash-exporter/internal/fetcher/responses"
	"github.com/kuskoman/logstash-exporter/internal/prometheus_helper"
)

type mockClient struct{}

func (m *mockClient) GetNodeStats(ctx context.Context) (*responses.NodeStatsResponse, error) {
	b, err := os.ReadFile("../../../fixtures/node_stats.json")
	if err != nil {
		return nil, err
	}

	var nodestats responses.NodeStatsResponse
	err = json.Unmarshal(b, &nodestats)
	if err != nil {
		return nil, err
	}

	return &nodestats, nil
}

func (m *mockClient) GetNodeInfo(ctx context.Context) (*responses.NodeInfoResponse, error) {
	return nil, nil
}

func (m *mockClient) GetEndpoint() string {
	return ""
}

func (m *mockClient) Name() string {
	return ""
}

type errorMockClient struct{}

func (m *errorMockClient) GetNodeInfo(ctx context.Context) (*responses.NodeInfoResponse, error) {
	return nil, nil
}

func (m *errorMockClient) GetNodeStats(ctx context.Context) (*responses.NodeStatsResponse, error) {
	return nil, errors.New("could not connect to instance")
}

func (m *errorMockClient) GetEndpoint() string {
	return ""
}

func (m *errorMockClient) Name() string {
	return ""
}

func TestCollectNotNil(t *testing.T) {
	t.Parallel()

	clients := []logstash_client.Client{&mockClient{}, &mockClient{}}
	collector := NewNodestatsCollector(clients)
	ch := make(chan prometheus.Metric)
	ctx := context.Background()

	go func() {
		err := collector.Collect(ctx, ch)
		if err != nil {
			t.Errorf("expected no error, got %v", err)
		}
		close(ch)
	}()

	expectedBaseMetrics := []string{
		"logstash_stats_jvm_mem_heap_committed_bytes",
		"logstash_stats_jvm_mem_heap_max_bytes",
		"logstash_stats_jvm_mem_heap_used_bytes",
		"logstash_stats_jvm_mem_heap_used_percent",
		"logstash_stats_jvm_mem_non_heap_committed_bytes",
		"logstash_stats_jvm_threads_count",
		"logstash_stats_jvm_threads_peak_count",
		"logstash_stats_jvm_uptime_millis",
		"logstash_stats_pipeline_up",
		"logstash_stats_pipeline_events_duration",
		"logstash_stats_pipeline_events_filtered",
		"logstash_stats_pipeline_events_in",
		"logstash_stats_pipeline_events_out",
		"logstash_stats_pipeline_events_queue_push_duration",
		"logstash_stats_pipeline_queue_events_count",
		"logstash_stats_pipeline_queue_events_queue_size",
		"logstash_stats_pipeline_queue_max_size_in_bytes",
		"logstash_stats_pipeline_reloads_failures",
		"logstash_stats_pipeline_reloads_successes",
		"logstash_stats_pipeline_plugin_events_in",
		"logstash_stats_pipeline_plugin_events_out",
		"logstash_stats_pipeline_plugin_events_duration",
		"logstash_stats_pipeline_plugin_events_queue_push_duration",
		"logstash_stats_pipeline_plugin_documents_successes",
		"logstash_stats_pipeline_plugin_documents_non_retryable_failures",
		"logstash_stats_pipeline_plugin_bulk_requests_errors",
		"logstash_stats_pipeline_plugin_bulk_requests_responses",
		"logstash_stats_process_cpu_percent",
		"logstash_stats_process_cpu_total_millis",
		"logstash_stats_process_cpu_load_average_1m",
		"logstash_stats_process_cpu_load_average_5m",
		"logstash_stats_process_cpu_load_average_15m",
		"logstash_stats_process_max_file_descriptors",
		"logstash_stats_process_mem_total_virtual",
		"logstash_stats_process_open_file_descriptors",
		"logstash_stats_queue_events_count",
		"logstash_stats_reload_failures",
		"logstash_stats_reload_successes",
		"logstash_stats_jvm_mem_pool_peak_used_bytes",
		"logstash_stats_jvm_mem_pool_used_bytes",
		"logstash_stats_jvm_mem_pool_peak_max_bytes",
		"logstash_stats_jvm_mem_pool_max_bytes",
		"logstash_stats_jvm_mem_pool_committed_bytes",
		"logstash_stats_jvm_gc_collection_count",
		"logstash_stats_jvm_gc_collection_time_millis_total",
		"logstash_stats_pipeline_plugin_flow_worker_millis_per_event_current",
		"logstash_stats_pipeline_plugin_flow_worker_millis_per_event_lifetime",
		"logstash_stats_pipeline_plugin_flow_worker_utilization_current",
		"logstash_stats_pipeline_plugin_flow_worker_utilization_lifetime",
		"logstash_stats_pipeline_batch_delay",
		"logstash_stats_pipeline_batch_size",
		"logstash_stats_pipeline_workers",
	}

	var foundMetrics []string
	for metric := range ch {
		if metric == nil {
			t.Error("expected metric not to be nil")
		}

		foundMetricDesc := metric.Desc().String()
		foundMetricFqName, err := prometheus_helper.ExtractFqName(foundMetricDesc)
		if err != nil {
			t.Errorf("failed to extract fqName from metric %s", foundMetricDesc)
		}

		if !slices.Contains(foundMetrics, foundMetricFqName) {
			foundMetrics = append(foundMetrics, foundMetricFqName)
		}
	}

	for _, expectedMetric := range expectedBaseMetrics {
		if !slices.Contains(foundMetrics, expectedMetric) {
			t.Errorf("expected metric %s to be found", expectedMetric)
		}
	}
}

func TestCollectsErrors(t *testing.T) {
	t.Parallel()

	testCollectorForClients := func(clients []logstash_client.Client) {
		collector := NewNodestatsCollector(clients)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()

		ch := make(chan prometheus.Metric)

		go func() {
			for range ch {
				// simulate reading from the channel
			}
		}()

		err := collector.Collect(ctx, ch)
		close(ch)

		if err == nil {
			t.Error("expected err not to be nil")
		}
	}

	t.Run("should return an error if the only client returns an error", func(t *testing.T) {
		t.Parallel()
		testCollectorForClients([]logstash_client.Client{&errorMockClient{}})
	})

	t.Run("should return an error if one of the clients returns an error", func(t *testing.T) {
		t.Parallel()
		testCollectorForClients([]logstash_client.Client{&mockClient{}, &errorMockClient{}})
	})

	t.Run("should return an error if all clients return an error", func(t *testing.T) {
		t.Parallel()
		testCollectorForClients([]logstash_client.Client{&errorMockClient{}, &errorMockClient{}})
	})
}

func TestMetricTypes(t *testing.T) {
	t.Parallel()

	collector := NewNodestatsCollector([]logstash_client.Client{&mockClient{}})
	ch := make(chan prometheus.Metric)
	go func() {
		if err := collector.Collect(context.Background(), ch); err != nil {
			t.Errorf("expected no error, got %v", err)
		}
		close(ch)
	}()

	// Logstash reports these totals since the process started, so they only
	// go up until Logstash restarts and must be counters. The queue sizes
	// are current values and must be gauges.
	expected := map[string]dto.MetricType{
		"logstash_stats_events_in":                                  dto.MetricType_COUNTER,
		"logstash_stats_events_filtered":                            dto.MetricType_COUNTER,
		"logstash_stats_events_out":                                 dto.MetricType_COUNTER,
		"logstash_stats_events_duration_millis":                     dto.MetricType_COUNTER,
		"logstash_stats_events_queue_push_duration_millis":          dto.MetricType_COUNTER,
		"logstash_stats_pipeline_events_duration":                   dto.MetricType_COUNTER,
		"logstash_stats_pipeline_events_queue_push_duration":        dto.MetricType_COUNTER,
		"logstash_stats_pipeline_plugin_events_queue_push_duration": dto.MetricType_COUNTER,
		"logstash_stats_pipeline_queue_events_count":                dto.MetricType_GAUGE,
		"logstash_stats_queue_events_count":                         dto.MetricType_GAUGE,
	}
	found := map[string]bool{}
	for metric := range ch {
		name, err := prometheus_helper.ExtractFqName(metric.Desc().String())
		if err != nil {
			t.Fatal(err)
		}
		expectedType, checked := expected[name]
		if !checked || found[name] {
			continue
		}
		found[name] = true

		var written dto.Metric
		if err := metric.Write(&written); err != nil {
			t.Fatal(err)
		}
		actualType := dto.MetricType_UNTYPED
		switch {
		case written.Counter != nil:
			actualType = dto.MetricType_COUNTER
		case written.Gauge != nil:
			actualType = dto.MetricType_GAUGE
		}
		if actualType != expectedType {
			t.Errorf("expected %s to be a %s, got %s", name, expectedType, actualType)
		}
	}
	for name := range expected {
		if !found[name] {
			t.Errorf("expected %s to be collected", name)
		}
	}
}
