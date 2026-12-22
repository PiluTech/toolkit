//go:build !windows

package lixeiras

import (
	"os"
	"syscall"
)

// diskFree é o espaço livre para quem não é root (f_bavail), lido pelo DESCRITOR da raiz aberta (fstatfs): se o disco foi
// arrancado, o descritor falha em vez de responder com o disco do ponto de montagem que sobrou. Só consulta.
func diskFree(root *os.Root) (uint64, error) {
	f, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	var st syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &st); err != nil { //nolint:gosec // descritor de arquivo cabe em int
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil //nolint:unconvert,gosec // os tipos variam por SO
}
