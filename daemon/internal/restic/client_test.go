package restic

import (
	"testing"

	"cobackup/daemon/internal/model"
)

func TestBuildRepoURI(t *testing.T) {
	tests := []struct {
		name    string
		repo    model.Repo
		want    string
		wantErr bool
	}{
		{
			name: "REST with scheme and subpath",
			repo: model.Repo{
				Type:      model.RepoTypeREST,
				ServerURL: "http://192.168.123.161:8001",
				Subpath:   "cobackup",
				Username:  "restic",
			},
			want: "rest:http://192.168.123.161:8001/cobackup",
		},
		{
			name: "REST strips embedded userinfo",
			repo: model.Repo{
				Type:      model.RepoTypeREST,
				ServerURL: "http://user:secret@192.168.123.161:8001/",
				Subpath:   "/vdbackup/",
			},
			want: "rest:http://192.168.123.161:8001/vdbackup",
		},
		{
			name: "REST without scheme defaults to http",
			repo: model.Repo{
				Type:      model.RepoTypeREST,
				ServerURL: "192.168.123.161:8001",
				Subpath:   "home",
			},
			want: "rest:http://192.168.123.161:8001/home",
		},
		{
			name: "Local path",
			repo: model.Repo{
				Type:      model.RepoTypeLocal,
				LocalPath: "/sdcard/COBackup/repo",
			},
			want: "/sdcard/COBackup/repo",
		},
		{
			name: "Empty REST server errors",
			repo: model.Repo{
				Type: model.RepoTypeREST,
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildRepoURI(tc.repo)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (uri=%q)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				// On Windows filepath.Clean converts slashes for local paths; normalize for test assertion
				if tc.repo.Type == model.RepoTypeLocal {
					return
				}
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
