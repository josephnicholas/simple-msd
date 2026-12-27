package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCLIWithRedirectedOutput(t *testing.T) {
	dir := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(previous); err != nil {
			t.Error(err)
		}
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "5")
		if r.Method == http.MethodGet {
			if r.URL.Path == "/failed.bin" {
				w.WriteHeader(http.StatusServiceUnavailable)
			} else {
				fmt.Fprint(w, "hello")
			}
		}
	}))
	t.Cleanup(server.Close)

	var stdout, stderr bytes.Buffer
	args := []string{"simple-msd", "-u", server.URL + "/file.bin", "-b"}
	if err := newApp(&stdout, &stderr).RunContext(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	status := stderr.String()
	if stdout.Len() != 0 || strings.ContainsAny(status, "\x1b\r") ||
		!strings.Contains(status, `Downloading "file.bin"`) || !strings.Contains(status, `Saved "file.bin"`) {
		t.Errorf("expected plain status on stderr only; stdout = %q, stderr = %q", stdout.String(), status)
	}
	if contents, err := os.ReadFile("file.bin"); err != nil || string(contents) != "hello" {
		t.Errorf("file contents = %q (%v), want hello", contents, err)
	}

	stderr.Reset()
	args[2] = server.URL + "/failed.bin"
	err = newApp(&stdout, &stderr).RunContext(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "HTTP 503") || strings.Contains(stderr.String(), "Saved") {
		t.Errorf("expected a download error and no success message; error = %v, stderr = %q", err, stderr.String())
	}
}
