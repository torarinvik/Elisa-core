//go:build cgo && linux

package backend

import (
	"syscall"
)

func llvmFileCTime(s *syscall.Stat_t) (int64, int64) { return s.Ctim.Sec, s.Ctim.Nsec }
