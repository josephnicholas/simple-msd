package test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"simple-msd/core"
)

func TestDownloadSplitsAcrossMirrors(t *testing.T) {
	const content = "0123456789A"
	mirror := func(expectedRange string) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Accept-Ranges", "bytes")
			if r.Method == http.MethodGet && r.Header.Get("Range") != expectedRange {
				t.Errorf("Range = %q, want %q", r.Header.Get("Range"), expectedRange)
			}
			http.ServeContent(w, r, "file.bin", noModTime, strings.NewReader(content))
		}))
		t.Cleanup(server.Close)
		return server.URL + "/file.bin"
	}
	d := newDownloader(t, 4, 5, mirror("bytes=0-5"), mirror("bytes=6-10"))
	dst := filepath.Join(t.TempDir(), d.File.Name)
	var progress atomic.Int64
	if err := d.Download(context.Background(), dst, func(p core.Progress) {
		progress.Add(p.Delta)
	}); err != nil {
		t.Fatal(err)
	}
	checkFile(t, dst, content)
	if progress.Load() != int64(len(content)) {
		t.Errorf("progress = %d, want %d", progress.Load(), len(content))
	}
}

func TestDownloadRetriesFailedChunkOnAnotherMirror(t *testing.T) {
	const content = "abcdefghijkl"
	var failedRequests, workingRequests atomic.Int64
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", fmt.Sprint(len(content)))
			return
		}
		failedRequests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(failed.Close)
	working := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == http.MethodGet {
			workingRequests.Add(1)
		}
		http.ServeContent(w, r, "file.bin", noModTime, strings.NewReader(content))
	}))
	t.Cleanup(working.Close)

	d := newDownloader(t, 3, 2, failed.URL+"/file.bin", working.URL+"/file.bin")
	dst := filepath.Join(t.TempDir(), d.File.Name)
	if err := d.Download(context.Background(), dst, nil); err != nil {
		t.Fatal(err)
	}
	checkFile(t, dst, content)
	if failedRequests.Load() != 1 || workingRequests.Load() != 2 {
		t.Errorf("requests: failed mirror = %d, working mirror = %d; want 1 and 2", failedRequests.Load(), workingRequests.Load())
	}
}

func TestDownloadWithoutRanges(t *testing.T) {
	for _, content := range []string{"contents", ""} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Range") != "" {
				t.Errorf("sent a range request to a source without range support")
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(content)))
			if r.Method == http.MethodGet {
				fmt.Fprint(w, content)
			}
		}))
		t.Cleanup(server.Close)
		d := newDownloader(t, 1, 5, server.URL+"/file.bin")
		dst := filepath.Join(t.TempDir(), d.File.Name)
		if err := d.Download(context.Background(), dst, nil); err != nil {
			t.Fatal(err)
		}
		checkFile(t, dst, content)
	}
}

func TestDownloadRetriesShortResponseWithoutCountingBytesTwice(t *testing.T) {
	const content = "contents"
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(content)))
		if r.Method == http.MethodGet {
			if requests.Add(1) == 1 {
				fmt.Fprint(w, content[:3])
			} else {
				fmt.Fprint(w, content)
			}
		}
	}))
	t.Cleanup(server.Close)
	d := newDownloader(t, 20, 5, server.URL+"/file.bin")
	dst := filepath.Join(t.TempDir(), d.File.Name)
	var progress int64
	if err := d.Download(context.Background(), dst, func(p core.Progress) {
		progress += p.Delta
	}); err != nil {
		t.Fatal(err)
	}
	checkFile(t, dst, content)
	if progress != int64(len(content)) || requests.Load() != 2 {
		t.Errorf("got %d progress bytes in %d attempts, want %d bytes in 2 attempts", progress, requests.Load(), len(content))
	}
}

func TestDownloadRejectsInvalidResponseAndKeepsExistingFile(t *testing.T) {
	for _, tc := range []struct {
		name, wantError string
		respond         func(http.ResponseWriter)
	}{
		{"ignored range", "expected HTTP 206", func(w http.ResponseWriter) { fmt.Fprint(w, "123456") }},
		{"wrong range", "expected Content-Range", func(w http.ResponseWriter) {
			w.Header().Set("Content-Range", "bytes 0-2/12")
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, "123")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Accept-Ranges", "bytes")
				if r.Method == http.MethodHead {
					w.Header().Set("Content-Length", "6")
					return
				}
				tc.respond(w)
			}))
			t.Cleanup(server.Close)
			d := newDownloader(t, 3, 2, server.URL+"/file.bin")
			dir := t.TempDir()
			dst := filepath.Join(dir, d.File.Name)
			if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := d.Download(context.Background(), dst, nil); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("download error = %v, want %q", err, tc.wantError)
			}
			checkFile(t, dst, "old")
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Errorf("expected only the existing file, got %v (%v)", entries, err)
			}
		})
	}
}

func TestDownloadCancellationCleansUpPartialFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "6")
		if r.Method == http.MethodGet {
			fmt.Fprint(w, "123")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	t.Cleanup(server.Close)
	d := newDownloader(t, 1, 5, server.URL+"/file.bin")
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := d.Download(ctx, filepath.Join(dir, d.File.Name), func(core.Progress) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("download error = %v, want cancellation", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("expected no files after cancellation, got %v (%v)", entries, err)
	}
}

func newDownloader(t *testing.T, chunkSize, chunks int64, urls ...string) core.Downloader {
	t.Helper()
	file, err := core.NewFileDetails(context.Background(), urls)
	if err != nil {
		t.Fatal(err)
	}
	return core.Downloader{File: file, ChunkSize: chunkSize, NumberOfChunks: chunks}
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	if contents, err := os.ReadFile(path); err != nil || string(contents) != want {
		t.Errorf("file contents = %q (%v), want %q", contents, err, want)
	}
}
