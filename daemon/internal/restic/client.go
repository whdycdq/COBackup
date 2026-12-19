package restic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cobackup/daemon/internal/android"
	"cobackup/daemon/internal/model"
	"cobackup/daemon/internal/restbridge"
)

// Client wraps the official restic static binary with streaming --json parsing,
// secure credential injection, and transparent multi-protocol support (native + restbridge).
type Client struct {
	BinPath  string
	CacheDir string
}

func NewClient(binPath, cacheDir string) *Client {
	return &Client{
		BinPath:  binPath,
		CacheDir: cacheDir,
	}
}

func (c *Client) Version(ctx context.Context) string {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, c.BinPath, "version")
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func usesBridge(t model.RepoType) bool {
	switch t {
	case model.RepoTypeWebDAV, model.RepoTypeSFTP, model.RepoTypeSMB, model.RepoTypeFTP:
		return true
	default:
		return false
	}
}

// BuildRepoURI constructs the native restic -r argument WITHOUT embedding credentials.
func BuildRepoURI(repo model.Repo) (string, error) {
	switch repo.Type {
	case model.RepoTypeLocal:
		if strings.TrimSpace(repo.LocalPath) == "" {
			return "", fmt.Errorf("local repository path is empty")
		}
		return filepath.Clean(repo.LocalPath), nil

	case model.RepoTypeREST:
		raw := strings.TrimSpace(repo.ServerURL)
		if raw == "" {
			return "", fmt.Errorf("REST server URL is empty")
		}
		if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
			raw = "http://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("invalid REST server URL: %w", err)
		}
		u.User = nil
		sub := strings.Trim(strings.TrimSpace(repo.Subpath), "/")
		basePath := strings.TrimRight(u.Path, "/")
		if sub != "" {
			u.Path = basePath + "/" + sub
		} else if basePath == "" {
			u.Path = "/"
		}
		return "rest:" + u.String(), nil

	case model.RepoTypeS3:
		ep := strings.TrimRight(strings.TrimSpace(repo.ServerURL), "/")
		bucket := strings.Trim(strings.TrimSpace(repo.Bucket), "/")
		if ep == "" || bucket == "" {
			return "", fmt.Errorf("S3 Endpoint 与 Bucket 不能为空")
		}
		if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
			ep = "https://" + ep
		}
		sub := strings.Trim(strings.TrimSpace(repo.Subpath), "/")
		if sub != "" {
			return fmt.Sprintf("s3:%s/%s/%s", ep, bucket, sub), nil
		}
		return fmt.Sprintf("s3:%s/%s", ep, bucket), nil

	case model.RepoTypeAzure:
		container := strings.Trim(strings.TrimSpace(repo.Bucket), "/")
		if container == "" {
			return "", fmt.Errorf("Azure Container 名称不能为空")
		}
		sub := strings.Trim(strings.TrimSpace(repo.Subpath), "/")
		return fmt.Sprintf("azure:%s:/%s", container, sub), nil

	case model.RepoTypeCustom:
		raw := strings.TrimSpace(repo.ServerURL)
		if raw == "" {
			return "", fmt.Errorf("自定义 Restic URI 不能为空")
		}
		return raw, nil

	default:
		return "", fmt.Errorf("protocol %q requires restbridge", repo.Type)
	}
}

