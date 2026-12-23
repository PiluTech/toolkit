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

// sysOwner devolve o dono (uid) de uma entrada.
func sysOwner(fi fs.FileInfo) (int, bool) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), true
	}
	return 0, false
}

// systemSID: fora do Windows não há SID.
func systemSID() string { return "" }
