//go:build windows

package lixeiras

import (
	"io/fs"
	"syscall"
)

// No Windows o dispositivo vem do número de série do volume (conferido no handle, ver open_windows.go); dentro de uma
// pasta, tudo que atravessa volume é ponto de reanálise (ponto de montagem/junção) e é pulado por isReparse.
func sysDevice(fs.FileInfo) (uint64, bool) { return 0, false }

func sysReparse(fi fs.FileInfo) bool {
	if a, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return a.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
	return false
}

func sysOwner(fs.FileInfo) (int, bool) { return 0, false }

// systemSID é o SID da conta do processo, lido do token (sem rodar comando). "" quando não dá.
func systemSID() string {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return ""
	}
	defer func() { _ = tok.Close() }()
	u, err := tok.GetTokenUser()
	if err != nil {
		return ""
	}
	s, err := u.User.Sid.String()
	if err != nil {
		return ""
	}
	return s
}
