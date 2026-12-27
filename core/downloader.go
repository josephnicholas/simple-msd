package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

type Downloader struct {
	File           FileDetails
	ChunkSize      int64
	NumberOfChunks int64
}

type Progress struct {
	Chunk, Chunks int64
	Host          string
	Size, Delta   int64
}

// Download saves the file at destination after all chunks have been verified.
// Calls to report, if supplied, may overlap.
func (d Downloader) Download(ctx context.Context, destination string, report func(Progress)) error {
	if d.ChunkSize <= 0 || d.NumberOfChunks <= 0 {
		return errors.New("chunk size and count must be positive")
	}
	if len(d.File.sources) == 0 || d.File.Size < 0 {
		return errors.New("missing valid file details")
	}

	output, err := os.CreateTemp(filepath.Dir(destination), ".simple-msd-*")
	if err != nil {
		return fmt.Errorf("create temporary download: %w", err)
	}
	defer os.Remove(output.Name())
	defer output.Close()

	if err := d.transfer(ctx, output, report); err != nil {
		return err
	}
	if err := output.Close(); err != nil {
		return fmt.Errorf("close download: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(output.Name(), destination); err != nil {
		return fmt.Errorf("save download: %w", err)
	}
	return nil
}

func (d Downloader) transfer(ctx context.Context, output io.WriterAt, report func(Progress)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var mirrors []source
	for _, mirror := range d.File.sources {
		if mirror.ranged {
			mirrors = append(mirrors, mirror)
		}
	}
	count := max(1, min(d.NumberOfChunks, d.File.Size/d.ChunkSize))
	if len(mirrors) == 0 || count == 1 {
		count, mirrors = 1, d.File.sources
	}

	var wg sync.WaitGroup
	var failOnce sync.Once
	var transferErr error
	var offset int64
	for i := int64(0); i < count; i++ {
		if ctx.Err() != nil {
			break
		}
		size := d.File.Size / count
		if i < d.File.Size%count {
			size++
		}
		start := offset
		offset += size
		firstMirror := int(i % int64(len(mirrors)))
		wg.Add(1)
		go func() {
			defer wg.Done()
			update := func(host string, delta int64) {
				if report != nil {
					report(Progress{Chunk: i + 1, Chunks: count, Host: host, Size: size, Delta: delta})
				}
			}
			if err := fetchChunk(ctx, output, mirrors, firstMirror, start, size, d.File.Size, count > 1, update); err != nil {
				failOnce.Do(func() {
					transferErr = fmt.Errorf("chunk %d/%d: %w", i+1, count, err)
					cancel()
				})
			}
		}()
	}
	wg.Wait()
	if transferErr != nil {
		return transferErr
	}
	return ctx.Err()
}

func fetchChunk(ctx context.Context, output io.WriterAt, mirrors []source, firstMirror int, start, size, total int64, ranged bool, update func(string, int64)) error {
	var err error
	var reported int64
	attempts := 3 * len(mirrors)
	for attempt := 0; attempt < attempts && ctx.Err() == nil; attempt++ {
		mirror := mirrors[(firstMirror+attempt)%len(mirrors)]
		writer := progressWriter{
			Writer: io.NewOffsetWriter(output, start),
			update: func(written int64) {
				// Retries overwrite this chunk; only count new bytes.
				if written > reported {
					update(mirror.host, written-reported)
					reported = written
				}
			},
			limit: max(0, size-1),
		}
		err = copyChunk(ctx, mirror.url, start, size, total, ranged, &writer)
		if err == nil {
			if reported < size {
				update(mirror.host, size-reported)
			}
			return nil
		}
		if attempt == attempts-1 {
			err = fmt.Errorf("all %d attempts failed (last source %s): %w", attempts, mirror.host, err)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func copyChunk(ctx context.Context, sourceURL string, start, size, total int64, ranged bool, dst io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "identity")
	end := start + size - 1
	if ranged {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if ranged {
		if resp.StatusCode != http.StatusPartialContent {
			return fmt.Errorf("expected HTTP 206 for a range request, got HTTP %d", resp.StatusCode)
		}
		want := fmt.Sprintf("bytes %d-%d/%d", start, end, total)
		if got := resp.Header.Get("Content-Range"); got != want {
			return fmt.Errorf("expected Content-Range %q, got %q", want, got)
		}
	} else if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("expected HTTP 200, got HTTP %d", resp.StatusCode)
	}

	if n, err := io.CopyN(dst, resp.Body, size); err != nil {
		return fmt.Errorf("copy response (%d of %d bytes): %w", n, size, err)
	}
	var extra [1]byte
	if _, err := io.ReadFull(resp.Body, extra[:]); err != io.EOF {
		if err != nil {
			return fmt.Errorf("finish response: %w", err)
		}
		return fmt.Errorf("response exceeded %d bytes", size)
	}
	return nil
}

type progressWriter struct {
	io.Writer
	written, limit int64
	update         func(int64)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.written += int64(n)
	w.update(min(w.written, w.limit))
	return n, err
}
