package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"cobackup/daemon/internal/android"
	"cobackup/daemon/internal/engine"
	"cobackup/daemon/internal/model"
	"cobackup/daemon/internal/restic"
	"cobackup/daemon/internal/scheduler"
	"cobackup/daemon/internal/store"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	tmp := t.TempDir()
	st, err := store.New(filepath.Join(tmp, "data"), filepath.Join(tmp, "creds"))
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	tok, err := st.EnsureToken()
	if err != nil {
		t.Fatalf("EnsureToken: %v", err)
	}
	wl := android.NewWakeLock()
	rc := restic.NewClient("restic", st.CacheDir())
	eng := engine.New(st, rc, wl)
	sched := scheduler.New(st, eng)
	srv := NewServer(tok, "restic 0.20.0", st, rc, eng, sched, wl)
	return srv, tok
}

func TestAuthAndCRUD(t *testing.T) {
	srv, tok := newTestServer(t)

	// 1. Unauthorized request must fail with 401
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 2. Authorized health check
	req = httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 health, got %d: %s", rec.Code, rec.Body.String())
	}
	var health model.HealthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if health.Version != model.DaemonVersion || health.WakeLockHeld {
		t.Fatalf("unexpected health: %+v", health)
	}

	// 3. Create Repo
	createPayload, _ := json.Marshal(model.RepoUpsertRequest{
		Name:         "Home LAN",
		Type:         model.RepoTypeREST,
		ServerURL:    "http://192.168.123.161:8001",
		Subpath:      "cobackup",
		Username:     "restic",
		RestPassword: "secret_rest_password",
		RepoPassword: "secret_repo_password",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/repos", bytes.NewReader(createPayload))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create repo, got %d: %s", rec.Code, rec.Body.String())
	}
	var created model.Repo
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created repo: %v", err)
	}
	if created.ID == "" || !created.HasSecret {
		t.Fatalf("unexpected created repo: %+v", created)
	}

	// 4. Create Schedule
	schedPayload, _ := json.Marshal(model.Schedule{
		Name:        "Nightly",
		Enabled:     true,
		RepoID:      created.ID,
		Hour:        3,
		Minute:      30,
		RequireWifi: true,
		KeepLast:    5,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/schedules", bytes.NewReader(schedPayload))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create schedule, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Update Config
	cfgPayload, _ := json.Marshal(model.Config{
		ExcludeCache:      false,
		PreserveInstaller: true,
		VerifyAfterBatch:  true,
		NotifyOnComplete:  true,
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(cfgPayload))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 put config, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. Verify config persisted
	req = httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var gotCfg model.Config
	_ = json.Unmarshal(rec.Body.Bytes(), &gotCfg)
	if gotCfg.ExcludeCache || !gotCfg.VerifyAfterBatch {
		t.Fatalf("unexpected persisted config: %+v", gotCfg)
	}
}
