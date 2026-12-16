package store

import (
	"path/filepath"
	"testing"
	"time"

	"cobackup/daemon/internal/model"
)

func TestStoreReposAndSchedules(t *testing.T) {
	tmp := t.TempDir()
	st, err := New(filepath.Join(tmp, "data"), filepath.Join(tmp, "creds"))
	if err != nil {
		t.Fatalf("New store: %v", err)
	}

	tok, err := st.EnsureToken()
	if err != nil || len(tok) != 64 {
		t.Fatalf("EnsureToken: tok=%q err=%v", tok, err)
	}

	repo := model.Repo{
		ID:        NewID("repo"),
		Name:      "Home LAN",
		Type:      model.RepoTypeREST,
		ServerURL: "http://192.168.123.161:8001",
		Subpath:   "cobackup",
		Username:  "restic",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := st.UpsertRepo(repo, &model.RepoSecrets{
		RestPassword: "rest_secret",
		RepoPassword: "repo_password",
	}); err != nil {
		t.Fatalf("UpsertRepo: %v", err)
	}

	gotRepo, err := st.GetRepo(repo.ID)
	if err != nil {
		t.Fatalf("GetRepo: %v", err)
	}
	if !gotRepo.HasSecret || gotRepo.Name != "Home LAN" {
		t.Fatalf("unexpected repo: %+v", gotRepo)
	}

	sec, err := st.GetRepoSecrets(repo.ID)
	if err != nil || sec.RepoPassword != "repo_password" || sec.RestPassword != "rest_secret" {
		t.Fatalf("unexpected secrets: %+v err=%v", sec, err)
	}

	sc := model.Schedule{
		ID:          NewID("sch"),
		Name:        "Nightly",
		Enabled:     true,
		RepoID:      repo.ID,
		Hour:        3,
		Minute:      30,
		Scope:       "all_user",
		RequireWifi: true,
		KeepLast:    5,
	}
	if err := st.UpsertSchedule(sc); err != nil {
		t.Fatalf("UpsertSchedule: %v", err)
	}
	list, err := st.ListSchedules()
	if err != nil || len(list) != 1 || list[0].Name != "Nightly" {
		t.Fatalf("ListSchedules: %+v err=%v", list, err)
	}
}
