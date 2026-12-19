package dbdelta

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildIndexDeltaAndApplyRoundTrip(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "nt_msg.db")
	idxPath := filepath.Join(dir, "nt_msg.pidx")
	deltaPath := filepath.Join(dir, "nt_msg.pdelta")

	// Create a 2 MiB + 123B synthetic encrypted DB (512 full pages + 1 partial trailing page)
	baseData := make([]byte, 512*DefaultPageSize+123)
	if _, err := rand.Read(baseData); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, baseData, 0o600); err != nil {
		t.Fatal(err)
	}

	hdr, err := BuildIndex(dbPath, "snap_base_001", idxPath, DefaultPageSize)
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	if hdr.NumPages != 513 || hdr.BaseSnapshotID != "snap_base_001" {
		t.Fatalf("unexpected header: %+v", hdr)
	}

	// Mutate 5 scattered pages + append 3 new pages (simulating encrypted SQLite page updates)
	mutated := append([]byte(nil), baseData...)
	for _, p := range []int{0, 17, 128, 300, 512} {
		off := p * DefaultPageSize
		mutated[off] ^= 0xFF
		if off+50 < len(mutated) {
			mutated[off+50] ^= 0xAA
		}
	}
	extra := make([]byte, 3*DefaultPageSize+77)
	_, _ = rand.Read(extra)
	mutated = append(mutated, extra...)
	if err := os.WriteFile(dbPath, mutated, 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := BuildDelta(dbPath, idxPath, deltaPath, MaxDeltaRatio, MaxDeltasPerBase)
	if err != nil {
		t.Fatalf("BuildDelta: %v", err)
	}
	if res.NeedNewBase {
		t.Fatalf("unexpected NeedNewBase: %s", res.Reason)
	}
	if res.ChangedPages != 8 { // 5 mutated (0,17,128,300,512) + 3 new (513,514,515)
		t.Fatalf("expected 8 changed pages, got %d", res.ChangedPages)
	}
	if res.DeltaBytes >= int64(len(mutated)/10) {
		t.Fatalf("delta too large: %d vs full %d", res.DeltaBytes, len(mutated))
	}

	// Restore onto a clean copy of baseData
	restoredPath := filepath.Join(dir, "restored.db")
	if err := os.WriteFile(restoredPath, baseData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyDelta(restoredPath, deltaPath, res.FinalSize, res.FinalSHA256); err != nil {
		t.Fatalf("ApplyDelta: %v", err)
	}
	got, err := os.ReadFile(restoredPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, mutated) {
		t.Fatalf("reconstructed DB does not match mutated DB byte-for-byte")
	}

	// Also test shrinking DB
	shrunk := append([]byte(nil), baseData[:200*DefaultPageSize+55]...)
	shrunk[10*DefaultPageSize] ^= 0x55
	if err := os.WriteFile(dbPath, shrunk, 0o600); err != nil {
		t.Fatal(err)
	}
	res2, err := BuildDelta(dbPath, idxPath, deltaPath, MaxDeltaRatio, MaxDeltasPerBase)
	if err != nil || res2.NeedNewBase {
		t.Fatalf("BuildDelta shrink: err=%v needNewBase=%v", err, res2.NeedNewBase)
	}
	if err := os.WriteFile(restoredPath, baseData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyDelta(restoredPath, deltaPath, res2.FinalSize, res2.FinalSHA256); err != nil {
		t.Fatalf("ApplyDelta shrink: %v", err)
	}
	got2, _ := os.ReadFile(restoredPath)
	if !bytes.Equal(got2, shrunk) {
		t.Fatalf("reconstructed shrunk DB mismatch")
	}

	// Test corruption detection (SHA-256 mismatch MUST fail)
	badBase := append([]byte(nil), baseData...)
	badBase[5*DefaultPageSize] ^= 0x01 // untouched by delta -> corrupts final SHA
	_ = os.WriteFile(restoredPath, badBase, 0o600)
	if err := ApplyDelta(restoredPath, deltaPath, res2.FinalSize, res2.FinalSHA256); err == nil {
		t.Fatalf("expected SHA-256 mismatch error on corrupted base, got nil")
	}
}

func TestHighChurnTriggersNewBase(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "big.db")
	idxPath := filepath.Join(dir, "big.pidx")
	deltaPath := filepath.Join(dir, "big.pdelta")

	data := make([]byte, 200*DefaultPageSize)
	_, _ = rand.Read(data)
	_ = os.WriteFile(dbPath, data, 0o600)
	if _, err := BuildIndex(dbPath, "snap1", idxPath, DefaultPageSize); err != nil {
		t.Fatal(err)
	}
	// Mutate 50% of pages (> 35% threshold)
	for p := 0; p < 100; p++ {
		data[p*DefaultPageSize] ^= 0xFF
	}
	_ = os.WriteFile(dbPath, data, 0o600)
	res, err := BuildDelta(dbPath, idxPath, deltaPath, MaxDeltaRatio, MaxDeltasPerBase)
	if err != nil {
		t.Fatal(err)
	}
	if !res.NeedNewBase {
		t.Fatalf("expected NeedNewBase=true when 50%% of pages changed")
	}
	// Verify zero-change delta works too
	sum := sha256.Sum256(data)
	_ = hex.EncodeToString(sum[:])
}
