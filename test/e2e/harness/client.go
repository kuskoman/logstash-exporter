package harness

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"
)

func newTestHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			// The exporter uses a self-signed certificate in TLS tests
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// URL returns the URL of the given path on the exporter
func (e *Exporter) URL(path string) string {
	return fmt.Sprintf("%s://127.0.0.1:%d%s", e.scheme, e.Port, path)
}

// Response is a fully read HTTP response
type Response struct {
	StatusCode int
	Header     http.Header
	Body       string
}

// Get requests the given path on the exporter
func (e *Exporter) Get(path string) (*Response, error) {
	return e.GetWithAuth(path, "", "")
}

// GetWithAuth requests the given path using basic authentication when a
// username is given
func (e *Exporter) GetWithAuth(path, username, password string) (*Response, error) {
	req, err := http.NewRequest(http.MethodGet, e.URL(path), nil)
	if err != nil {
		return nil, err
	}
	if username != "" {
		req.SetBasicAuth(username, password)
	}

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return &Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: string(body)}, nil
}

// Metrics fetches and parses the metrics endpoint
func (e *Exporter) Metrics() (*Metrics, error) {
	resp, err := e.Get("/metrics")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("/metrics returned %d: %s", resp.StatusCode, resp.Body)
	}
	return ParseMetrics(resp.Body)
}

// WaitForMetrics polls the metrics endpoint until check succeeds and returns
// the metrics that satisfied it
func (e *Exporter) WaitForMetrics(check func(*Metrics) error) *Metrics {
	e.t.Helper()

	var result *Metrics
	Eventually(e.t, DefaultWaitTimeout, func() error {
		metrics, err := e.Metrics()
		if err != nil {
			return err
		}
		if err := check(metrics); err != nil {
			return err
		}
		result = metrics
		return nil
	})
	return result
}

// WaitForInstances waits until metrics are exported for exactly the given
// number of Logstash instances
func (e *Exporter) WaitForInstances(count int) *Metrics {
	e.t.Helper()

	return e.WaitForMetrics(func(m *Metrics) error {
		if instances := m.Instances(); len(instances) != count {
			return fmt.Errorf("expected %d instances, got %d: %v", count, len(instances), instances)
		}
		return nil
	})
}

// WaitForInstanceNames waits until exactly the given instances are scraped
// and up
func (e *Exporter) WaitForInstanceNames(expected ...string) *Metrics {
	e.t.Helper()

	expected = slices.Sorted(slices.Values(expected))
	return e.WaitForMetrics(func(m *Metrics) error {
		instances := m.Instances()
		if !slices.Equal(instances, expected) {
			return fmt.Errorf("expected instances %v, got %v", expected, instances)
		}
		for _, instance := range expected {
			up, err := m.Value("logstash_info_up", map[string]string{"instance_name": instance})
			if err != nil {
				return err
			}
			if up != 1 {
				return fmt.Errorf("expected %s to be up", instance)
			}
		}
		return nil
	})
}
