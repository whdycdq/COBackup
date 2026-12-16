package restbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
)

type memBackend struct {
	mu    sync.Mutex
	files map[string][]byte
}

func newMemBackend() *memBackend {
	return &memBackend{files: make(map[string][]byte)}
}

func (m *memBackend) Stat(_ context.Context, relPath string) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.files[relPath]
	return int64(len(b)), ok, nil
}

func (m *memBackend) List(_ context.Context, relDir string) ([]BlobInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := strings.Trim(relDir, "/")
	if prefix != "" {
		prefix += "/"
	}
	seen := map[string]int64{}
	for k, v := range m.files {
		if strings.HasPrefix(k, prefix) {
			rest := strings.TrimPrefix(k, prefix)
			if rest == "" {
				continue
			}
			first, _, hasSlash := strings.Cut(rest, "/")
			if hasSlash {
				seen[first] = 0
			} else {
				seen[first] = int64(len(v))
			}
		}
	}
	out := make([]BlobInfo, 0, len(seen))
	for name, sz := range seen {
		out = append(out, BlobInfo{Name: name, Size: sz})
	}
	return out, nil
}

func (m *memBackend) OpenRange(_ context.Context, relPath string, offset, length int64) (io.ReadCloser, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.files[relPath]
	if !ok {
		return nil, 0, ErrNotFound
	}
	total := int64(len(b))
	if offset > total {
		offset = total
	}
	slice := b[offset:]
	if length > 0 && int64(len(slice)) > length {
		slice = slice[:length]
	}
	return io.NopCloser(bytes.NewReader(slice)), total, nil
}

func (m *memBackend) Put(_ context.Context, relPath string, r io.Reader, _ int64) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[path.Clean(relPath)] = b
	return nil
}

func (m *memBackend) Delete(_ context.Context, relPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.files[relPath]; !ok {
		return ErrNotFound
	}
	delete(m.files, relPath)
	return nil
}

func (m *memBackend) MkdirAll(_ context.Context, _ string) error { return nil }
func (m *memBackend) SpaceUsage(_ context.Context) (SpaceInfo, error) {
	return SpaceInfo{TotalBytes: 1024, FreeBytes: 512, UsedBytes: 512}, nil
}
func (m *memBackend) Close() error { return nil }

func TestBridgeResticV2Protocol(t *testing.T) {
	b, err := StartWithBackend(newMemBackend())
	if err != nil {
		t.Fatalf("StartWithBackend: %v", err)
	}
	defer b.Close()

	base := strings.TrimPrefix(b.URL, "rest:")
	do := func(method, p string, body []byte, rng string) *http.Response {
		t.Helper()
		var r io.Reader
		if body != nil {
			r = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, base+p, r)
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth(b.Username, b.Password)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Create repo
	resp := do(http.MethodPost, "?create=true", nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create repo status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 2. Write & read config
	cfg := []byte("restic-config-blob")
	resp = do(http.MethodPost, "config", cfg, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post config = %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = do(http.MethodHead, "config", nil, "")
	if resp.StatusCode != http.StatusOK || resp.ContentLength != int64(len(cfg)) {
		t.Fatalf("head config = %d len=%d", resp.StatusCode, resp.ContentLength)
	}
	resp.Body.Close()

	// 3. Write sharded data blob, list it, range-read it, then delete it
	hash := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	payload := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	resp = do(http.MethodPost, "data/"+hash, payload, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post data = %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = do(http.MethodGet, "data/", nil, "")
	var list []BlobInfo
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	resp.Body.Close()
	if len(list) != 1 || list[0].Name != hash || list[0].Size != int64(len(payload)) {
		t.Fatalf("unexpected data list: %+v", list)
	}

	resp = do(http.MethodGet, "data/"+hash, nil, "bytes=10-15")
	gotRange, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(gotRange) != "ABCDEF" {
		t.Fatalf("range read status=%d body=%q", resp.StatusCode, string(gotRange))
	}

	resp = do(http.MethodDelete, "data/"+hash, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete data = %d", resp.StatusCode)
	}
	resp.Body.Close()
}
