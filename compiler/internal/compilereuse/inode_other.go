//go:build !unix

package compilereuse

import "os"

// inodeOf has no inode to report off Unix; size and modification time still identify a file.
func inodeOf(os.FileInfo) uint64 {
	return 0
}
