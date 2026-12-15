package harness

import (
	"fmt"
	"net"
	"net/url"
	"testing"
)

// Default annotations of the Kubernetes controller
const (
	URLAnnotation      = "logstash-exporter.io/url"
	UsernameAnnotation = "logstash-exporter.io/username"
	PasswordAnnotation = "logstash-exporter.io/password"
)

// PodIP is the IP of the pods in the mock Kubernetes API. Annotation URLs
// with $(pod_ip) then point at mock Logstash servers on the same machine.
const PodIP = "127.0.0.1"

// StartController starts the controller binary with the given Kubernetes
// configuration, pointed at the mock API. cb may be nil.
func StartController(t *testing.T, api *MockKubernetesAPI, kubernetes Kubernetes, cb *ConfigBuilder) *Exporter {
	t.Helper()

	kubernetes.KubeConfig = api.KubeConfig(t)
	if cb == nil {
		cb = NewConfigBuilder()
	}
	return StartExporter(t, cb.WithKubernetes(kubernetes), WithController())
}

// PodIPURL returns the annotation URL of the mock Logstash server, with the
// host replaced by the $(pod_ip) placeholder
func (m *MockLogstashServer) PodIPURL(t *testing.T) string {
	t.Helper()

	parsed, err := url.Parse(m.URL())
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("http://$(pod_ip):%s", port)
}
