package dbdelta

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultPageSize  = 4096
	MinDBSizeBytes   = 32 * 1024 * 1024 // 32 MiB
	MaxDeltaRatio    = 0.35             // roll fresh base if >35% of pages changed
	MaxDeltasPerBase = 8                // roll fresh base after 8 deltas so old bases can expire

	indexMagic = "COIDX001"
	deltaMagic = "CODLT001"
	hashBytes  = 16 // 128-bit SHA-256 prefix per 4 KiB page (ARMv8 SHA2 hardware accelerated)
)

// IndexHeader describes a locally cached 4 KiB page-hash index for a base DB snapshot.
type IndexHeader struct {
	PageSize       uint32
	FileSize       int64
	DeltasCount    uint32
	BaseSnapshotID string
	NumPages       uint64
}

// DeltaResult summarizes a computed 4 KiB differential page delta.
type DeltaResult struct {
	BaseSnapshotID string
	PageSize       int
	FinalSize      int64
	FinalSHA256    string
	ChangedPages   uint64
	TotalPages     uint64
	DeltaBytes     int64
	NeedNewBase    bool
	Reason         string
}

// IsLargeSQLiteCandidate returns true if path is a regular large SQLite database file (>= minSize).
func IsLargeSQLiteCandidate(path string, info os.FileInfo, minSize int64) bool {
	if info == nil || !info.Mode().IsRegular() {
		return false
	}
	if minSize <= 0 {
		minSize = MinDBSizeBytes
	}
	if info.Size() < minSize {
		return false
	}
	lower := strings.ToLower(filepath.Base(path))
	return strings.HasSuffix(lower, ".db") ||
		strings.HasSuffix(lower, ".sqlite") ||
		strings.HasSuffix(lower, ".sqlite3")
}

// IndexKey hashes a relative path into a safe filename stem.
func IndexKey(relPath string) string {
	sum := sha256.Sum256([]byte(filepath.ToSlash(relPath)))
	return hex.EncodeToString(sum[:12])
}

// ReadIndexHeader reads only the header of a .pidx file without loading the hash array.
func ReadIndexHeader(idxPath string) (IndexHeader, error) {
	f, err := os.Open(idxPath)
	if err != nil {
		return IndexHeader{}, err
	}
	defer f.Close()
	hdr, _, err := readIndexHeaderFrom(f)
	return hdr, err
}

func readIndexHeaderFrom(r io.Reader) (IndexHeader, int64, error) {
	var magic [8]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return IndexHeader{}, 0, err
	}
	if string(magic[:]) != indexMagic {
		return IndexHeader{}, 0, fmt.Errorf("invalid index magic: %q", string(magic[:]))
	}
	var hdr IndexHeader
	var fileSizeU uint64
	var snapLen uint16
	if err := binary.Read(r, binary.LittleEndian, &hdr.PageSize); err != nil {
		return IndexHeader{}, 0, err
	}
	if err := binary.Read(r, binary.LittleEndian, &fileSizeU); err != nil {
		return IndexHeader{}, 0, err
	}
	hdr.FileSize = int64(fileSizeU)
	if err := binary.Read(r, binary.LittleEndian, &hdr.DeltasCount); err != nil {
		return IndexHeader{}, 0, err
	}
	if err := binary.Read(r, binary.LittleEndian, &snapLen); err != nil {
		return IndexHeader{}, 0, err
	}
	snapBuf := make([]byte, snapLen)
	if _, err := io.ReadFull(r, snapBuf); err != nil {
		return IndexHeader{}, 0, err
	}
	hdr.BaseSnapshotID = string(snapBuf)
	if err := binary.Read(r, binary.LittleEndian, &hdr.NumPages); err != nil {
		return IndexHeader{}, 0, err
	}
	headerBytes := int64(8 + 4 + 8 + 4 + 2 + int(snapLen) + 8)
	return hdr, headerBytes, nil
}

