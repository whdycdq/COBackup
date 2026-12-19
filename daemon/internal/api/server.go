package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cobackup/daemon/internal/android"
	"cobackup/daemon/internal/engine"
	"cobackup/daemon/internal/model"
	"cobackup/daemon/internal/restic"
	"cobackup/daemon/internal/scheduler"
	"cobackup/daemon/internal/store"
)

// Server exposes the loopback REST API + SSE event stream secured by Bearer Token.
type Server struct {
	token         string
	startedAt     time.Time
	resticVersion string
	store         *store.Store
	restic        *restic.Client
	engine        *engine.Engine
	scheduler     *scheduler.Scheduler
	wakeLock      *android.WakeLock
	mux           *http.ServeMux
}

func NewServer(
	token string,
	resticVersion string,
	st *store.Store,
	rc *restic.Client,
	eng *engine.Engine,
	sched *scheduler.Scheduler,
	wl *android.WakeLock,
) *Server {
	s := &Server{
		token:         token,
		startedAt:     time.Now(),
		resticVersion: resticVersion,
		store:         st,
		restic:        rc,
		engine:        eng,
		scheduler:     sched,
		wakeLock:      wl,
		mux:           http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized: invalid or missing bearer token")
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) authorize(r *http.Request) bool {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	var provided string
	if strings.HasPrefix(auth, "Bearer ") {
		provided = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	} else if q := r.URL.Query().Get("token"); q != "" {
		provided = q
	}
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/device/status", s.handleDeviceStatus)

	s.mux.HandleFunc("GET /api/v1/config", s.handleGetConfig)
	s.mux.HandleFunc("PUT /api/v1/config", s.handlePutConfig)

	// Repos & Space Monitoring
	s.mux.HandleFunc("GET /api/v1/repos", s.handleListRepos)
	s.mux.HandleFunc("POST /api/v1/repos", s.handleCreateRepo)
	s.mux.HandleFunc("PUT /api/v1/repos/{id}", s.handleUpdateRepo)
	s.mux.HandleFunc("DELETE /api/v1/repos/{id}", s.handleDeleteRepo)
	s.mux.HandleFunc("POST /api/v1/repos/{id}/test", s.handleTestRepo)
	s.mux.HandleFunc("POST /api/v1/repos/{id}/init", s.handleInitRepo)
	s.mux.HandleFunc("GET /api/v1/repos/{id}/stats", s.handleRepoStats)
	s.mux.HandleFunc("POST /api/v1/repos/{id}/prune", s.handlePruneRepo)
	s.mux.HandleFunc("POST /api/v1/repos/{id}/unlock", s.handleUnlockRepo)
	s.mux.HandleFunc("GET /api/v1/repos/{id}/snapshots", s.handleListSnapshots)
	s.mux.HandleFunc("DELETE /api/v1/repos/{id}/snapshots/{snapId}", s.handleDeleteSnapshot)
	s.mux.HandleFunc("POST /api/v1/repos/{id}/snapshots/delete-batch", s.handleDeleteSnapshotsBatch)
	s.mux.HandleFunc("POST /api/v1/repos/{id}/forget", s.handleForgetRepo)

	// KernelSU Modules & Storage Browser
	s.mux.HandleFunc("GET /api/v1/modules", s.handleListModules)
	s.mux.HandleFunc("GET /api/v1/storage/browse", s.handleBrowseStorage)
	s.mux.HandleFunc("GET /api/v1/file-targets", s.handleListFileTargets)
	s.mux.HandleFunc("POST /api/v1/file-targets", s.handleCreateFileTarget)
	s.mux.HandleFunc("DELETE /api/v1/file-targets/{id}", s.handleDeleteFileTarget)

	// Jobs (Apps, Modules, Storage Files)
	s.mux.HandleFunc("POST /api/v1/jobs/backup", s.handleStartBackup)
	s.mux.HandleFunc("POST /api/v1/jobs/restore", s.handleStartRestore)
	s.mux.HandleFunc("POST /api/v1/jobs/backup-modules", s.handleStartModuleBackup)
	s.mux.HandleFunc("POST /api/v1/jobs/restore-modules", s.handleStartModuleRestore)
	s.mux.HandleFunc("POST /api/v1/jobs/backup-adb", s.handleStartAdbEnvBackup)
	s.mux.HandleFunc("POST /api/v1/jobs/restore-adb", s.handleStartAdbEnvRestore)
	s.mux.HandleFunc("POST /api/v1/jobs/backup-files", s.handleStartFileBackup)
	s.mux.HandleFunc("POST /api/v1/jobs/restore-files", s.handleStartFileRestore)
	s.mux.HandleFunc("POST /api/v1/jobs/restore-batch", s.handleStartBatchRestore)
	s.mux.HandleFunc("GET /api/v1/jobs/current", s.handleCurrentJob)
	s.mux.HandleFunc("POST /api/v1/jobs/{opid}/cancel", s.handleCancelJob)

	s.mux.HandleFunc("GET /api/v1/events", s.handleSSE)

	// Schedules & Audit Logs
	s.mux.HandleFunc("GET /api/v1/schedules", s.handleListSchedules)
	s.mux.HandleFunc("POST /api/v1/schedules", s.handleCreateSchedule)
	s.mux.HandleFunc("PUT /api/v1/schedules/{id}", s.handleUpdateSchedule)
	s.mux.HandleFunc("DELETE /api/v1/schedules/{id}", s.handleDeleteSchedule)
	s.mux.HandleFunc("POST /api/v1/schedules/{id}/run", s.handleRunSchedule)

	s.mux.HandleFunc("GET /api/v1/logs", s.handleLogs)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetConfig()
	tz := android.SyncSystemTimezone(r.Context())
	activeID := ""
	if cur := s.engine.CurrentJob(); cur != nil {
		activeID = cur.OpID
	}
	writeJSON(w, http.StatusOK, model.HealthResponse{
		Status:        "ok",
		Version:       model.DaemonVersion,
		UptimeSeconds: int64(time.Since(s.startedAt).Seconds()),
		ResticVersion: s.resticVersion,
		WakeLockHeld:  s.wakeLock.IsHeld(),
		ActiveJobID:   activeID,
		Timezone:      tz,
		ServerTime:    time.Now().Format(time.RFC3339),
		Device:        android.GetDeviceStatus(r.Context(), cfg.DefaultUserID),
	})
}

func (s *Server) handleDeviceStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetConfig()
	writeJSON(w, http.StatusOK, android.GetDeviceStatus(r.Context(), cfg.DefaultUserID))
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.GetConfig())
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var cfg model.Config
	if err := decodeJSON(r, &cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// --- Repos ---

func (s *Server) handleListRepos(w http.ResponseWriter, r *http.Request) {
	repos, err := s.store.ListRepos()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, repos)
}

