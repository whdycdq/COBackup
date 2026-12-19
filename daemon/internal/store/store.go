package store

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"cobackup/daemon/internal/model"
)

var ErrNotFound = errors.New("not found")

// Store handles thread-safe atomic persistence for config, repos, secrets, schedules, and audit logs.
type Store struct {
	mu      sync.RWMutex
	dataDir string
	credDir string
}

func New(dataDir, credDir string) (*Store, error) {
	dirs := []string{
		dataDir,
		filepath.Join(dataDir, "run"),
		filepath.Join(dataDir, "cache"),
		filepath.Join(dataDir, "logs"),
		filepath.Join(dataDir, "staging"),
		filepath.Join(dataDir, "meta"),
		filepath.Join(dataDir, "dbidx"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	// credDir may live on CE storage (/data/misc_ce/0/cobackup/creds); try creating it,
	// but don't fail startup if device hasn't been unlocked yet.
	_ = os.MkdirAll(credDir, 0o700)
	return &Store{
		dataDir: dataDir,
		credDir: credDir,
	}, nil
}

func (s *Store) DataDir() string  { return s.dataDir }
func (s *Store) CredDir() string  { return s.credDir }
func (s *Store) CacheDir() string { return filepath.Join(s.dataDir, "cache") }
func (s *Store) StageDir() string { return filepath.Join(s.dataDir, "staging") }
func (s *Store) MetaDir() string    { return filepath.Join(s.dataDir, "meta") }
func (s *Store) DBIndexDir() string { return filepath.Join(s.dataDir, "dbidx") }
func (s *Store) LogsDir() string    { return filepath.Join(s.dataDir, "logs") }
func (s *Store) TokenPath() string {
	return filepath.Join(s.dataDir, "run", "token")
}

// EnsureToken reads or generates a 32-byte random hex token written with 0600 permissions.
func (s *Store) EnsureToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	if err := atomicWriteFile(s.TokenPath(), []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

// --- Config ---

func (s *Store) GetConfig() model.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cfg := model.DefaultConfig()
	raw, err := os.ReadFile(filepath.Join(s.dataDir, "config.json"))
	if err != nil {
		return cfg
	}
	_ = json.Unmarshal(raw, &cfg)
	return cfg
}

func (s *Store) SaveConfig(cfg model.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return atomicWriteJSON(filepath.Join(s.dataDir, "config.json"), cfg, 0o600)
}

// --- Repos & Secrets ---

func (s *Store) ListRepos() ([]model.Repo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	repos, err := s.readReposLocked()
	if err != nil {
		return nil, err
	}
	for i := range repos {
		_, err := os.Stat(s.secretPath(repos[i].ID))
		repos[i].HasSecret = err == nil
	}
	return repos, nil
}

func (s *Store) GetRepo(id string) (model.Repo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	repos, err := s.readReposLocked()
	if err != nil {
		return model.Repo{}, err
	}
	for _, r := range repos {
		if r.ID == id {
			_, statErr := os.Stat(s.secretPath(r.ID))
			r.HasSecret = statErr == nil
			return r, nil
		}
	}
	return model.Repo{}, ErrNotFound
}

func (s *Store) UpsertRepo(repo model.Repo, secrets *model.RepoSecrets) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	repos, err := s.readReposLocked()
	if err != nil {
		return err
	}
	replaced := false
	for i := range repos {
		if repos[i].ID == repo.ID {
			repos[i] = repo
			replaced = true
			break
		}
	}
	if !replaced {
		repos = append(repos, repo)
	}
	if secrets != nil {
		if err := s.saveSecretsLocked(repo.ID, *secrets); err != nil {
			return err
		}
	}
	return atomicWriteJSON(filepath.Join(s.dataDir, "repos.json"), repos, 0o600)
}

func (s *Store) DeleteRepo(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	repos, err := s.readReposLocked()
	if err != nil {
		return err
	}
	out := make([]model.Repo, 0, len(repos))
	found := false
	for _, r := range repos {
		if r.ID == id {
			found = true
			continue
		}
		out = append(out, r)
	}
	if !found {
		return ErrNotFound
	}
	_ = os.Remove(s.secretPath(id))
	return atomicWriteJSON(filepath.Join(s.dataDir, "repos.json"), out, 0o600)
}

func (s *Store) GetRepoSecrets(id string) (model.RepoSecrets, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, err := os.ReadFile(s.secretPath(id))
	if err != nil {
		if os.IsNotExist(err) {
			return model.RepoSecrets{}, ErrNotFound
		}
		return model.RepoSecrets{}, err
	}
	var sec model.RepoSecrets
	if err := json.Unmarshal(raw, &sec); err != nil {
		return model.RepoSecrets{}, err
	}
	return sec, nil
}

func (s *Store) secretPath(id string) string {
	return filepath.Join(s.credDir, id+".json")
}

func (s *Store) saveSecretsLocked(id string, sec model.RepoSecrets) error {
	if err := os.MkdirAll(s.credDir, 0o700); err != nil {
		return fmt.Errorf("create cred dir %s: %w", s.credDir, err)
	}
	return atomicWriteJSON(s.secretPath(id), sec, 0o600)
}

func (s *Store) readReposLocked() ([]model.Repo, error) {
	raw, err := os.ReadFile(filepath.Join(s.dataDir, "repos.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return []model.Repo{}, nil
		}
		return nil, err
	}
	var repos []model.Repo
	if err := json.Unmarshal(raw, &repos); err != nil {
		return nil, err
	}
	return repos, nil
}

// --- Schedules ---

func (s *Store) ListSchedules() ([]model.Schedule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readSchedulesLocked()
}

func (s *Store) GetSchedule(id string) (model.Schedule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list, err := s.readSchedulesLocked()
	if err != nil {
		return model.Schedule{}, err
	}
	for _, sc := range list {
		if sc.ID == id {
			return sc, nil
		}
	}
	return model.Schedule{}, ErrNotFound
}

func (s *Store) UpsertSchedule(sc model.Schedule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readSchedulesLocked()
	if err != nil {
		return err
	}
	replaced := false
	for i := range list {
		if list[i].ID == sc.ID {
			list[i] = sc
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, sc)
	}
	return atomicWriteJSON(filepath.Join(s.dataDir, "schedules.json"), list, 0o600)
}

func (s *Store) DeleteSchedule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readSchedulesLocked()
	if err != nil {
		return err
	}
	out := make([]model.Schedule, 0, len(list))
	found := false
	for _, sc := range list {
		if sc.ID == id {
			found = true
			continue
		}
		out = append(out, sc)
	}
	if !found {
		return ErrNotFound
	}
	return atomicWriteJSON(filepath.Join(s.dataDir, "schedules.json"), out, 0o600)
}