// prepareCmd builds an nsenter-wrapped restic command with a temporary password file,
// clean env, and an ephemeral loopback restbridge when needed (WebDAV/SFTP/SMB/FTP).
func (c *Client) prepareCmd(ctx context.Context, repo model.Repo, sec model.RepoSecrets, args ...string) (*exec.Cmd, func(), error) {
	if sec.RepoPassword == "" {
		return nil, nil, fmt.Errorf("Restic 加密密码不能为空")
	}

	var (
		uri        string
		bridge     *restbridge.Bridge
		extraEnv   []string
		err        error
	)

	if usesBridge(repo.Type) {
		bridge, err = restbridge.StartBridge(ctx, repo, sec)
		if err != nil {
			return nil, nil, err
		}
		uri = bridge.URL
		extraEnv = append(extraEnv,
			"RESTIC_REST_USERNAME="+bridge.Username,
			"RESTIC_REST_PASSWORD="+bridge.Password,
		)
	} else {
		uri, err = BuildRepoURI(repo)
		if err != nil {
			return nil, nil, err
		}
		switch repo.Type {
		case model.RepoTypeREST:
			if repo.Username != "" {
				extraEnv = append(extraEnv, "RESTIC_REST_USERNAME="+repo.Username)
			}
			if sec.RestPassword != "" {
				extraEnv = append(extraEnv, "RESTIC_REST_PASSWORD="+sec.RestPassword)
			}
		case model.RepoTypeS3:
			if repo.Username != "" {
				extraEnv = append(extraEnv, "AWS_ACCESS_KEY_ID="+repo.Username)
			}
			if sec.RestPassword != "" {
				extraEnv = append(extraEnv, "AWS_SECRET_ACCESS_KEY="+sec.RestPassword)
			}
			if repo.Region != "" {
				extraEnv = append(extraEnv, "AWS_DEFAULT_REGION="+repo.Region)
			}
		case model.RepoTypeAzure:
			if repo.Username != "" {
				extraEnv = append(extraEnv, "AZURE_ACCOUNT_NAME="+repo.Username)
			}
			if sec.RestPassword != "" {
				extraEnv = append(extraEnv, "AZURE_ACCOUNT_KEY="+sec.RestPassword)
			}
		}
	}

	pwFile, err := os.CreateTemp("", "cobackup_pw_*")
	if err != nil {
		if bridge != nil {
			_ = bridge.Close()
		}
		return nil, nil, fmt.Errorf("create password temp file: %w", err)
	}
	pwPath := pwFile.Name()
	cleanup := func() {
		_ = os.Remove(pwPath)
		if bridge != nil {
			_ = bridge.Close()
		}
	}
	if err := os.Chmod(pwPath, 0o600); err != nil {
		pwFile.Close()
		cleanup()
		return nil, nil, err
	}
	if _, err := pwFile.WriteString(sec.RepoPassword); err != nil {
		pwFile.Close()
		cleanup()
		return nil, nil, err
	}
	pwFile.Close()

	fullArgs := []string{"-r", uri}
	if repo.InsecureTLS && (repo.Type == model.RepoTypeREST || repo.Type == model.RepoTypeS3 || repo.Type == model.RepoTypeCustom) {
		fullArgs = append(fullArgs, "--insecure-tls")
	}
	fullArgs = append(fullArgs, args...)

	cmd := android.NsenterCommand(ctx, c.BinPath, fullArgs...)
	extraEnv = append(extraEnv,
		"RESTIC_PASSWORD_FILE="+pwPath,
		"XDG_CACHE_HOME="+c.CacheDir,
		"RESTIC_CACHE_DIR="+c.CacheDir,
		"GOGC=50",
	)
	cmd.Env = android.CleanEnv(extraEnv...)
	return cmd, cleanup, nil
}

// TestRepo smartly distinguishes ok / needs_init / auth_failed / unreachable / error.
func (c *Client) TestRepo(ctx context.Context, repo model.Repo, sec model.RepoSecrets) model.RepoTestResult {
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	cmd, cleanup, err := c.prepareCmd(cctx, repo, sec, "snapshots", "--no-lock", "--json")
	if err != nil {
		return classifyTestError(err.Error(), time.Since(start).Milliseconds())
	}
	defer cleanup()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	latency := time.Since(start).Milliseconds()

	if runErr == nil {
		var snaps []json.RawMessage
		_ = json.Unmarshal(stdout.Bytes(), &snaps)
		return model.RepoTestResult{
			Status:        model.RepoTestOK,
			Message:       fmt.Sprintf("连接成功，已有 %d 份快照", len(snaps)),
			LatencyMs:     latency,
			SnapshotCount: len(snaps),
		}
	}

	errText := strings.TrimSpace(stderr.String())
	if errText == "" {
		errText = runErr.Error()
	}
	return classifyTestError(errText, latency)
}

