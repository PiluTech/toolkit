//go:build !windows

package lixeiras

import "syscall"

// diskFree é o espaço livre para quem não é root (f_bavail), lido do sistema: só consulta.
func diskFree(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil //nolint:unconvert,gosec // os tipos variam por SO
}
