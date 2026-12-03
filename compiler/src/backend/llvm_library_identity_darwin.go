//go:build cgo && darwin

package backend

import (
	"syscall"
)

func llvmFileCTime(s *syscall.Stat_t) (int64, int64) { return s.Ctimespec.Sec, s.Ctimespec.Nsec }