// BuildIndex streams dbPath in pageSize chunks and writes a compact 16-byte/page SHA-256 index
// atomically to idxPath.
func BuildIndex(dbPath, baseSnapID, idxPath string, pageSize int) (IndexHeader, error) {
	if pageSize <= 0 {
		pageSize = DefaultPageSize
	}
	f, err := os.Open(dbPath)
	if err != nil {
		return IndexHeader{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return IndexHeader{}, err
	}
	fileSize := st.Size()
	numPages := uint64((fileSize + int64(pageSize) - 1) / int64(pageSize))

	if err := os.MkdirAll(filepath.Dir(idxPath), 0o700); err != nil {
		return IndexHeader{}, err
	}
	tmpPath := idxPath + ".tmp"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return IndexHeader{}, err
	}
	bw := bufio.NewWriterSize(out, 256*1024)

	snapBytes := []byte(baseSnapID)
	if len(snapBytes) > 65535 {
		out.Close()
		_ = os.Remove(tmpPath)
		return IndexHeader{}, fmt.Errorf("baseSnapID too long")
	}
	if _, err := bw.WriteString(indexMagic); err != nil {
		out.Close()
		_ = os.Remove(tmpPath)
		return IndexHeader{}, err
	}
	_ = binary.Write(bw, binary.LittleEndian, uint32(pageSize))
	_ = binary.Write(bw, binary.LittleEndian, uint64(fileSize))
	_ = binary.Write(bw, binary.LittleEndian, uint32(0)) // DeltasCount = 0
	_ = binary.Write(bw, binary.LittleEndian, uint16(len(snapBytes)))
	_, _ = bw.Write(snapBytes)
	_ = binary.Write(bw, binary.LittleEndian, numPages)

	buf := make([]byte, pageSize)
	var pagesWritten uint64
	for {
		n, rerr := io.ReadFull(f, buf)
		if n > 0 {
			sum := sha256.Sum256(buf[:n])
			if _, werr := bw.Write(sum[:hashBytes]); werr != nil {
				out.Close()
				_ = os.Remove(tmpPath)
				return IndexHeader{}, werr
			}
			pagesWritten++
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			out.Close()
			_ = os.Remove(tmpPath)
			return IndexHeader{}, rerr
		}
	}
	if pagesWritten != numPages {
		// File size changed mid-read; update count? Safer to fail so caller falls back cleanly.
		out.Close()
		_ = os.Remove(tmpPath)
		return IndexHeader{}, fmt.Errorf("file size changed during index build (%d vs %d pages)", pagesWritten, numPages)
	}
	if err := bw.Flush(); err != nil {
		out.Close()
		_ = os.Remove(tmpPath)
		return IndexHeader{}, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return IndexHeader{}, err
	}
	if err := os.Rename(tmpPath, idxPath); err != nil {
		_ = os.Remove(tmpPath)
		return IndexHeader{}, err
	}
	return IndexHeader{
		PageSize:       uint32(pageSize),
		FileSize:       fileSize,
		DeltasCount:    0,
		BaseSnapshotID: baseSnapID,
		NumPages:       numPages,
	}, nil
}

