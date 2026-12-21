//go:build !windows

package lixeiras

import (
	"errors"
	"os"
	"syscall"
)

// statRdev devolve o st_rdev de um nó de dispositivo (Lstat: um link no lugar do nó não vale).
func statRdev(path string) (uint64, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || fi.Mode()&os.ModeDevice == 0 {
		return 0, errors.New("não é um nó de dispositivo")
	}
	return uint64(st.Rdev), nil //nolint:unconvert // o tipo varia por SO (int32 no macOS)
}
