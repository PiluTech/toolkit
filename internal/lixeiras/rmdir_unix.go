//go:build !windows

package lixeiras

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// rmdirOnly é o rmdir(2) de um nome dentro da raiz aberta: nunca tira arquivo nem link.
func rmdirOnly(r *os.Root, name string) error {
	if !oneName(name) {
		return errName
	}
	f, err := r.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	for {
		err = unix.Unlinkat(int(f.Fd()), name, unix.AT_REMOVEDIR) //nolint:gosec // descritor de arquivo cabe em int
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.ENOTDIR):
		return errNotDir
	}
	return &fs.PathError{Op: "rmdir", Path: name, Err: err}
}
