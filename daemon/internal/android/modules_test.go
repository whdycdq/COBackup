package android

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestNormalizeAdbCompanionPath(t *testing.T) {
	cases := map[string]string{
		"/data/adb/agh":                               "/data/adb/agh",
		"/data/adb/agh/scripts/":                      "/data/adb/agh",
		"/data/adb/box/bin/mihomo":                    "/data/adb/box",
		"/data/adb/service.d/box_service.sh":          "/data/adb/service.d/box_service.sh",
		"/data/adb/ksu/service.d/box_service.sh":      "/data/adb/ksu/service.d/box_service.sh",
		"/data/adb/post-fs-data.d/my.sh":              "/data/adb/post-fs-data.d/my.sh",
		"/data/adb/service.d":                         "",
		"/data/adb/service.d/":                        "",
		"/data/adb/service.d/.zn_cleanup.sh":          "",
		"/data/adb/ksu/bin/busybox":                   "",
		"/data/adb/ap/bin/busybox":                    "",
		"/data/adb/magisk/busybox":                    "",
		"/data/adb/modules/AdGuardHome":               "",
		"/data/adb/modules_update/foo":                "",
		"/data/adb/cobackup/run/token":                "",
		"/data/adb/metamodule":                        "",
		"/data/adb/pif.json":                          "/data/adb/pif.json",
		"/data/adb/lspd/config/modules_config.db":     "/data/adb/lspd",
		"/system/bin/sh":                              "",
		"/data/adb/":                                  "",
	}
	for in, want := range cases {
		if got := NormalizeAdbCompanionPath(in); got != want {
			t.Errorf("NormalizeAdbCompanionPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindScriptReferencedModuleCompanionPaths(t *testing.T) {
	dir := t.TempDir()
	script := `#!/system/bin/sh
SCRIPT_DIR="/data/adb/agh/scripts"
BUSYBOX="/data/adb/ksu/bin/busybox"
HOOK="/data/adb/service.d/box_service.sh"
MOD="/data/adb/modules/AdGuardHome/module.prop"
`
	if err := os.WriteFile(filepath.Join(dir, "service.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	got := FindScriptReferencedModuleCompanionPaths(dir)
	want := []string{"/data/adb/agh", "/data/adb/service.d/box_service.sh"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
