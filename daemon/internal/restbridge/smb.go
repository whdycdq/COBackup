package restbridge

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"time"

	"cobackup/daemon/internal/model"
	"github.com/hirochachacha/go-smb2"
)

// SMBBackend implements StorageBackend over SMB2/SMB3 (Windows shares, NAS, router disks).
type SMBBackend struct {
	root    string
	conn    net.Conn
	session *smb2.Session
	share   *smb2.Share
}

func NewSMBBackend(ctx context.Context, repo model.Repo, sec model.RepoSecrets) (*SMBBackend, error) {
	host := strings.TrimSpace(repo.Host)
	shareName := strings.Trim(strings.TrimSpace(repo.Share), "/\\")
	if host == "" || shareName == "" {
		return nil, fmt.Errorf("SMB 主机地址与共享名不能为空")
	}
	port := repo.Port
	if port <= 0 {
		port = 445
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial tcp %s: %w", addr, err)
	}
	d := &smb2.Dialer{
		Initiator: &smb2.NTLMInitiator{
			User:     repo.Username,
			Password: sec.RestPassword,
			Domain:   repo.Domain,
		},
	}
	sess, err := d.DialContext(ctx, conn)
	if err != nil {
		_ = conn.Close()
		if strings.Contains(strings.ToLower(err.Error()), "logon") || strings.Contains(strings.ToLower(err.Error()), "access") {
			return nil, fmt.Errorf("%w: %v", ErrAuth, err)
		}
		return nil, err
	}
	fs, err := sess.Mount(shareName)
	if err != nil {
		_ = sess.Logoff()
		_ = conn.Close()
		return nil, fmt.Errorf("挂载 SMB 共享 %s 失败: %w", shareName, err)
	}
	root := strings.Trim(strings.ReplaceAll(strings.TrimSpace(repo.Subpath), "\\", "/"), "/")
	return &SMBBackend{root: root, conn: conn, session: sess, share: fs}, nil
}

func (s *SMBBackend) fullPath(rel string) string {
	rel = strings.TrimLeft(rel, "/")
	if s.root == "" {
		return rel
	}
	if rel == "" {
		return s.root
	}
	return path.Join(s.root, rel)
}

func (s *SMBBackend) Stat(ctx context.Context, relPath string) (int64, bool, error) {
	fi, err := s.share.Stat(s.fullPath(relPath))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return fi.Size(), true, nil
}

func (s *SMBBackend) List(ctx context.Context, relDir string) ([]BlobInfo, error) {
	p := s.fullPath(relDir)
	if p == "" {
		p = "."
	}
	entries, err := s.share.ReadDir(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	out := make([]BlobInfo, 0, len(entries))
	for _, e := range entries {
		out = append(out, BlobInfo{Name: e.Name(), Size: e.Size()})
	}
	return out, nil
}

func (s *SMBBackend) OpenRange(ctx context.Context, relPath string, offset, length int64) (io.ReadCloser, int64, error) {
	f, err := s.share.Open(s.fullPath(relPath))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			f.Close()
			return nil, 0, err
		}
	}
	return f, fi.Size(), nil
}

func (s *SMBBackend) Put(ctx context.Context, relPath string, r io.Reader, size int64) error {
	f, err := s.share.OpenFile(s.fullPath(relPath), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (s *SMBBackend) Delete(ctx context.Context, relPath string) error {
	err := s.share.Remove(s.fullPath(relPath))
	if os.IsNotExist(err) {
		return ErrNotFound
	}
	return err
}

func (s *SMBBackend) MkdirAll(ctx context.Context, relDir string) error {
	p := s.fullPath(relDir)
	if p == "" || p == "." {
		return nil
	}
	return s.share.MkdirAll(p, 0o755)
}

func (s *SMBBackend) SpaceUsage(ctx context.Context) (SpaceInfo, error) {
	fi, err := s.share.Statfs(".")
	if err != nil {
		return SpaceInfo{}, nil
	}
	bsize := fi.BlockSize()
	total := fi.TotalBlockCount() * bsize
	free := fi.FreeBlockCount() * bsize
	var used uint64
	if total >= free {
		used = total - free
	}
	return SpaceInfo{TotalBytes: total, FreeBytes: free, UsedBytes: used}, nil
}

func (s *SMBBackend) Close() error {
	_ = s.share.Umount()
	_ = s.session.Logoff()
	return s.conn.Close()
}