func classifyTestError(errText string, latency int64) model.RepoTestResult {
	lower := strings.ToLower(errText)
	switch {
	case strings.Contains(lower, "is there a repository at the following location"),
		strings.Contains(lower, "does not exist"),
		strings.Contains(lower, "config file does not exist"),
		strings.Contains(lower, "404 not found"),
		strings.Contains(lower, "stat config: no such file"),
		strings.Contains(lower, "specified key does not exist"):
		return model.RepoTestResult{
			Status:    model.RepoTestNeedsInit,
			Message:   "服务器可连通，但该仓库尚未初始化，可点击「一键初始化」创建。",
			LatencyMs: latency,
		}
	case strings.Contains(lower, "wrong password"),
		strings.Contains(lower, "no key found"),
		strings.Contains(lower, "401 unauthorized"),
		strings.Contains(lower, "403 forbidden"),
		strings.Contains(lower, "authentication failed"),
		strings.Contains(lower, "unable to authenticate"),
		strings.Contains(lower, "accessdenied"),
		strings.Contains(lower, "invalidaccesskeyid"),
		strings.Contains(lower, "signaturedoesnotmatch"),
		strings.Contains(lower, "登录失败"):
		msg := "认证失败：请检查账号密码或 Restic 加密密码"
		return model.RepoTestResult{
			Status:    model.RepoTestAuthFailed,
			Message:   msg + " (" + firstLine(errText) + ")",
			LatencyMs: latency,
		}
	case strings.Contains(lower, "connection refused"),
		strings.Contains(lower, "no route to host"),
		strings.Contains(lower, "i/o timeout"),
		strings.Contains(lower, "context deadline exceeded"),
		strings.Contains(lower, "no such host"),
		strings.Contains(lower, "network is unreachable"),
		strings.Contains(lower, "dial tcp"):
		return model.RepoTestResult{
			Status:    model.RepoTestUnreachable,
			Message:   "无法连接到仓库服务器：" + firstLine(errText),
			LatencyMs: latency,
		}
	default:
		return model.RepoTestResult{
			Status:    model.RepoTestError,
			Message:   firstLine(errText),
			LatencyMs: latency,
		}
	}
}

// InitRepo initializes a new restic repository.
func (c *Client) InitRepo(ctx context.Context, repo model.Repo, sec model.RepoSecrets) error {
	if repo.Type == model.RepoTypeLocal && repo.LocalPath != "" {
		_, _, _ = android.RunOutput(ctx, 5*time.Second, true, "mkdir", "-p", repo.LocalPath)
	}
	cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	cmd, cleanup, err := c.prepareCmd(cctx, repo, sec, "init")
	if err != nil {
		return err
	}
	defer cleanup()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("restic init failed: %s", firstLine(stderr.String()+" "+err.Error()))
	}
	return nil
}

type resticStatsJSON struct {
	TotalSize      uint64 `json:"total_size"`
	TotalFileCount uint64 `json:"total_file_count"`
	TotalBlobCount uint64 `json:"total_blob_count"`
	SnapshotsCount int    `json:"snapshots_count"`
}

// Stats queries actual deduplicated storage usage (raw-data), logical restore size,
// and remote/local volume capacity when supported by the backend protocol.
func (c *Client) Stats(ctx context.Context, repo model.Repo, sec model.RepoSecrets) (model.RepoStats, error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out := model.RepoStats{
		RepoID:    repo.ID,
		UpdatedAt: time.Now().UTC(),
	}

	// 1. Actual deduplicated repository size on remote storage
	rawStats, err := c.runStatsMode(cctx, repo, sec, "raw-data")
	if err != nil {
		return out, err
	}
	out.RepoSizeBytes = rawStats.TotalSize
	out.TotalBlobCount = rawStats.TotalBlobCount
	out.SnapshotCount = rawStats.SnapshotsCount

	// 2. Logical uncompressed restore size (best effort)
	if logStats, err2 := c.runStatsMode(cctx, repo, sec, "restore-size"); err2 == nil {
		out.LogicalSizeBytes = logStats.TotalSize
		if out.SnapshotCount == 0 {
			out.SnapshotCount = logStats.SnapshotsCount
		}
	}

	// 3. Volume/Quota total & free capacity (local df, WebDAV RFC4331 quota, SFTP StatVFS, SMB Statfs)
	if repo.Type == model.RepoTypeLocal && repo.LocalPath != "" {
		total, free, used := android.QueryLocalDiskSpace(cctx, repo.LocalPath)
		out.DiskTotalBytes = total
		out.DiskFreeBytes = free
		out.DiskUsedBytes = used
	} else if usesBridge(repo.Type) {
		if b, err := restbridge.OpenBackend(cctx, repo, sec); err == nil {
			if sp, err2 := b.SpaceUsage(cctx); err2 == nil && sp.TotalBytes > 0 {
				out.DiskTotalBytes = sp.TotalBytes
				out.DiskFreeBytes = sp.FreeBytes
				out.DiskUsedBytes = sp.UsedBytes
			}
			_ = b.Close()
		}
	}

	return out, nil
}

