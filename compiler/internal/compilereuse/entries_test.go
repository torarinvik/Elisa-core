package compilereuse

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// fakeArchive is a Go archive whose __.PKGDEF member carries `buildID` and `exportData`.
func fakeArchive(buildID string, exportData string) []byte {
	member := "go object darwin arm64 go1.27.4\nbuild id \"" + buildID + "\"\n\n\n$$B\n" + exportData + "\n$$\n"
	header := fmt.Sprintf("%-16s%-12s%-6s%-6s%-8s%-10s`\n", exportDataMember, "0", "0", "0", "644", strconv.Itoa(len(member)))
	archive := archiveMagic + header + member
	if len(member)%2 == 1 {
		archive += "\n"
	}
	return []byte(archive + "object code mentioning " + buildID)
}

func TestExportDataHashIgnoresOnlyTheBuildID(t *testing.T) {
	directory := t.TempDir()
	write := func(name string, contents []byte) string {
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, contents, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	original, err := exportDataHash(write("original.a", fakeArchive("first/first", "u-export")))
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, err := exportDataHash(write("rebuilt.a", fakeArchive("other/other", "u-export")))
	if err != nil {
		t.Fatal(err)
	}
	changed, err := exportDataHash(write("changed.a", fakeArchive("first/first", "u-exporT")))
	if err != nil {
		t.Fatal(err)
	}
	if original != rebuilt {
		t.Fatal("a new build ID changed the export-data hash")
	}
	if original == changed {
		t.Fatal("changed export data kept its hash")
	}
	if _, err := exportDataHash(write("not-an-archive.a", []byte("plain text"))); err == nil {
		t.Fatal("a file that is not an archive was hashed")
	}
}

func TestStoredArchiveIsReusedWithTheNewBuildID(t *testing.T) {
	store := entryStore{directory: t.TempDir()}
	if err := store.save("example/lib", "key", "first/first", fakeArchive("first/first", "u-export")); err != nil {
		t.Fatal(err)
	}
	reused, err := store.load("example/lib", "key", "later/later")
	if err != nil {
		t.Fatal(err)
	}
	if want := fakeArchive("later/later", "u-export"); !bytes.Equal(reused, want) {
		t.Fatalf("reused archive\n%q\nwant\n%q", reused, want)
	}
	if _, err := store.load("example/lib", "key", "longer/build/id"); !errors.Is(err, errNoEntry) {
		t.Fatalf("a build ID of another length was patched in: %v", err)
	}
}

func TestDamagedEntryIsRemovedAndNotReused(t *testing.T) {
	store := entryStore{directory: t.TempDir()}
	if err := store.save("example/lib", "key", "first/first", fakeArchive("first/first", "u-export")); err != nil {
		t.Fatal(err)
	}
	archivePath, recordPath := store.entryPaths("example/lib", "key")
	damaged := fakeArchive("first/first", "u-exporT")
	if err := os.WriteFile(archivePath, damaged, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.load("example/lib", "key", "later/later"); !errors.Is(err, errNoEntry) {
		t.Fatalf("a damaged archive was reused: %v", err)
	}
	if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
		t.Fatal("the damaged entry's record was kept")
	}
}

func TestStoreKeepsAFewEntriesPerPackage(t *testing.T) {
	store := entryStore{directory: t.TempDir()}
	for index := 0; index < entriesPerPackage+3; index++ {
		key := fmt.Sprintf("key%d", index)
		if err := store.save("example/lib", key, "first/first", fakeArchive("first/first", key)); err != nil {
			t.Fatal(err)
		}
	}
	records, err := filepath.Glob(filepath.Join(store.packageDirectory("example/lib"), "*.record"))
	if err != nil {
		t.Fatal(err)
	}
	archives, err := filepath.Glob(filepath.Join(store.packageDirectory("example/lib"), "*.archive"))
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != entriesPerPackage || len(archives) != entriesPerPackage {
		t.Fatalf("kept %d records and %d archives, want %d each", len(records), len(archives), entriesPerPackage)
	}
}
