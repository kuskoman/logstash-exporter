package logstash_client

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRejectRedirect(t *testing.T) {
	t.Parallel()
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") }))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dst.URL, http.StatusFound) }))
	defer src.Close()
	client, err := NewClientWithBasicAuth(src.URL, time.Second, "user", "pass", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.GetNodeInfo(t.Context()); err == nil {
		t.Error("accepted redirect")
	}
}