func (s *Server) handleCreateRepo(w http.ResponseWriter, r *http.Request) {
	var req model.RepoUpsertRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateRepoRequest(req, true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	now := time.Now().UTC()
	repo := model.Repo{
		ID:          store.NewID("repo"),
		Name:        strings.TrimSpace(req.Name),
		Type:        req.Type,
		ServerURL:   strings.TrimSpace(req.ServerURL),
		Host:        strings.TrimSpace(req.Host),
		Port:        req.Port,
		Bucket:      strings.TrimSpace(req.Bucket),
		Region:      strings.TrimSpace(req.Region),
		Share:       strings.TrimSpace(req.Share),
		Domain:      strings.TrimSpace(req.Domain),
		Subpath:     strings.Trim(strings.TrimSpace(req.Subpath), "/"),
		Username:    strings.TrimSpace(req.Username),
		LocalPath:   strings.TrimSpace(req.LocalPath),
		UseTLS:      req.UseTLS,
		InsecureTLS: req.InsecureTLS,
		HasSecret:   true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	sec := &model.RepoSecrets{
		RestPassword: req.RestPassword,
		PrivateKey:   req.PrivateKey,
		RepoPassword: req.RepoPassword,
	}
	if err := s.store.UpsertRepo(repo, sec); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, repo)
}

func (s *Server) handleUpdateRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.store.GetRepo(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var req model.RepoUpsertRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateRepoRequest(req, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	existing.Name = strings.TrimSpace(req.Name)
	existing.Type = req.Type
	existing.ServerURL = strings.TrimSpace(req.ServerURL)
	existing.Host = strings.TrimSpace(req.Host)
	existing.Port = req.Port
	existing.Bucket = strings.TrimSpace(req.Bucket)
	existing.Region = strings.TrimSpace(req.Region)
	existing.Share = strings.TrimSpace(req.Share)
	existing.Domain = strings.TrimSpace(req.Domain)
	existing.Subpath = strings.Trim(strings.TrimSpace(req.Subpath), "/")
	existing.Username = strings.TrimSpace(req.Username)
	existing.LocalPath = strings.TrimSpace(req.LocalPath)
	existing.UseTLS = req.UseTLS
	existing.InsecureTLS = req.InsecureTLS
	existing.UpdatedAt = time.Now().UTC()

	var secPtr *model.RepoSecrets
	if req.RestPassword != "" || req.RepoPassword != "" || req.PrivateKey != "" {
		curSec, _ := s.store.GetRepoSecrets(id)
		if req.RestPassword != "" {
			curSec.RestPassword = req.RestPassword
		}
		if req.PrivateKey != "" {
			curSec.PrivateKey = req.PrivateKey
		}
		if req.RepoPassword != "" {
			curSec.RepoPassword = req.RepoPassword
		}
		secPtr = &curSec
		existing.HasSecret = true
	}

	if err := s.store.UpsertRepo(existing, secPtr); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, existing)
}

func (s *Server) handleDeleteRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteRepo(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "repo not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleTestRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeJSON(w, http.StatusOK, model.RepoTestResult{
			Status:  model.RepoTestAuthFailed,
			Message: "无法读取仓库凭据，请重新保存密码或确认设备已解锁",
		})
		return
	}
	res := s.restic.TestRepo(r.Context(), repo, sec)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleInitRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repo credentials not found")
		return
	}
	if err := s.restic.InitRepo(r.Context(), repo, sec); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "initialized"})
}

