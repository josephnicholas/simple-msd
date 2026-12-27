package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strings"
)

type FileDetails struct {
	Name    string
	Size    int64
	sources []source
}

type source struct {
	url, host string
	ranged    bool
}

func NewFileDetails(ctx context.Context, urls []string) (FileDetails, error) {
	var file FileDetails
	var firstErr error
	for _, rawURL := range urls {
		name, size, mirror, err := probe(ctx, rawURL)
		if ctx.Err() != nil {
			return FileDetails{}, ctx.Err()
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if len(file.sources) == 0 {
			file.Name, file.Size = name, size
		}
		if size == file.Size {
			file.sources = append(file.sources, mirror)
		}
	}
	if len(file.sources) == 0 {
		if firstErr == nil {
			return FileDetails{}, errors.New("no download URLs supplied")
		}
		return FileDetails{}, fmt.Errorf("no usable source: %w", firstErr)
	}
	return file, nil
}

func probe(ctx context.Context, rawURL string) (string, int64, source, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", 0, source{}, errors.New("expected an HTTP or HTTPS URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return "", 0, source{}, fmt.Errorf("create request for %s: %w", parsed.Host, err)
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, source{}, fmt.Errorf("probe %s: %w", parsed.Host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, source{}, fmt.Errorf("%s returned HTTP %d", parsed.Host, resp.StatusCode)
	}
	if resp.ContentLength < 0 {
		return "", 0, source{}, fmt.Errorf("%s did not provide a valid Content-Length", parsed.Host)
	}

	name := path.Base(parsed.Path)
	if name == "." || name == "/" {
		name = path.Base(resp.Request.URL.Path)
	}
	if !filepath.IsLocal(name) || name == "." || name != filepath.Base(name) {
		return "", 0, source{}, fmt.Errorf("%s did not provide a usable filename", parsed.Host)
	}
	mirror := source{url: rawURL, host: parsed.Host, ranged: strings.EqualFold(strings.TrimSpace(resp.Header.Get("Accept-Ranges")), "bytes")}
	return name, resp.ContentLength, mirror, nil
}
