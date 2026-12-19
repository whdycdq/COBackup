package restic

import (
	"testing"

	"cobackup/daemon/internal/model"
)

func TestFindBlockedBaseDeletions(t *testing.T) {
	all := []model.SnapshotInfo{
		{ID: "base1111aaaa", ShortID: "base1111", Tags: []string{"cobackup", "pkg:com.tencent.mm"}},
		{ID: "delt2222bbbb", ShortID: "delt2222", Tags: []string{"cobackup", "pkg:com.tencent.mm", "dbdelta:1", "dbbase:base1111aaaa"}},
		{ID: "delt3333cccc", ShortID: "delt3333", Tags: []string{"cobackup", "pkg:com.tencent.mm", "dbdelta:1", "dbbase:base1111aaaa"}},
		{ID: "free4444dddd", ShortID: "free4444", Tags: []string{"cobackup", "pkg:com.tencent.mm"}},
	}

	// 1. Deleting an unreferenced snapshot is allowed.
	if b := findBlockedBaseDeletions(all, []string{"free4444dddd"}); len(b) != 0 {
		t.Fatalf("expected unreferenced snapshot to be allowed, got %v", b)
	}

	// 2. Deleting a delta snapshot is allowed.
	if b := findBlockedBaseDeletions(all, []string{"delt2222bbbb"}); len(b) != 0 {
		t.Fatalf("expected delta snapshot to be allowed, got %v", b)
	}

	// 3. Deleting the base while dependents remain MUST be blocked.
	b := findBlockedBaseDeletions(all, []string{"base1111aaaa"})
	if len(b) != 1 || len(b["base1111"]) != 2 {
		t.Fatalf("expected base1111 blocked by 2 deltas, got %v", b)
	}

	// 4. Deleting base + only 1 delta while 1 delta remains MUST still be blocked.
	b2 := findBlockedBaseDeletions(all, []string{"base1111aaaa", "delt2222bbbb"})
	if len(b2) != 1 || len(b2["base1111"]) != 1 || b2["base1111"][0] != "#delt3333" {
		t.Fatalf("expected base1111 blocked by #delt3333, got %v", b2)
	}

	// 5. Deleting base + ALL its dependents together is allowed!
	if b3 := findBlockedBaseDeletions(all, []string{"base1111aaaa", "delt2222bbbb", "delt3333cccc"}); len(b3) != 0 {
		t.Fatalf("expected deleting base + all dependents to be allowed, got %v", b3)
	}
}