func (s *Server) handleRepoStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repo credentials not found")
		return
	}
	stats, err := s.restic.Stats(r.Context(), repo, sec)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handlePruneRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repo credentials not found")
		return
	}
	if err := s.restic.Prune(r.Context(), repo, sec); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "pruned"})
}

func (s *Server) handleListSnapshots(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repo credentials not found")
		return
	}
	pkgFilter := r.URL.Query().Get("pkg")
	snaps, err := s.restic.ListSnapshots(r.Context(), repo, sec, pkgFilter)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snaps)
}

func (s *Server) handleUnlockRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	removeAll := r.URL.Query().Get("all") == "true"
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repo credentials not found")
		return
	}
	if err := s.restic.Unlock(r.Context(), repo, sec, removeAll); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "unlocked"})
}

func (s *Server) handleDeleteSnapshot(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snapID := r.PathValue("snapId")
	prune := r.URL.Query().Get("prune") == "true"
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repo credentials not found")
		return
	}
	if err := s.restic.DeleteSnapshot(r.Context(), repo, sec, snapID, prune); err != nil {
		status := http.StatusBadGateway
		if strings.Contains(err.Error(), "禁止删除受保护的数据库基准快照") {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleDeleteSnapshotsBatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		SnapshotIDs []string `json:"snapshotIds"`
		Prune       bool     `json:"prune"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.SnapshotIDs) == 0 {
		writeError(w, http.StatusBadRequest, "snapshotIds is empty")
		return
	}
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repo credentials not found")
		return
	}
	if err := s.restic.DeleteSnapshotsBatch(r.Context(), repo, sec, req.SnapshotIDs, req.Prune); err != nil {
		status := http.StatusBadGateway
		if strings.Contains(err.Error(), "禁止删除受保护的数据库基准快照") {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "count": len(req.SnapshotIDs)})
}

func (s *Server) handleForgetRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.store.GetRepo(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "repo not found")
		return
	}
	sec, err := s.store.GetRepoSecrets(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repo credentials not found")
		return
	}
	var body struct {
		KeepLast int  `json:"keepLast"`
		Prune    bool `json:"prune"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.restic.Forget(r.Context(), repo, sec, body.KeepLast, body.Prune)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "summary": out})
}

