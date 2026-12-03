package compilereuse

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// toolIdentities finds what identifies the compiler and this command in the reuse key.
type toolIdentities struct {
	// cacheDirectory remembers each identity under its executable's file status, so that an
	// executable is examined again only when that status changes.
	cacheDirectory string
	// ownIdentity is the digest of this command's executable; rebuilding it with other
	// contents starts a fresh key space.
	ownIdentity string
}

func newToolIdentities(cacheDirectory string) (toolIdentities, error) {
	executable, err := os.Executable()
	if err != nil {
		return toolIdentities{}, err
	}
	identities := toolIdentities{cacheDirectory: cacheDirectory}
	// The Go command refreshes the modification time of an up-to-date executable it is asked to
	// build, so the executable is identified by its contents rather than its status.
	identities.ownIdentity, err = identities.remembered("executables", executable, contentDigest)
	return identities, err
}

func contentDigest(path string) (string, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(contents)
	return hex.EncodeToString(digest[:]), nil
}

// remembered returns `identify(path)`, read from the cache while the file's status is the
// status recorded with it.
func (identities toolIdentities) remembered(kind string, path string, identify func(string) (string, error)) (string, error) {
	status, err := fileStatusLine(path)
	if err != nil {
		return "", err
	}
	statusDigest := sha256.Sum256([]byte(status))
	recordPath := filepath.Join(identities.cacheDirectory, kind, hex.EncodeToString(statusDigest[:16]))
	if record, err := os.ReadFile(recordPath); err == nil {
		recordedStatus, identity, found := strings.Cut(string(record), "\n")
		if found && recordedStatus == status && identity != "" {
			return identity, nil
		}
	}
	identity, err := identify(path)
	if err != nil {
		return "", err
	}
	if err := writeFileAtomically(recordPath, []byte(status+"\n"+identity)); err != nil {
		return "", err
	}
	return identity, nil
}

// fileStatusLine names a file's size, modification time and inode: a file replaced or
// rewritten in place gets a different line.
func fileStatusLine(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s size %d modified %d inode %d", path, info.Size(), info.ModTime().UnixNano(), inodeOf(info)), nil
}

// compilerIdentity is the compiler's `-V=full` output, which Go's own cache keys also use.
func (identities toolIdentities) compilerIdentity(compilerPath string) (string, error) {
	return identities.remembered("compilers", compilerPath, compilerVersion)
}

func compilerVersion(compilerPath string) (string, error) {
	var output bytes.Buffer
	command := exec.Command(compilerPath, "-V=full")
	command.Stdout = &output
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("%s -V=full: %w", compilerPath, err)
	}
	identity := strings.TrimSpace(output.String())
	if identity == "" || strings.Contains(identity, "\n") {
		return "", fmt.Errorf("%s -V=full printed %q", compilerPath, identity)
	}
	return identity, nil
}
