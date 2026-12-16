package restbridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"cobackup/daemon/internal/model"
)

var (
	ErrNotFound = errors.New("object not found")
	ErrAuth     = errors.New("authentication failed")
)

type BlobInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type SpaceInfo struct {
	TotalBytes uint64
	FreeBytes  uint64
	UsedBytes  uint64
}

// StorageBackend abstracts a remote protocol (WebDAV, SFTP, SMB, FTP) for the in-process Restic REST v2 bridge.
type StorageBackend interface {
	Stat(ctx context.Context, relPath string) (size int64, exists bool, err error)
	List(ctx context.Context, relDir string) ([]BlobInfo, error)
	OpenRange(ctx context.Context, relPath string, offset, length int64) (io.ReadCloser, int64, error)
	Put(ctx context.Context, relPath string, r io.Reader, size int64) error
	Delete(ctx context.Context, relPath string) error
	MkdirAll(ctx context.Context, relDir string) error
	SpaceUsage(ctx context.Context) (SpaceInfo, error)
	Close() error
}

// Bridge runs a short-lived ephemeral loopback HTTP server implementing the official
// Restic REST Server v2 API over any StorageBackend.
type Bridge struct {
	URL      string
	Username string
	Password string

	backend StorageBackend
	srv     *http.Server
	ln      net.Listener
	closeMu sync.Mutex
	closed  bool
}

// OpenBackend instantiates the appropriate protocol driver for a non-native repo type.
func OpenBackend(ctx context.Context, repo model.Repo, sec model.RepoSecrets) (StorageBackend, error) {
	switch repo.Type {
	case model.RepoTypeWebDAV:
		return NewWebDAVBackend(repo, sec)
	case model.RepoTypeSFTP:
		return NewSFTPBackend(ctx, repo, sec)
	case model.RepoTypeSMB:
		return NewSMBBackend(ctx, repo, sec)
	case model.RepoTypeFTP:
		return NewFTPBackend(ctx, repo, sec)
	default:
		return nil, fmt.Errorf("protocol %q does not use restbridge", repo.Type)
	}
}

// StartBridge launches an ephemeral 127.0.0.1:0 Restic REST v2 HTTP server backed by repo.
func StartBridge(ctx context.Context, repo model.Repo, sec model.RepoSecrets) (*Bridge, error) {
	backend, err := OpenBackend(ctx, repo, sec)
	if err != nil {
		return nil, err
	}
	return StartWithBackend(backend)
}

func StartWithBackend(backend StorageBackend) (*Bridge, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = backend.Close()
		return nil, err
	}
	pwBytes := make([]byte, 16)
	_, _ = rand.Read(pwBytes)
	b := &Bridge{
		URL:      "rest:http://" + ln.Addr().String() + "/",
		Username: "cobackup",
		Password: hex.EncodeToString(pwBytes),
		backend:  backend,
		ln:       ln,
	}
	b.srv = &http.Server{
		Handler:           http.HandlerFunc(b.serveHTTP),
		ReadHeaderTimeout: 30 * time.Second,
	}
	go func() {
		_ = b.srv.Serve(ln)
	}()
	return b, nil
}

func (b *Bridge) Close() error {
	b.closeMu.Lock()
	defer b.closeMu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = b.srv.Shutdown(ctx)
	_ = b.ln.Close()
	return b.backend.Close()
}