// --- KernelSU Modules & Storage Browser ---

func (s *Server) handleListModules(w http.ResponseWriter, r *http.Request) {
	mods, err := android.ListKsuModules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, mods)
}

func (s *Server) handleBrowseStorage(w http.ResponseWriter, r *http.Request) {
	reqPath := r.URL.Query().Get("path")
	entries, resolvedPath, err := android.BrowseStorage(r.Context(), reqPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    resolvedPath,
		"entries": entries,
	})
}

func (s *Server) handleListFileTargets(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListFileTargets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateFileTarget(w http.ResponseWriter, r *http.Request) {
	var t model.FileBackupTarget
	if err := decodeJSON(r, &t); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(t.Name) == "" || len(t.Paths) == 0 {
		writeError(w, http.StatusBadRequest, "名称和至少一条备份路径不能为空")
		return
	}
	now := time.Now().UTC()
	if t.ID == "" {
		t.ID = store.NewID("ft")
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	if err := s.store.UpsertFileTarget(t); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleDeleteFileTarget(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteFileTarget(id); err != nil {
		writeError(w, http.StatusNotFound, "file target not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Jobs ---

func (s *Server) handleStartBackup(w http.ResponseWriter, r *http.Request) {
	var req model.BackupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartBackup(req)
	writeJobStartResp(w, opID, err)
}

func (s *Server) handleStartRestore(w http.ResponseWriter, r *http.Request) {
	var req model.RestoreRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartRestore(req)
	writeJobStartResp(w, opID, err)
}

func (s *Server) handleStartModuleBackup(w http.ResponseWriter, r *http.Request) {
	var req model.ModuleBackupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartModuleBackup(req)
	writeJobStartResp(w, opID, err)
}

func (s *Server) handleStartModuleRestore(w http.ResponseWriter, r *http.Request) {
	var req model.ModuleRestoreRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartModuleRestore(req)
	writeJobStartResp(w, opID, err)
}

func (s *Server) handleStartAdbEnvBackup(w http.ResponseWriter, r *http.Request) {
	var req model.AdbEnvBackupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartAdbEnvBackup(req)
	writeJobStartResp(w, opID, err)
}

func (s *Server) handleStartAdbEnvRestore(w http.ResponseWriter, r *http.Request) {
	var req model.AdbEnvRestoreRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartAdbEnvRestore(req)
	writeJobStartResp(w, opID, err)
}

func (s *Server) handleStartFileBackup(w http.ResponseWriter, r *http.Request) {
	var req model.FileBackupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartFileBackup(req)
	writeJobStartResp(w, opID, err)
}

func (s *Server) handleStartFileRestore(w http.ResponseWriter, r *http.Request) {
	var req model.FileRestoreRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartFileRestore(req)
	writeJobStartResp(w, opID, err)
}

func (s *Server) handleStartBatchRestore(w http.ResponseWriter, r *http.Request) {
	var req model.BatchRestoreRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opID, err := s.engine.StartBatchRestore(req)
	writeJobStartResp(w, opID, err)
}

func writeJobStartResp(w http.ResponseWriter, opID string, err error) {
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, engine.ErrJobAlreadyRunning) {
			code = http.StatusConflict
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"opId": opID})
}

func (s *Server) handleCurrentJob(w http.ResponseWriter, r *http.Request) {
	job := s.engine.CurrentOrLastJob()
	if job == nil {
		writeJSON(w, http.StatusOK, map[string]any{"job": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	opID := r.PathValue("opid")
	if !s.engine.CancelJob(opID) {
		writeError(w, http.StatusNotFound, "no matching running job")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelling"})
}

// --- SSE ---

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.engine.Subscribe()
	defer unsub()

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
			flusher.Flush()
		case <-ping.C:
			fmt.Fprintf(w, ": ping %d\n\n", time.Now().Unix())
			flusher.Flush()
		}
	}
}

// --- Schedules ---

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListSchedules()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	var sc model.Schedule
	if err := decodeJSON(r, &sc); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if sc.Name == "" || sc.RepoID == "" {
		writeError(w, http.StatusBadRequest, "name and repoId are required")
		return
	}
	if sc.Scope == "" {
		sc.Scope = "all_user"
	}
	now := time.Now().UTC()
	sc.ID = store.NewID("sch")
	sc.CreatedAt = now
	sc.UpdatedAt = now
	if err := s.store.UpsertSchedule(sc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.scheduler.NotifyChanged()
	writeJSON(w, http.StatusCreated, sc)
}

func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	old, err := s.store.GetSchedule(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	var sc model.Schedule
	if err := decodeJSON(r, &sc); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sc.ID = id
	sc.CreatedAt = old.CreatedAt
	sc.LastRunAt = old.LastRunAt
	sc.LastStatus = old.LastStatus
	sc.LastMessage = old.LastMessage
	sc.UpdatedAt = time.Now().UTC()
	if sc.Scope == "" {
		sc.Scope = "all_user"
	}
	if err := s.store.UpsertSchedule(sc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.scheduler.NotifyChanged()
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteSchedule(id); err != nil {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	s.scheduler.NotifyChanged()
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleRunSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	force := r.URL.Query().Get("force") != "false"
	opID, err := s.scheduler.TriggerSchedule(id, force)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"opId": opID})
}

// --- Logs ---

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if q := r.URL.Query().Get("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	logs, err := s.store.ListAudits(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

// --- Helpers ---

func validateRepoRequest(req model.RepoUpsertRequest, requirePassword bool) error {
	if strings.TrimSpace(req.Name) == "" {
		return fmt.Errorf("仓库名称不能为空")
	}
	switch req.Type {
	case model.RepoTypeREST, model.RepoTypeWebDAV:
		if strings.TrimSpace(req.ServerURL) == "" {
			return fmt.Errorf("服务器地址不能为空")
		}
	case model.RepoTypeLocal:
		if strings.TrimSpace(req.LocalPath) == "" {
			return fmt.Errorf("本地仓库路径不能为空")
		}
	case model.RepoTypeS3:
		if strings.TrimSpace(req.ServerURL) == "" || strings.TrimSpace(req.Bucket) == "" {
			return fmt.Errorf("S3 Endpoint 与 Bucket 不能为空")
		}
	case model.RepoTypeSFTP, model.RepoTypeFTP:
		if strings.TrimSpace(req.Host) == "" {
			return fmt.Errorf("服务器主机地址不能为空")
		}
	case model.RepoTypeSMB:
		if strings.TrimSpace(req.Host) == "" || strings.TrimSpace(req.Share) == "" {
			return fmt.Errorf("SMB 主机地址与共享名称不能为空")
		}
	case model.RepoTypeAzure:
		if strings.TrimSpace(req.Bucket) == "" || strings.TrimSpace(req.Username) == "" {
			return fmt.Errorf("Azure 存储账号与 Container 不能为空")
		}
	case model.RepoTypeCustom:
		if strings.TrimSpace(req.ServerURL) == "" {
			return fmt.Errorf("自定义 Restic 仓库 URI 不能为空")
		}
	default:
		return fmt.Errorf("不支持的仓库协议类型: %s", req.Type)
	}
	if requirePassword && req.RepoPassword == "" {
		return fmt.Errorf("Restic 加密密码不能为空")
	}
	return nil
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
