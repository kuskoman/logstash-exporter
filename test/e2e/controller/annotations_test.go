package controller

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestUsesCredentialsFromAnnotations(t *testing.T) {
	t.Parallel()

	logstash := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	api.ApplyPod(harness.LogstashPod("logstash", "logstash-0", harness.PodIP, map[string]string{
		harness.URLAnnotation:      logstash.PodIPURL(t),
		harness.UsernameAnnotation: "monitor",
		harness.PasswordAnnotation: "s3cret",
	}))

	exporter := harness.StartController(t, api, harness.Kubernetes{}, nil)
	exporter.WaitForInstanceNames("logstash/logstash-0")

	for _, request := range logstash.Requests() {
		if !request.HasAuth || request.Username != "monitor" || request.Password != "s3cret" {
			t.Errorf("expected basic auth monitor:s3cret, got %+v", request)
		}
	}
}

func TestUsesCustomAnnotations(t *testing.T) {
	t.Parallel()

	logstash := harness.NewMockLogstashServer(t)
	api := harness.NewMockKubernetesAPI(t)
	api.ApplyPod(harness.LogstashPod("logstash", "custom", harness.PodIP, map[string]string{
		"example.com/logstash": logstash.PodIPURL(t),
		"example.com/user":     "monitor",
		"example.com/pass":     "s3cret",
	}))
	api.ApplyPod(harness.LogstashPod("logstash", "default", harness.PodIP, map[string]string{
		harness.URLAnnotation: logstash.PodIPURL(t),
	}))

	exporter := harness.StartController(t, api, harness.Kubernetes{
		URLAnnotation:      "example.com/logstash",
		UsernameAnnotation: "example.com/user",
		PasswordAnnotation: "example.com/pass",
	}, nil)
	exporter.WaitForInstanceNames("logstash/custom")

	// Both pods are in the initial list, so the default annotation would
	// have been picked up by now
	harness.Consistently(t, time.Second, func() error {
		metrics, err := exporter.Metrics()
		if err != nil {
			return err
		}
		if instances := metrics.Instances(); !slices.Equal(instances, []string{"logstash/custom"}) {
			return fmt.Errorf("expected only logstash/custom, got %v", instances)
		}
		return nil
	})

	for _, request := range logstash.Requests() {
		if request.Username != "monitor" || request.Password != "s3cret" {
			t.Errorf("expected credentials from the custom annotations, got %+v", request)
		}
	}
}