func (b *Bridge) serveHTTP(w http.ResponseWriter, r *http.Request) {
	u, p, ok := r.BasicAuth()
	if !ok || u != b.Username || p != b.Password {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	reqPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")

	// 1. Repository creation: POST /?create=true
	if reqPath == "" && r.Method == http.MethodPost && r.URL.Query().Get("create") == "true" {
		dirs := []string{"", "data", "keys", "locks", "snapshots", "index"}
		for _, d := range dirs {
			if err := b.backend.MkdirAll(r.Context(), d); err != nil {
				writeBackendErr(w, err)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	// 2. Config blob: /config
	if reqPath == "config" {
		b.handleBlob(w, r, "config")
		return
	}

	parts := strings.Split(reqPath, "/")
	if len(parts) == 0 || !isValidType(parts[0]) {
		http.NotFound(w, r)
		return
	}
	blobType := parts[0]

	// 3. List blobs: GET /{type}/
	if len(parts) == 1 && r.Method == http.MethodGet {
		b.handleList(w, r, blobType)
		return
	}

	// 4. Single blob: /{type}/{name}
	if len(parts) == 2 && parts[1] != "" {
		relPath := blobRelPath(blobType, parts[1])
		b.handleBlob(w, r, relPath)
		return
	}

	http.NotFound(w, r)
}

func (b *Bridge) handleList(w http.ResponseWriter, r *http.Request, blobType string) {
	var all []BlobInfo
	if blobType == "data" {
		// Data blobs are sharded into data/00 .. data/ff
		subDirs, err := b.backend.List(r.Context(), "data")
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				writeV2List(w, []BlobInfo{})
				return
			}
			writeBackendErr(w, err)
			return
		}
		for _, sub := range subDirs {
			if len(sub.Name) == 2 {
				items, err := b.backend.List(r.Context(), "data/"+sub.Name)
				if err == nil {
					all = append(all, items...)
				}
			} else if len(sub.Name) >= 64 {
				// Flat data fallback if server stored without shard
				all = append(all, sub)
			}
		}
	} else {
		items, err := b.backend.List(r.Context(), blobType)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				writeV2List(w, []BlobInfo{})
				return
			}
			writeBackendErr(w, err)
			return
		}
		all = items
	}
	writeV2List(w, all)
}

func (b *Bridge) handleBlob(w http.ResponseWriter, r *http.Request, relPath string) {
	switch r.Method {
	case http.MethodHead:
		sz, exists, err := b.backend.Stat(r.Context(), relPath)
		if err != nil {
			writeBackendErr(w, err)
			return
		}
		if !exists {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(sz, 10))
		w.WriteHeader(http.StatusOK)

	case http.MethodGet:
		offset, length, hasRange := parseRangeHeader(r.Header.Get("Range"))
		rc, totalSize, err := b.backend.OpenRange(r.Context(), relPath, offset, length)
		if err != nil {
			writeBackendErr(w, err)
			return
		}
		defer rc.Close()

		w.Header().Set("Content-Type", "application/octet-stream")
		if hasRange && totalSize > 0 {
			end := totalSize - 1
			if length > 0 && offset+length-1 < end {
				end = offset + length - 1
			}
			if offset > end {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			actualLen := end - offset + 1
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, end, totalSize))
			w.Header().Set("Content-Length", strconv.FormatInt(actualLen, 10))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.CopyN(w, rc, actualLen)
			return
		}
		if totalSize >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(totalSize, 10))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, rc)

	case http.MethodPost:
		if dir := path.Dir(relPath); dir != "." && dir != "" {
			_ = b.backend.MkdirAll(r.Context(), dir)
		}
		if err := b.backend.Put(r.Context(), relPath, r.Body, r.ContentLength); err != nil {
			writeBackendErr(w, err)
			return
		}
		w.WriteHeader(http.StatusOK)

	case http.MethodDelete:
		if err := b.backend.Delete(r.Context(), relPath); err != nil {
			if errors.Is(err, ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			writeBackendErr(w, err)
			return
		}
		w.WriteHeader(http.StatusOK)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func blobRelPath(blobType, name string) string {
	if blobType == "data" && len(name) >= 2 {
		return "data/" + name[:2] + "/" + name
	}
	return blobType + "/" + name
}

func isValidType(t string) bool {
	switch t {
	case "data", "keys", "locks", "snapshots", "index":
		return true
	default:
		return false
	}
}

func writeV2List(w http.ResponseWriter, items []BlobInfo) {
	if items == nil {
		items = []BlobInfo{}
	}
	w.Header().Set("Content-Type", "application/vnd.x.restic.rest.v2")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(items)
}

func writeBackendErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, ErrAuth):
		http.Error(w, "401 Unauthorized: "+err.Error(), http.StatusUnauthorized)
	default:
		http.Error(w, err.Error(), http.StatusBadGateway)
	}
}

func parseRangeHeader(hdr string) (offset int64, length int64, hasRange bool) {
	hdr = strings.TrimSpace(hdr)
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, -1, false
	}
	spec := strings.TrimPrefix(hdr, "bytes=")
	if idx := strings.IndexByte(spec, ','); idx >= 0 {
		spec = spec[:idx]
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, -1, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil || start < 0 {
		return 0, -1, false
	}
	if strings.TrimSpace(parts[1]) == "" {
		return start, -1, true
	}
	end, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || end < start {
		return start, -1, true
	}
	return start, end - start + 1, true
}
