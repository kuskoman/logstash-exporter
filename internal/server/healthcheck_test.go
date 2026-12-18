package server

import (
	"github.com/kuskoman/logstash-exporter/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthCheck(t *testing.T) {
	runTest := func(mockStatuses []int, expectedStatus int) {
		var urls []*config.LogstashInstance
		for _, status := range mockStatuses {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			defer server.Close()
			urls = append(urls, &config.LogstashInstance{Host: server.URL})
		}

		handler := getHealthCheck(urls, defaultHttpTimeout)
		req, err := http.NewRequest(http.MethodGet, "/", nil)
		if err != nil {
			t.Fatalf("Error creating request: %v", err)
		}
		rr := httptest.NewRecorder()

		handler(rr, req)

		if status := rr.Code; status != expectedStatus {
			t.Errorf("Handler returned wrong status code: got %v want %v", status, expectedStatus)
		}
	}

	t.Run("single 500 status", func(t *testing.T) {
		runTest([]int{http.StatusInternalServerError}, http.StatusInternalServerError)
	})

	t.Run("single 200 status", func(t *testing.T) {
		runTest([]int{http.StatusOK}, http.StatusOK)
	})

	t.Run("single 404 status", func(t *testing.T) {
		runTest([]int{http.StatusNotFound}, http.StatusInternalServerError)
	})

	t.Run("multiple instances, mixed statuses", func(t *testing.T) {
		runTest([]int{http.StatusOK, http.StatusNotFound, http.StatusInternalServerError}, http.StatusInternalServerError)
	})

	t.Run("multiple instances, all OK", func(t *testing.T) {
		runTest([]int{http.StatusOK, http.StatusOK, http.StatusOK}, http.StatusOK)
	})

	t.Run("no response", func(t *testing.T) {
		handler := getHealthCheck([]*config.LogstashInstance{{Host: "http://localhost:12345"}}, defaultHttpTimeout)
		req, err := http.NewRequest(http.MethodGet, "/", nil)
		if err != nil {
			t.Fatalf("Error creating request: %v", err)
		}
		rr := httptest.NewRecorder()

		handler(rr, req)

		if status := rr.Code; status != http.StatusInternalServerError {
			t.Errorf("Handler returned wrong status code: got %v want %v", status, http.StatusInternalServerError)
		}
	})

	t.Run("invalid url", func(t *testing.T) {
		handler := getHealthCheck([]*config.LogstashInstance{{Host: "http://localhost:96010:invalidurl"}}, defaultHttpTimeout)
		req, err := http.NewRequest(http.MethodGet, "/", nil)
		if err != nil {
			t.Fatalf("Error creating request: %v", err)
		}
		rr := httptest.NewRecorder()

		handler(rr, req)
		if status := rr.Code; status != http.StatusInternalServerError {
			t.Errorf("Handler returned wrong status code: got %v want %v", status, http.StatusInternalServerError)
		}
	})
}

func TestHealthRequiresConfiguredAuth(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.Server.BasicAuth = &config.BasicAuthConfig{Users: map[string]string{"user": "pass"}}
	w := httptest.NewRecorder()
	NewAppServer(cfg).Handler.ServeHTTP(w, httptest.NewRequest("GET", "/healthcheck", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
}
