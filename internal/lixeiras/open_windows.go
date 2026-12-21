//go:build windows

package lixeiras

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

func samePath(a, b string) bool { return strings.EqualFold(a, b) }

// checkIdentity compara o número de série do volume lido no HANDLE da raiz aberta com o da listagem. (A VERIFICAR em VM.)
func checkIdentity(root *os.Root, v Volume) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return err
	}
	if v.Serial == "" || !strings.EqualFold(fmt.Sprintf("%08X", info.VolumeSerialNumber), v.Serial) {
		return ErrIdentity
	}
	return nil
}
