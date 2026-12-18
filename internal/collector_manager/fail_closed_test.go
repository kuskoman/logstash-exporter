package collector_manager

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kuskoman/logstash-exporter/internal/config"
)

func TestNoFallback(t *testing.T) {
	t.Parallel()
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("contacted upstream despite configuration error") }))
	defer s.Close()
	missing := t.TempDir() + "/missing"
	for _, client := range getClientsForEndpoints([]*config.LogstashInstance{
		{Host: s.URL, TLSConfig: &config.TLSClientConfig{CAFile: missing}},
		{Host: s.URL, BasicAuth: &config.ClientAuthConfig{Username: "name", PasswordFile: missing}},
	}, time.Second) {
		if _, err := client.GetNodeInfo(t.Context()); err == nil {
			t.Error("expected configuration error")
		}
	}
}
