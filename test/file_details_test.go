package test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"simple-msd/core"
)

var noModTime time.Time

func TestFileDetailsSkipsInvalidSourceAndProbesOnlyOnce(t *testing.T) {
	var probes atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		w.Header().Set("Content-Length", "42")
	}))
	t.Cleanup(server.Close)
	details, err := core.NewFileDetails(context.Background(), []string{"invalid", server.URL + "/image.iso"})
	if err != nil {
		t.Fatal(err)
	}
	if details.Name != "image.iso" || details.Size != 42 || probes.Load() != 1 {
		t.Errorf("got %q (%d bytes) after %d requests, want image.iso (42 bytes) after one request", details.Name, details.Size, probes.Load())
	}
}

func TestFileDetailsReportsUnavailableSource(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	t.Cleanup(server.Close)
	_, err := core.NewFileDetails(context.Background(), []string{server.URL + "/image.iso"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 405") {
		t.Fatalf("probe error = %v, want HTTP 405", err)
	}
}