func (c *Client) runStatsMode(ctx context.Context, repo model.Repo, sec model.RepoSecrets, mode string) (resticStatsJSON, error) {
	cmd, cleanup, err := c.prepareCmd(ctx, repo, sec, "stats", "--no-lock", "--mode", mode, "--json")
	if err != nil {
		return resticStatsJSON{}, err
	}
	defer cleanup()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return resticStatsJSON{}, fmt.Errorf("restic stats (%s): %s", mode, firstLine(stderr.String()+" "+err.Error()))
	}
	var st resticStatsJSON
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &st); err != nil {
		return resticStatsJSON{}, fmt.Errorf("parse stats json: %w", err)
	}
	return st, nil
}

type rawSnapshot struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Parent   string    `json:"parent,omitempty"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Paths    []string  `json:"paths"`
	Tags     []string  `json:"tags"`
	Summary  *struct {
		DataAdded           uint64 `json:"data_added"`
		DataAddedPacked     uint64 `json:"data_added_packed"`
		TotalBytesProcessed uint64 `json:"total_bytes_processed"`
		TotalFilesProcessed uint64 `json:"total_files_processed"`
	} `json:"summary,omitempty"`
}

// ListSnapshots lists COBackup snapshots in the repository, optionally filtered by package name or kind.
func (c *Client) ListSnapshots(ctx context.Context, repo model.Repo, sec model.RepoSecrets, pkgFilter string) ([]model.SnapshotInfo, error) {
	cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	tagArg := "cobackup"
	if pkgFilter != "" {
		tagArg = "cobackup,pkg:" + pkgFilter
	}
	args := []string{"snapshots", "--no-lock", "--json", "--tag", tagArg}
	cmd, cleanup, err := c.prepareCmd(cctx, repo, sec, args...)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("restic snapshots: %s", firstLine(stderr.String()+" "+err.Error()))
	}
	var raw []rawSnapshot
	if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
		return []model.SnapshotInfo{}, nil
	}
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		return nil, fmt.Errorf("parse snapshots json: %w", err)
	}

	out := make([]model.SnapshotInfo, 0, len(raw))
	for _, s := range raw {
		info := model.SnapshotInfo{
			ID:            s.ID,
			ShortID:       s.ShortID,
			ParentID:      s.Parent,
			IsIncremental: s.Parent != "",
			Time:          s.Time,
			Kind:          "app",
			Tags:          s.Tags,
			Paths:         s.Paths,
			Hostname:      s.Hostname,
		}
		if info.ShortID == "" && len(info.ID) >= 8 {
			info.ShortID = info.ID[:8]
		}
		if s.Summary != nil {
			info.SummaryBytes = s.Summary.TotalBytesProcessed
			info.FilesCount = s.Summary.TotalFilesProcessed
			if s.Summary.DataAddedPacked > 0 {
				info.DataAddedBytes = s.Summary.DataAddedPacked
			} else {
				info.DataAddedBytes = s.Summary.DataAdded
			}
		}
		for _, t := range s.Tags {
			switch {
			case strings.HasPrefix(t, "kind:"):
				info.Kind = strings.TrimPrefix(t, "kind:")
			case strings.HasPrefix(t, "pkg:"):
				info.PackageName = strings.TrimPrefix(t, "pkg:")
			case strings.HasPrefix(t, "mod:"):
				info.ModuleID = strings.TrimPrefix(t, "mod:")
				info.Kind = "module"
			case strings.HasPrefix(t, "fileset:"):
				info.FileSetID = strings.TrimPrefix(t, "fileset:")
				info.Kind = "files"
			case strings.HasPrefix(t, "label:"):
				info.AppLabel = strings.TrimPrefix(t, "label:")
			case strings.HasPrefix(t, "ver:"):
				info.VersionName = strings.TrimPrefix(t, "ver:")
			case strings.HasPrefix(t, "vcode:"):
				info.VersionCode, _ = strconv.ParseInt(strings.TrimPrefix(t, "vcode:"), 10, 64)
			case strings.HasPrefix(t, "user:"):
				info.UserID, _ = strconv.Atoi(strings.TrimPrefix(t, "user:"))
			case t == "apk:1":
				info.HasAPK = true
			case t == "ext:1":
				info.HasExternal = true
			case t == "dbdelta:1":
				info.IsIncremental = true
			}
		}
		out = append(out, info)
	}
	// Newest first
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

type BackupOptions struct {
	Parent   string
	Tags     []string
	Excludes []string
	Paths    []string
}

type ProgressUpdate struct {
	PercentDone      float64
	BytesDone        uint64
	TotalBytes       uint64
	FilesDone        uint64
	TotalFiles       uint64
	SecondsElapsed   uint64
	SecondsRemaining uint64
	SpeedBps         float64
}

type BackupSummary struct {
	SnapshotID          string
	DataAdded           uint64 // raw (uncompressed) bytes added
	DataAddedPacked     uint64 // actual compressed bytes written to repo
	TotalBytesProcessed uint64
	FilesNew            uint64
	FilesChanged        uint64
	FilesUnmodified     uint64
	HadReadWarnings     bool
	WarningMessage      string
}

// EffectiveDataAdded returns DataAddedPacked when reported by restic, falling back to DataAdded.
func (b BackupSummary) EffectiveDataAdded() uint64 {
	if b.DataAddedPacked > 0 {
		return b.DataAddedPacked
	}
	return b.DataAdded
}

type resticJSONMsg struct {
	MessageType         string  `json:"message_type"`
	PercentDone         float64 `json:"percent_done"`
	BytesDone           uint64  `json:"bytes_done"`
	TotalBytes          uint64  `json:"total_bytes"`
	FilesDone           uint64  `json:"files_done"`
	TotalFiles          uint64  `json:"total_files"`
	SecondsElapsed      uint64  `json:"seconds_elapsed"`
	SecondsRemaining    uint64  `json:"seconds_remaining"`
	BytesRestored       uint64  `json:"bytes_restored"`
	FilesRestored       uint64  `json:"files_restored"`
	SnapshotID          string  `json:"snapshot_id"`
	DataAdded           uint64  `json:"data_added"`
	DataAddedPacked     uint64  `json:"data_added_packed"`
	TotalBytesProcessed uint64  `json:"total_bytes_processed"`
	FilesNew            uint64  `json:"files_new"`
	FilesChanged        uint64  `json:"files_changed"`
	FilesUnmodified     uint64  `json:"files_unmodified"`
}

func (c *Client) Backup(
	ctx context.Context,
	repo model.Repo,
	sec model.RepoSecrets,
	opts BackupOptions,
	onProgress func(ProgressUpdate),
) (BackupSummary, error) {
	summary, stderrStr, err := c.backupOnce(ctx, repo, sec, opts, onProgress)
	if err != nil && summary.SnapshotID == "" && isLockError(err, stderrStr) {
		_ = c.Unlock(ctx, repo, sec, false)
		summary, _, err = c.backupOnce(ctx, repo, sec, opts, onProgress)
	}
	return summary, err
}

func (c *Client) backupOnce(
	ctx context.Context,
	repo model.Repo,
	sec model.RepoSecrets,
	opts BackupOptions,
	onProgress func(ProgressUpdate),
) (BackupSummary, string, error) {
	if len(opts.Paths) == 0 {
		return BackupSummary{}, "", fmt.Errorf("no paths to backup")
	}
	args := []string{"backup", "--json", "--retry-lock", "3m"}
	if opts.Parent != "" {
		args = append(args, "--parent", opts.Parent)
	}
	for _, t := range opts.Tags {
		if t != "" {
			args = append(args, "--tag", t)
		}
	}
	for _, ex := range opts.Excludes {
		if ex != "" {
			args = append(args, "--exclude", ex)
		}
	}
	args = append(args, "--")
	args = append(args, opts.Paths...)

	cmd, cleanup, err := c.prepareCmd(ctx, repo, sec, args...)
	if err != nil {
		return BackupSummary{}, "", err
	}
	defer cleanup()

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return BackupSummary{}, "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return BackupSummary{}, "", err
	}

	var summary BackupSummary
	startTime := time.Now()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var msg resticJSONMsg
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		switch msg.MessageType {
		case "status":
			elapsed := time.Since(startTime).Seconds()
			var speed float64
			if elapsed > 0.2 {
				speed = float64(msg.BytesDone) / elapsed
			}
			if onProgress != nil {
				onProgress(ProgressUpdate{
					PercentDone:      msg.PercentDone,
					BytesDone:        msg.BytesDone,
					TotalBytes:       msg.TotalBytes,
					FilesDone:        msg.FilesDone,
					TotalFiles:       msg.TotalFiles,
					SecondsElapsed:   msg.SecondsElapsed,
					SecondsRemaining: msg.SecondsRemaining,
					SpeedBps:         speed,
				})
			}
		case "summary":
			summary.SnapshotID = msg.SnapshotID
			summary.DataAdded = msg.DataAdded
			summary.DataAddedPacked = msg.DataAddedPacked
			summary.TotalBytesProcessed = msg.TotalBytesProcessed
			summary.FilesNew = msg.FilesNew
			summary.FilesChanged = msg.FilesChanged
			summary.FilesUnmodified = msg.FilesUnmodified
		}
	}

	waitErr := cmd.Wait()
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 3 && summary.SnapshotID != "" {
			summary.HadReadWarnings = true
			summary.WarningMessage = firstLine(stderr.String())
			if summary.WarningMessage == "" {
				summary.WarningMessage = "部分文件不可读（已跳过），快照已完整保存"
			}
			return summary, stderr.String(), nil
		}
		return summary, stderr.String(), fmt.Errorf("restic backup failed: %v (%s)", waitErr, firstLine(stderr.String()))
	}
	return summary, stderr.String(), nil
}

func (c *Client) Restore(
	ctx context.Context,
	repo model.Repo,
	sec model.RepoSecrets,
	snapshotID string,
	targetDir string,
	onProgress func(ProgressUpdate),
) error {
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return err
	}
	cmd, cleanup, err := c.prepareCmd(ctx, repo, sec, "restore", "--no-lock", snapshotID, "--target", targetDir, "--json")
	if err != nil {
		return err
	}
	defer cleanup()

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return err
	}

	startTime := time.Now()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var msg resticJSONMsg
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.MessageType == "status" && onProgress != nil {
			elapsed := time.Since(startTime).Seconds()
			var speed float64
			if elapsed > 0.2 {
				speed = float64(msg.BytesRestored) / elapsed
			}
			onProgress(ProgressUpdate{
				PercentDone:      msg.PercentDone,
				BytesDone:        msg.BytesRestored,
				TotalBytes:       msg.TotalBytes,
				FilesDone:        msg.FilesRestored,
				TotalFiles:       msg.TotalFiles,
				SecondsElapsed:   msg.SecondsElapsed,
				SecondsRemaining: msg.SecondsRemaining,
				SpeedBps:         speed,
			})
		}
	}

	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("restic restore failed: %v (%s)", err, firstLine(stderr.String()))
	}
	return nil
}

func isLockError(err error, stderr string) bool {
	if err == nil {
		return false
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 11 {
		return true
	}
	low := strings.ToLower(stderr + " " + err.Error())
	return strings.Contains(low, "already locked") || strings.Contains(low, "unable to create lock")
}

// Unlock removes stale restic repository locks (or all locks if removeAll is true).
func (c *Client) Unlock(ctx context.Context, repo model.Repo, sec model.RepoSecrets, removeAll bool) error {
	args := []string{"unlock"}
	if removeAll {
		args = append(args, "--remove-all")
	}
	cmd, cleanup, err := c.prepareCmd(ctx, repo, sec, args...)
	if err != nil {
		return err
	}
	defer cleanup()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("restic unlock failed: %v (%s)", err, firstLine(stderr.String()))
	}
	return nil
}

func (c *Client) runSimpleWithUnlockRetry(ctx context.Context, repo model.Repo, sec model.RepoSecrets, opLabel string, args ...string) error {
	for attempt := 0; attempt < 2; attempt++ {
		cmd, cleanup, err := c.prepareCmd(ctx, repo, sec, args...)
		if err != nil {
			return err
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		cleanup()
		if runErr == nil {
			return nil
		}
		if attempt == 0 && isLockError(runErr, stderr.String()) {
			_ = c.Unlock(ctx, repo, sec, false)
			continue
		}
		return fmt.Errorf("%s failed: %v (%s)", opLabel, runErr, firstLine(stderr.String()))
	}
	return nil
}

func (c *Client) Check(ctx context.Context, repo model.Repo, sec model.RepoSecrets) error {
	return c.runSimpleWithUnlockRetry(ctx, repo, sec, "restic check", "check", "--retry-lock", "3m")
}

func (c *Client) Prune(ctx context.Context, repo model.Repo, sec model.RepoSecrets) error {
	return c.runSimpleWithUnlockRetry(ctx, repo, sec, "restic prune", "prune", "--retry-lock", "3m")
}

// RestoreInclude restores only specific paths from snapshotID into targetDir (used to fetch
// base SQLite files needed for 4 KiB page-delta reconstruction without pulling the entire snapshot).
func (c *Client) RestoreInclude(
	ctx context.Context,
	repo model.Repo,
	sec model.RepoSecrets,
	snapshotID string,
	targetDir string,
	includePaths []string,
) error {
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return err
	}
	args := []string{"restore", "--no-lock", snapshotID, "--target", targetDir}
	for _, p := range includePaths {
		if p != "" {
			if !strings.HasPrefix(p, "/") {
				p = "/" + p
			}
			args = append(args, "--include", p)
		}
	}
	cmd, cleanup, err := c.prepareCmd(ctx, repo, sec, args...)
	if err != nil {
		return err
	}
	defer cleanup()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("restic restore include %s failed: %v (%s)", snapshotID, err, firstLine(stderr.String()))
	}
	return nil
}

func (c *Client) Forget(ctx context.Context, repo model.Repo, sec model.RepoSecrets, keepLast int, prune bool) (string, error) {
	if keepLast <= 0 {
		return "", nil
	}
	snaps, err := c.ListSnapshots(ctx, repo, sec, "")
	if err != nil {
		return "", fmt.Errorf("list snapshots for forget: %w", err)
	}
	// Group app snapshots per package (ListSnapshots already returns newest-first).
	byPkg := make(map[string][]model.SnapshotInfo)
	for _, s := range snaps {
		if s.Kind == "app" && s.PackageName != "" {
			byPkg[s.PackageName] = append(byPkg[s.PackageName], s)
		}
	}
	// Collect all DB base snapshot IDs referenced by any retained snapshot so Forget NEVER
	// deletes a base snapshot while a retained 4 KiB page-delta snapshot still depends on it.
	protectedBases := make(map[string]bool)
	for _, list := range byPkg {
		limit := keepLast
		if limit > len(list) {
			limit = len(list)
		}
		for _, kept := range list[:limit] {
			for _, t := range kept.Tags {
				if strings.HasPrefix(t, "dbbase:") {
					protectedBases[strings.TrimPrefix(t, "dbbase:")] = true
				}
			}
		}
	}

	var toDelete []string
	var notes []string
	for pkg, list := range byPkg {
		if len(list) <= keepLast {
			continue
		}
		pkgDel := 0
		for _, old := range list[keepLast:] {
			if protectedBases[old.ID] || protectedBases[old.ShortID] {
				continue
			}
			toDelete = append(toDelete, old.ID)
			pkgDel++
		}
		if pkgDel > 0 {
			notes = append(notes, fmt.Sprintf("%s: -%d", pkg, pkgDel))
		}
	}
	removedAny := false
	if len(toDelete) > 0 {
		args := append([]string{"forget", "--retry-lock", "3m"}, toDelete...)
		if err := c.runSimpleWithUnlockRetry(ctx, repo, sec, "restic forget", args...); err != nil {
			return "", err
		}
		removedAny = true
	}
	if prune && removedAny {
		if err := c.Prune(ctx, repo, sec); err != nil {
			return "", err
		}
		notes = append(notes, "prune completed")
	}
	return strings.Join(notes, "; "), nil
}

// findBlockedBaseDeletions checks whether deleting toDeleteIDs would orphan any remaining
// 4 KiB page-delta snapshot (tagged with dbbase:<baseID>). Returns a map of
// baseShortID -> dependent shortIDs that are NOT in toDeleteIDs.
func findBlockedBaseDeletions(allSnaps []model.SnapshotInfo, toDeleteIDs []string) map[string][]string {
	delSet := make(map[string]bool, len(toDeleteIDs)*2)
	byID := make(map[string]model.SnapshotInfo, len(allSnaps))
	for _, s := range allSnaps {
		byID[s.ID] = s
		if s.ShortID != "" {
			byID[s.ShortID] = s
		}
	}
	for _, rawID := range toDeleteIDs {
		delSet[rawID] = true
		if s, ok := byID[rawID]; ok {
			delSet[s.ID] = true
			if s.ShortID != "" {
				delSet[s.ShortID] = true
			}
		}
	}
	blocked := make(map[string][]string)
	for _, s := range allSnaps {
		if delSet[s.ID] || (s.ShortID != "" && delSet[s.ShortID]) {
			continue // this dependent snapshot is also being deleted
		}
		for _, t := range s.Tags {
			if !strings.HasPrefix(t, "dbbase:") {
				continue
			}
			baseRef := strings.TrimPrefix(t, "dbbase:")
			if delSet[baseRef] {
				baseKey := baseRef
				if len(baseKey) > 8 {
					baseKey = baseKey[:8]
				}
				depShort := s.ShortID
				if depShort == "" && len(s.ID) >= 8 {
					depShort = s.ID[:8]
				}
				blocked[baseKey] = append(blocked[baseKey], "#"+depShort)
			}
		}
	}
	return blocked
}

func formatBlockedBaseError(blocked map[string][]string) error {
	var parts []string
	for baseShort, deps := range blocked {
		parts = append(parts, fmt.Sprintf("基准 #%s 正被 %d 份页级增量快照（%s）依赖", baseShort, len(deps), strings.Join(deps, ", ")))
	}
	return fmt.Errorf("禁止删除受保护的数据库基准快照：%s。请先删除依赖它的增量快照，或在多选中一并勾选删除", strings.Join(parts, "；"))
}

func (c *Client) DeleteSnapshot(ctx context.Context, repo model.Repo, sec model.RepoSecrets, snapshotID string, prune bool) error {
	return c.DeleteSnapshotsBatch(ctx, repo, sec, []string{snapshotID}, prune)
}

func (c *Client) DeleteSnapshotsBatch(ctx context.Context, repo model.Repo, sec model.RepoSecrets, snapshotIDs []string, prune bool) error {
	var cleanIDs []string
	for _, id := range snapshotIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			cleanIDs = append(cleanIDs, id)
		}
	}
	if len(cleanIDs) == 0 {
		return nil
	}
	// Check whether any targeted snapshot is still referenced as a DB base by a retained delta snapshot.
	if allSnaps, err := c.ListSnapshots(ctx, repo, sec, ""); err == nil && len(allSnaps) > 0 {
		if blocked := findBlockedBaseDeletions(allSnaps, cleanIDs); len(blocked) > 0 {
			return formatBlockedBaseError(blocked)
		}
	}
	args := []string{"forget", "--retry-lock", "3m"}
	if prune {
		args = append(args, "--prune")
	}
	args = append(args, cleanIDs...)
	label := "restic forget"
	if len(cleanIDs) == 1 {
		label = "restic forget " + cleanIDs[0]
	}
	return c.runSimpleWithUnlockRetry(ctx, repo, sec, label, args...)
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}