// IncrementIndexDeltaCount updates the DeltasCount field in-place inside a .pidx file.
func IncrementIndexDeltaCount(idxPath string) error {
	f, err := os.OpenFile(idxPath, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr, _, err := readIndexHeaderFrom(f)
	if err != nil {
		return err
	}
	// Offset of DeltasCount: 8 (magic) + 4 (pageSize) + 8 (fileSize) = 20
	if _, err := f.Seek(20, io.SeekStart); err != nil {
		return err
	}
	return binary.Write(f, binary.LittleEndian, hdr.DeltasCount+1)
}

// BuildDelta compares dbPath page-by-page against the base index at idxPath and writes only changed
// 4 KiB pages into deltaPath. If too many pages changed (> maxRatio) or DeltasCount >= maxDeltas,
// returns DeltaResult{NeedNewBase: true} and removes any partial delta file.
func BuildDelta(dbPath, idxPath, deltaPath string, maxRatio float64, maxDeltas uint32) (DeltaResult, error) {
	if maxRatio <= 0 {
		maxRatio = MaxDeltaRatio
	}
	if maxDeltas == 0 {
		maxDeltas = MaxDeltasPerBase
	}
	idxFile, err := os.Open(idxPath)
	if err != nil {
		return DeltaResult{NeedNewBase: true, Reason: "no base index"}, nil
	}
	defer idxFile.Close()
	idxReader := bufio.NewReaderSize(idxFile, 256*1024)
	hdr, _, err := readIndexHeaderFrom(idxReader)
	if err != nil || hdr.PageSize == 0 || hdr.BaseSnapshotID == "" {
		return DeltaResult{NeedNewBase: true, Reason: "corrupt base index"}, nil
	}
	if hdr.DeltasCount >= maxDeltas {
		return DeltaResult{NeedNewBase: true, Reason: fmt.Sprintf("reached %d deltas on base", hdr.DeltasCount)}, nil
	}

	dbFile, err := os.Open(dbPath)
	if err != nil {
		return DeltaResult{}, err
	}
	defer dbFile.Close()
	st, err := dbFile.Stat()
	if err != nil {
		return DeltaResult{}, err
	}
	finalSize := st.Size()
	pageSize := int(hdr.PageSize)
	totalPages := uint64((finalSize + int64(pageSize) - 1) / int64(pageSize))
	maxChanged := uint64(float64(totalPages) * maxRatio)
	if maxChanged < 64 {
		maxChanged = 64
	}

	if err := os.MkdirAll(filepath.Dir(deltaPath), 0o700); err != nil {
		return DeltaResult{}, err
	}
	tmpPath := deltaPath + ".tmp"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return DeltaResult{}, err
	}
	cleanupTmp := func() {
		out.Close()
		_ = os.Remove(tmpPath)
	}

	// Reserve 60-byte fixed header (written at end once FinalSHA256 & ChangedCount are known):
	// 8 (magic) + 4 (pageSize) + 8 (finalSize) + 32 (sha256) + 8 (changedCount) = 60 bytes
	var placeholder [60]byte
	if _, err := out.Write(placeholder[:]); err != nil {
		cleanupTmp()
		return DeltaResult{}, err
	}
	bw := bufio.NewWriterSize(out, 256*1024)

	fullHasher := sha256.New()
	pageBuf := make([]byte, pageSize)
	var baseHash [hashBytes]byte
	var pageIdx uint64
	var changedCount uint64
	var actualReadSize int64

	for {
		n, rerr := io.ReadFull(dbFile, pageBuf)
		if n > 0 {
			actualReadSize += int64(n)
			_, _ = fullHasher.Write(pageBuf[:n])
			curHash := sha256.Sum256(pageBuf[:n])

			changed := true
			if pageIdx < hdr.NumPages {
				if _, herr := io.ReadFull(idxReader, baseHash[:]); herr == nil {
					if string(curHash[:hashBytes]) == string(baseHash[:]) {
						changed = false
					}
				}
			}
			if changed {
				changedCount++
				if changedCount > maxChanged {
					cleanupTmp()
					return DeltaResult{
						BaseSnapshotID: hdr.BaseSnapshotID,
						PageSize:       pageSize,
						FinalSize:      actualReadSize,
						ChangedPages:   changedCount,
						TotalPages:     totalPages,
						NeedNewBase:    true,
						Reason:         fmt.Sprintf("changed pages > %.0f%%", maxRatio*100),
					}, nil
				}
				if pageIdx > 0xFFFFFFFF {
					cleanupTmp()
					return DeltaResult{}, errors.New("database exceeds 16 TiB page index limit")
				}
				_ = binary.Write(bw, binary.LittleEndian, uint32(pageIdx))
				_ = binary.Write(bw, binary.LittleEndian, uint16(n))
				if _, werr := bw.Write(pageBuf[:n]); werr != nil {
					cleanupTmp()
					return DeltaResult{}, werr
				}
			}
			pageIdx++
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			cleanupTmp()
			return DeltaResult{}, rerr
		}
	}

	if err := bw.Flush(); err != nil {
		cleanupTmp()
		return DeltaResult{}, err
	}
	var finalSHA [32]byte
	copy(finalSHA[:], fullHasher.Sum(nil))

	// Rewrite fixed 60-byte header at offset 0
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		cleanupTmp()
		return DeltaResult{}, err
	}
	if _, err := out.Write([]byte(deltaMagic)); err != nil {
		cleanupTmp()
		return DeltaResult{}, err
	}
	_ = binary.Write(out, binary.LittleEndian, uint32(pageSize))
	_ = binary.Write(out, binary.LittleEndian, uint64(actualReadSize))
	if _, err := out.Write(finalSHA[:]); err != nil {
		cleanupTmp()
		return DeltaResult{}, err
	}
	_ = binary.Write(out, binary.LittleEndian, changedCount)

	deltaStat, err := out.Stat()
	if err != nil {
		cleanupTmp()
		return DeltaResult{}, err
	}
	deltaBytes := deltaStat.Size()
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return DeltaResult{}, err
	}
	if err := os.Rename(tmpPath, deltaPath); err != nil {
		_ = os.Remove(tmpPath)
		return DeltaResult{}, err
	}

	return DeltaResult{
		BaseSnapshotID: hdr.BaseSnapshotID,
		PageSize:       pageSize,
		FinalSize:      actualReadSize,
		FinalSHA256:    hex.EncodeToString(finalSHA[:]),
		ChangedPages:   changedCount,
		TotalPages:     pageIdx,
		DeltaBytes:     deltaBytes,
		NeedNewBase:    false,
	}, nil
}

