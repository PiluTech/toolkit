//go:build !windows

package lixeiras

import (
	"io/fs"
	"syscall"
)

func sysDevice(fi fs.FileInfo) (uint64, bool) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), true //nolint:unconvert // o tipo varia por SO (int32 no macOS)
	}
	return 0, false
}

func sysReparse(fs.FileInfo) bool { return false }
