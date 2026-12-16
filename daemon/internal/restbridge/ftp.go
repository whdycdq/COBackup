package restbridge

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"path"
	"strings"
	"sync"
	"time"

	"cobackup/daemon/internal/model"
	"github.com/jlaffaye/ftp"
)

// FTPBackend implements StorageBackend over FTP / explicit FTPS (serialized via mutex since FTP control channel is stateful).
type FTPBackend struct {
	mu   sync.Mutex
	root string
	conn *ftp.ServerConn
}

func NewFTPBackend(ctx context.Context, repo model.Repo, sec model.RepoSecrets) (*FTPBackend, error) {
	host := strings.TrimSpace(repo.Host)
	if host == "" {
		return nil, fmt.Errorf("FTP 主机地址不能为空")
	}
	port := repo.Port
	if port <= 0 {
		port = 21
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	opts := []ftp.DialOption{
		ftp.DialWithContext(ctx),
		ftp.DialWithTimeout(15 * time.Second),
	}
	if repo.UseTLS {
		opts = append(opts, ftp.DialWithExplicitTLS(&tls.Config{
			ServerName:         host,
			InsecureSkipVerify: repo.InsecureTLS,
		}))
	}
	c, err := ftp.Dial(addr, opts...)
	if err != nil {
		return nil, fmt.Errorf("dial tcp %s: %w", addr, err)
	}
	user := repo.Username
	if user == "" {
		user = "anonymous"
	}
	if err := c.Login(user, sec.RestPassword); err != nil {
		_ = c.Quit()
		return nil, fmt.Errorf("%w: FTP 登录失败: %v", ErrAuth, err)
	}
	root := strings.TrimRight(strings.TrimSpace(repo.Subpath), "/")
	if root == "" {
		root = "cobackup"
	}
	return &FTPBackend{root: root, conn: c}, nil
}

func (f *FTPBackend) fullPath(rel string) string {
	rel = strings.TrimLeft(rel, "/")
	if rel == "" {
		return f.root
	}
	return path.Join(f.root, rel)
}

func (f *FTPBackend) Stat(ctx context.Context, relPath string) (int64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sz, err := f.conn.FileSize(f.fullPath(relPath))
	if err != nil {
		if isFTPNotFound(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return sz, true, nil
}

func (f *FTPBackend) List(ctx context.Context, relDir string) ([]BlobInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries, err := f.conn.List(f.fullPath(relDir))
	if err != nil {
		if isFTPNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	out := make([]BlobInfo, 0, len(entries))
	for _, e := range entries {
		if e.Name == "." || e.Name == ".." {
			continue
		}
		out = append(out, BlobInfo{Name: e.Name, Size: int64(e.Size)})
	}
	return out, nil
}

func (f *FTPBackend) OpenRange(ctx context.Context, relPath string, offset, length int64) (io.ReadCloser, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fp := f.fullPath(relPath)
	sz, err := f.conn.FileSize(fp)
	if err != nil {
		if isFTPNotFound(err) {
			return nil, 0, ErrNotFound
		}
		sz = -1
	}
	resp, err := f.conn.RetrFrom(fp, uint64(maxInt64(offset, 0)))
	if err != nil {
		if isFTPNotFound(err) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, err
	}
	// Read requested slice into memory before releasing FTP control lock so concurrent REST requests never deadlock
	var data []byte
	if length > 0 {
		data, err = io.ReadAll(io.LimitReader(resp, length))
	} else {
		data, err = io.ReadAll(resp)
	}
	_ = resp.Close()
	if err != nil {
		return nil, 0, err
	}
	return io.NopCloser(strings.NewReader(string(data))), sz, nil
}

func (f *FTPBackend) Put(ctx context.Context, relPath string, r io.Reader, size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conn.Stor(f.fullPath(relPath), r)
}

func (f *FTPBackend) Delete(ctx context.Context, relPath string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	err := f.conn.Delete(f.fullPath(relPath))
	if isFTPNotFound(err) {
		return ErrNotFound
	}
	return err
}

func (f *FTPBackend) MkdirAll(ctx context.Context, relDir string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fp := f.fullPath(relDir)
	isAbs := strings.HasPrefix(fp, "/")
	cur := ""
	if isAbs {
		cur = "/"
	}
	for _, seg := range strings.Split(strings.Trim(fp, "/"), "/") {
		if seg == "" {
			continue
		}
		if cur == "" || cur == "/" {
			cur = cur + seg
		} else {
			cur = cur + "/" + seg
		}
		_ = f.conn.MakeDir(cur)
	}
	return nil
}

func (f *FTPBackend) SpaceUsage(ctx context.Context) (SpaceInfo, error) {
	return SpaceInfo{}, nil
}

func (f *FTPBackend) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conn.Quit()
}

func isFTPNotFound(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "550") || strings.Contains(s, "no such file") || strings.Contains(s, "not found")
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