// ApplyDelta patches basePath in-place with all changed pages from deltaPath, truncates to FinalSize,
// and strictly verifies the resulting file's full SHA-256 against the delta header and expectedSHA256.
func ApplyDelta(basePath, deltaPath string, expectedSize int64, expectedSHA256 string) error {
	df, err := os.Open(deltaPath)
	if err != nil {
		return fmt.Errorf("open delta %s: %w", deltaPath, err)
	}
	defer df.Close()
	dr := bufio.NewReaderSize(df, 256*1024)

	var magic [8]byte
	if _, err := io.ReadFull(dr, magic[:]); err != nil {
		return fmt.Errorf("read delta magic: %w", err)
	}
	if string(magic[:]) != deltaMagic {
		return fmt.Errorf("invalid delta magic: %q", string(magic[:]))
	}
	var pageSizeU uint32
	var finalSizeU uint64
	var headerSHA [32]byte
	var changedCount uint64
	if err := binary.Read(dr, binary.LittleEndian, &pageSizeU); err != nil {
		return err
	}
	if err := binary.Read(dr, binary.LittleEndian, &finalSizeU); err != nil {
		return err
	}
	if _, err := io.ReadFull(dr, headerSHA[:]); err != nil {
		return err
	}
	if err := binary.Read(dr, binary.LittleEndian, &changedCount); err != nil {
		return err
	}
	pageSize := int(pageSizeU)
	finalSize := int64(finalSizeU)
	headerSHAHex := hex.EncodeToString(headerSHA[:])

	if pageSize <= 0 || pageSize > 65536 {
		return fmt.Errorf("invalid page size %d", pageSize)
	}
	if expectedSize > 0 && finalSize != expectedSize {
		return fmt.Errorf("delta final size mismatch: header=%d expected=%d", finalSize, expectedSize)
	}
	if expectedSHA256 != "" && !strings.EqualFold(headerSHAHex, expectedSHA256) {
		return fmt.Errorf("delta sha256 header mismatch: header=%s expected=%s", headerSHAHex, expectedSHA256)
	}

	bf, err := os.OpenFile(basePath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open base db %s: %w", basePath, err)
	}
	defer bf.Close()

	buf := make([]byte, pageSize)
	for i := uint64(0); i < changedCount; i++ {
		var pIdx uint32
		var dLen uint16
		if err := binary.Read(dr, binary.LittleEndian, &pIdx); err != nil {
			return fmt.Errorf("read patch entry %d index: %w", i, err)
		}
		if err := binary.Read(dr, binary.LittleEndian, &dLen); err != nil {
			return fmt.Errorf("read patch entry %d len: %w", i, err)
		}
		if int(dLen) > pageSize {
			return fmt.Errorf("patch entry %d len %d > pageSize %d", i, dLen, pageSize)
		}
		if _, err := io.ReadFull(dr, buf[:dLen]); err != nil {
			return fmt.Errorf("read patch entry %d payload: %w", i, err)
		}
		offset := int64(pIdx) * int64(pageSize)
		if _, err := bf.WriteAt(buf[:dLen], offset); err != nil {
			return fmt.Errorf("write page %d at offset %d: %w", pIdx, offset, err)
		}
	}

	if err := bf.Truncate(finalSize); err != nil {
		return fmt.Errorf("truncate to %d: %w", finalSize, err)
	}
	if err := bf.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", basePath, err)
	}

	// Strictly verify full reconstructed file SHA-256
	if _, err := bf.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.CopyBuffer(h, bf, make([]byte, 128*1024)); err != nil {
		return fmt.Errorf("hash reconstructed db: %w", err)
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if gotSHA != headerSHAHex {
		return fmt.Errorf("SHA-256 校验失败（预期 %s，实际 %s）", headerSHAHex[:12], gotSHA[:12])
	}
	return nil
}