func (s *Store) readSchedulesLocked() ([]model.Schedule, error) {
	raw, err := os.ReadFile(filepath.Join(s.dataDir, "schedules.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return []model.Schedule{}, nil
		}
		return nil, err
	}
	var list []model.Schedule
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// --- Saved File Backup Targets ---

func (s *Store) ListFileTargets() ([]model.FileBackupTarget, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readFileTargetsLocked()
}

func (s *Store) UpsertFileTarget(t model.FileBackupTarget) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readFileTargetsLocked()
	if err != nil {
		return err
	}
	replaced := false
	for i := range list {
		if list[i].ID == t.ID {
			list[i] = t
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, t)
	}
	return atomicWriteJSON(filepath.Join(s.dataDir, "file_targets.json"), list, 0o600)
}

func (s *Store) DeleteFileTarget(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readFileTargetsLocked()
	if err != nil {
		return err
	}
	out := make([]model.FileBackupTarget, 0, len(list))
	found := false
	for _, t := range list {
		if t.ID == id {
			found = true
			continue
		}
		out = append(out, t)
	}
	if !found {
		return ErrNotFound
	}
	return atomicWriteJSON(filepath.Join(s.dataDir, "file_targets.json"), out, 0o600)
}

func (s *Store) readFileTargetsLocked() ([]model.FileBackupTarget, error) {
	raw, err := os.ReadFile(filepath.Join(s.dataDir, "file_targets.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return []model.FileBackupTarget{}, nil
		}
		return nil, err
	}
	var list []model.FileBackupTarget
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// --- Audit Logs ---

func (s *Store) AppendAudit(rec model.AuditRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := filepath.Join(s.LogsDir(), "audit.jsonl")
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// ListAudits returns the latest N audit records (newest first).
func (s *Store) ListAudits(limit int) ([]model.AuditRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := filepath.Join(s.LogsDir(), "audit.jsonl")
	f, err := os.Open(p)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.AuditRecord{}, nil
		}
		return nil, err
	}
	defer f.Close()

	var all []model.AuditRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec model.AuditRecord
		if err := json.Unmarshal(line, &rec); err == nil {
			all = append(all, rec)
		}
	}
	// Reverse to newest first
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// --- Helpers ---

func NewID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func atomicWriteJSON(path string, v any, mode os.FileMode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return atomicWriteFile(path, b, mode)
}

func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
