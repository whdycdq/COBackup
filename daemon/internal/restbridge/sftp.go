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
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SFTPBackend implements StorageBackend directly over pure-Go SSH/SFTP (password or private key),
// requiring zero external ssh binaries on Android.
type SFTPBackend struct {
	root   string
	sshCli *ssh.Client
	cli    *sftp.Client
}

func NewSFTPBackend(ctx context.Context, repo model.Repo, sec model.RepoSecrets) (*SFTPBackend, error) {
	host := strings.TrimSpace(repo.Host)
	if host == "" {
		return nil, fmt.Errorf("SFTP 主机地址不能为空")
	}
	port := repo.Port
	if port <= 0 {
		port = 22
	}
	var authMethods []ssh.AuthMethod
	if strings.TrimSpace(sec.PrivateKey) != "" {
		signer, err := ssh.ParsePrivateKey([]byte(sec.PrivateKey))
		if err != nil && sec.RestPassword != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(sec.PrivateKey), []byte(sec.RestPassword))
		}
		if err != nil {
			return nil, fmt.Errorf("解析 SSH 私钥失败: %w", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}
	if sec.RestPassword != "" {
		authMethods = append(authMethods,
			ssh.Password(sec.RestPassword),
			ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				ans := make([]string, len(questions))
				for i := range ans {
					ans[i] = sec.RestPassword
				}
				return ans, nil
			}),
		)
	}
	if len(authMethods) == 0 {
		return nil, fmt.Errorf("SFTP 需要提供密码或 SSH 私钥")
	}

	cfg := &ssh.ClientConfig{
		User:            repo.Username,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         15 * time.Second,
	}

	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("connection refused / dial tcp %s: %w", addr, err)
	}
	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, cfg)
	if err != nil {
		_ = rawConn.Close()
		if strings.Contains(strings.ToLower(err.Error()), "unable to authenticate") {
			return nil, fmt.Errorf("%w: %v", ErrAuth, err)
		}
		return nil, err
	}
	sshCli := ssh.NewClient(c, chans, reqs)
	sftpCli, err := sftp.NewClient(sshCli)
	if err != nil {
		_ = sshCli.Close()
		return nil, err
	}

	root := strings.TrimSpace(repo.Subpath)
	if root == "" {
		root = "cobackup"
	}
	root = strings.TrimRight(root, "/")
	return &SFTPBackend{root: root, sshCli: sshCli, cli: sftpCli}, nil
}

func (s *SFTPBackend) fullPath(rel string) string {
	rel = strings.TrimLeft(rel, "/")
	if rel == "" {
		return s.root
	}
	return path.Join(s.root, rel)
}

func (s *SFTPBackend) Stat(ctx context.Context, relPath string) (int64, bool, error) {
	fi, err := s.cli.Stat(s.fullPath(relPath))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return fi.Size(), true, nil
}

func (s *SFTPBackend) List(ctx context.Context, relDir string) ([]BlobInfo, error) {
	entries, err := s.cli.ReadDir(s.fullPath(relDir))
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

func (s *SFTPBackend) OpenRange(ctx context.Context, relPath string, offset, length int64) (io.ReadCloser, int64, error) {
	f, err := s.cli.Open(s.fullPath(relPath))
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

func (s *SFTPBackend) Put(ctx context.Context, relPath string, r io.Reader, size int64) error {
	fp := s.fullPath(relPath)
	f, err := s.cli.OpenFile(fp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (s *SFTPBackend) Delete(ctx context.Context, relPath string) error {
	err := s.cli.Remove(s.fullPath(relPath))
	if os.IsNotExist(err) {
		return ErrNotFound
	}
	return err
}

func (s *SFTPBackend) MkdirAll(ctx context.Context, relDir string) error {
	return s.cli.MkdirAll(s.fullPath(relDir))
}

func (s *SFTPBackend) SpaceUsage(ctx context.Context) (SpaceInfo, error) {
	vfs, err := s.cli.StatVFS(s.root)
	if err != nil {
		// Fallback to "." if repo dir not created yet
		vfs, err = s.cli.StatVFS(".")
		if err != nil {
			return SpaceInfo{}, nil
		}
	}
	bsize := vfs.Frsize
	if bsize == 0 {
		bsize = vfs.Bsize
	}
	total := vfs.TotalSpace()
	free := vfs.FreeSpace()
	if total == 0 && bsize > 0 {
		total = vfs.Blocks * bsize
		free = vfs.Bavail * bsize
	}
	var used uint64
	if total >= free {
		used = total - free
	}
	return SpaceInfo{TotalBytes: total, FreeBytes: free, UsedBytes: used}, nil
}

func (s *SFTPBackend) Close() error {
	_ = s.cli.Close()
	return s.sshCli.Close()
}
