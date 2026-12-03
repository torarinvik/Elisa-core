package compilereuse

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const (
	archiveMagic        = "!<arch>\n"
	archiveHeaderLength = 60
	exportDataMember    = "__.PKGDEF"
)

// exportDataHash hashes what an importer's compile reads from the archive at `path`: its
// __.PKGDEF member, which holds the package's export data, without the line that records the
// archive's build ID.
func exportDataHash(path string) ([sha256.Size]byte, error) {
	member, err := readExportDataMember(path)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	hash := sha256.New()
	header, exportData, found := bytes.Cut(member, []byte("\n$$B\n"))
	if !found {
		return [sha256.Size]byte{}, fmt.Errorf("%s: export data has no $$B marker", path)
	}
	for _, line := range bytes.SplitAfter(header, []byte("\n")) {
		if !bytes.HasPrefix(line, []byte("build id ")) {
			hash.Write(line)
		}
	}
	hash.Write([]byte("\n$$B\n"))
	hash.Write(exportData)
	return [sha256.Size]byte(hash.Sum(nil)), nil
}

// readExportDataMember returns the first member of the archive at `path`, which the compiler
// always writes as __.PKGDEF.
func readExportDataMember(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 1<<16)
	magic := make([]byte, len(archiveMagic))
	if _, err := io.ReadFull(reader, magic); err != nil || string(magic) != archiveMagic {
		return nil, fmt.Errorf("%s: not a Go archive", path)
	}
	header := make([]byte, archiveHeaderLength)
	if _, err := io.ReadFull(reader, header); err != nil {
		return nil, fmt.Errorf("%s: truncated archive header: %w", path, err)
	}
	if name := strings.TrimSpace(string(header[:16])); name != exportDataMember {
		return nil, fmt.Errorf("%s: first archive member is %q, not %s", path, name, exportDataMember)
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(header[48:58])), 10, 64)
	if err != nil || size < 0 {
		return nil, fmt.Errorf("%s: bad export data size", path)
	}
	member := make([]byte, size)
	if _, err := io.ReadFull(reader, member); err != nil {
		return nil, fmt.Errorf("%s: truncated export data: %w", path, err)
	}
	return member, nil
}
