package server

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kuskoman/logstash-exporter/internal/config"
	"github.com/kuskoman/logstash-exporter/internal/tls"
)

func getHealthCheck(instances []*config.LogstashInstance, timeout time.Duration) http.HandlerFunc {
	clients := make([]*http.Client, len(instances))
	for i, instance := range instances {
		clients[i] = tls.ScrapeClient(instance, timeout)
	}
	var mu sync.Mutex
	var expires time.Time
	var healthy bool
	return func(w http.ResponseWriter, r *http.Request) {
		if !mu.TryLock() {
			http.Error(w, "check in progress", http.StatusServiceUnavailable)
			return
		}
		defer mu.Unlock()
		if time.Now().After(expires) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			healthy = checkTargets(ctx, instances, clients)
			if r.Context().Err() == nil {
				expires = time.Now().Add(time.Second)
			}
		}
		if !healthy {
			http.Error(w, "upstream unavailable", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

// Bound fan-out and share one deadline across the entire probe.
func checkTargets(ctx context.Context, instances []*config.LogstashInstance, clients []*http.Client) bool {
	var wg sync.WaitGroup
	var failed atomic.Bool
	slots := make(chan struct{}, 8)
	for i, instance := range instances {
		slots <- struct{}{}
		if ctx.Err() != nil {
			failed.Store(true)
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, instance.Host, nil)
			if err != nil {
				failed.Store(true)
				return
			}
			resp, err := clients[i].Do(req)
			if err != nil {
				failed.Store(true)
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				failed.Store(true)
			}
		})
	}
	wg.Wait()
	return !failed.Load()
}
