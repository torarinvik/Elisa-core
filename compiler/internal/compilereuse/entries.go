package compilereuse

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// entriesPerPackage bounds the cache: each package keeps its most recently used archives.
const entriesPerPackage = 4

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// entryRecord describes a stored archive, so that a damaged or foreign file is never reused.
type entryRecord struct {
	Size           int64   `json:"size"`
	Checksum       uint32  `json:"crc32c"`
	BuildID        string  `json:"build_id"`
	BuildIDOffsets []int64 `json:"build_id_offsets"`
}

// entryStore keeps compiled archives by package and reuse key.
type entryStore struct {
	directory string
}

func (store entryStore) packageDirectory(packagePath string) string {
	return filepath.Join(store.directory, "packages", url.PathEscape(packagePath))
}

func (store entryStore) entryPaths(packagePath string, key string) (archivePath string, recordPath string) {
	directory := store.packageDirectory(packagePath)
	return filepath.Join(directory, key+".archive"), filepath.Join(directory, key+".record")
}

var errNoEntry = errors.New("no usable cache entry")

// load returns the archive stored under `key` with its build ID replaced by `buildID`. A
// missing, damaged or mismatched entry is an errNoEntry, and a damaged one is removed.
func (store entryStore) load(packagePath string, key string, buildID string) ([]byte, error) {
	archivePath, recordPath := store.entryPaths(packagePath, key)
	recordContents, err := os.ReadFile(recordPath)
	if err != nil {
		return nil, errNoEntry
	}
	archive, err := os.ReadFile(archivePath)
	if err != nil {
		return nil, errNoEntry
	}
	var record entryRecord
	if err := json.Unmarshal(recordContents, &record); err != nil || !record.matches(archive, buildID) {
		os.Remove(recordPath)
		os.Remove(archivePath)
		return nil, fmt.Errorf("%w: damaged entry %s", errNoEntry, key)
	}
	for _, offset := range record.BuildIDOffsets {
		copy(archive[offset:], buildID)
	}
	now := time.Now()
	os.Chtimes(recordPath, now, now)
	return archive, nil
}

// matches reports whether `archive` is the stored archive the record describes and can take
// `buildID` in place of the recorded one.
func (record entryRecord) matches(archive []byte, buildID string) bool {
	if record.Size != int64(len(archive)) || crc32.Checksum(archive, castagnoli) != record.Checksum {
		return false
	}
	if len(record.BuildID) != len(buildID) || len(record.BuildIDOffsets) == 0 {
		return false
	}
	for _, offset := range record.BuildIDOffsets {
		end := offset + int64(len(record.BuildID))
		if offset < 0 || end > int64(len(archive)) || string(archive[offset:end]) != record.BuildID {
			return false
		}
	}
	return true
}

// save stores the archive the compiler just wrote for `key`, then trims the package's older
// entries. An archive that does not carry its build ID is not stored.
func (store entryStore) save(packagePath string, key string, buildID string, archive []byte) error {
	offsets := []int64{}
	for start := 0; ; {
		index := bytes.Index(archive[start:], []byte(buildID))
		if index < 0 {
			break
		}
		offsets = append(offsets, int64(start+index))
		start += index + len(buildID)
	}
	if len(offsets) == 0 {
		return fmt.Errorf("archive of %s does not contain its build ID", packagePath)
	}
	record := entryRecord{
		Size: int64(len(archive)), Checksum: crc32.Checksum(archive, castagnoli),
		BuildID: buildID, BuildIDOffsets: offsets,
	}
	recordContents, err := json.Marshal(record)
	if err != nil {
		return err
	}
	archivePath, recordPath := store.entryPaths(packagePath, key)
	if err := writeFileAtomically(archivePath, archive); err != nil {
		return err
	}
	if err := writeFileAtomically(recordPath, recordContents); err != nil {
		return err
	}
	return store.trim(packagePath)
}

// trim keeps the package's most recently used entries and removes the rest.
func (store entryStore) trim(packagePath string) error {
	directory := store.packageDirectory(packagePath)
	records, err := filepath.Glob(filepath.Join(directory, "*.record"))
	if err != nil || len(records) <= entriesPerPackage {
		return err
	}
	modified := map[string]time.Time{}
	for _, record := range records {
		if info, err := os.Stat(record); err == nil {
			modified[record] = info.ModTime()
		}
	}
	sort.Slice(records, func(left, right int) bool { return modified[records[left]].After(modified[records[right]]) })
	for _, record := range records[entriesPerPackage:] {
		os.Remove(record)
		os.Remove(strings.TrimSuffix(record, ".record") + ".archive")
	}
	return nil
}

// writeFileAtomically writes `contents` to a temporary file beside `path` and renames it into
// place, so that a reader sees the old file, no file, or the whole new file.
func writeFileAtomically(path string, contents []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, writeErr := temporary.Write(contents)
	closeErr := temporary.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		os.Remove(temporary.Name())
		return err
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		os.Remove(temporary.Name())
		return err
	}
	return nil
}
