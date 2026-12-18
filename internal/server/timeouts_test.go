package server

import (
	"github.com/kuskoman/logstash-exporter/internal/config"
	"testing"
	"time"
)

func TestSafeTimeouts(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.Logstash.HttpTimeout = time.Minute
	s := NewAppServer(cfg)
	if s.ReadHeaderTimeout <= 0 || s.ReadTimeout <= 0 || s.IdleTimeout <= 0 || s.WriteTimeout <= cfg.Logstash.HttpTimeout {
		t.Error("missing or too short server timeout")
	}
}
