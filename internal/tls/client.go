package tls

import (
	"crypto/tls"
	"net/http"
	"time"

	"github.com/kuskoman/logstash-exporter/internal/config"
)

// ConfigureClientTLS creates a TLS configuration for a client connection.
func ConfigureClientTLS(caFile, serverName string, insecureSkipVerify bool) (*tls.Config, error) {
	tlsConfig := &tls.Config{
		InsecureSkipVerify: insecureSkipVerify,
	}

	if serverName != "" {
		tlsConfig.ServerName = serverName
	}

	if caFile != "" {
		certPool, err := LoadCertificateAuthority(caFile)
		if err != nil {
			return nil, err
		}
		tlsConfig.RootCAs = certPool
	}

	return tlsConfig, nil
}

// ConfigureHTTPClientWithTLS creates an HTTP client with TLS configuration.
func ConfigureHTTPClientWithTLS(timeout time.Duration, caFile, serverName string, insecureSkipVerify bool) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()

	tlsConfig, err := ConfigureClientTLS(caFile, serverName, insecureSkipVerify)
	if err != nil {
		return nil, err
	}

	transport.TLSClientConfig = tlsConfig

	httpClient := &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}

	return httpClient, nil
}

// ConfigureHTTPClientFromLogstashInstance creates an HTTP client from a Logstash instance configuration.
func ConfigureHTTPClientFromLogstashInstance(instance *config.LogstashInstance, timeout time.Duration) (*http.Client, error) {
	// If there's a TLS configuration, use it
	if instance.TLSConfig != nil {
		return ConfigureHTTPClientWithTLS(
			timeout,
			instance.TLSConfig.CAFile,
			instance.TLSConfig.ServerName,
			instance.TLSConfig.InsecureSkipVerify,
		)
	}

	// No TLS configuration - use default transport with default settings
	return &http.Client{
		Timeout:   timeout,
		Transport: http.DefaultTransport,
	}, nil
}

// ConfigureBasicAuth adds basic authentication to an HTTP client's transport.
// This method is for single user authentication only.
func ConfigureBasicAuth(client *http.Client, username, password string) *http.Client {
	if client == nil {
		return nil
	}

	// Create a new transport that wraps the existing one and adds basic auth
	client.CheckRedirect = RejectRedirect
	client.Transport = &basicAuthTransport{
		username:  username,
		password:  password,
		transport: client.Transport,
	}

	return client
}

// basicAuthTransport adds basic authentication to requests.
type basicAuthTransport struct {
	username  string
	password  string
	transport http.RoundTripper
}

// RoundTrip implements the http.RoundTripper interface.
func (t *basicAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Clone the request to avoid modifying the original
	req2 := req.Clone(req.Context())

	req2.SetBasicAuth(t.username, t.password)

	// Pass the request to the underlying transport
	return t.transport.RoundTrip(req2)
}

// RejectRedirect keeps authentication and requests on the configured origin.
func RejectRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// ScrapeClient preserves an unavailable target in metrics without ever
// contacting it if TLS or authentication setup failed.
func ScrapeClient(instance *config.LogstashInstance, timeout time.Duration) *http.Client {
	client, err := ConfigureHTTPClientFromLogstashInstance(instance, timeout)
	if err != nil {
		return &http.Client{Transport: failedTransport{err}}
	}
	client.CheckRedirect = RejectRedirect
	if auth := instance.BasicAuth; auth != nil {
		password, err := auth.GetPassword()
		if err != nil {
			return &http.Client{Transport: failedTransport{err}}
		}
		ConfigureBasicAuth(client, auth.Username, password)
	}
	return client
}

type failedTransport struct{ err error }

func (f failedTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }
