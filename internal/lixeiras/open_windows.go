//go:build windows

package lixeiras

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// volumeNameGUID é VOLUME_NAME_GUID do GetFinalPathNameByHandle.
const volumeNameGUID = 0x1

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
	// o serial tem só 32 bits e se repete: o GUID do volume vem do MESMO handle (caminho final em formato de GUID) e tem de ser o
	// da listagem. (A VERIFICAR em VM.)
	buf := make([]uint16, 1024)
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), volumeNameGUID)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return ErrIdentity
	}
	path := windows.UTF16ToString(buf[:n])
	i := strings.Index(strings.ToLower(path), `\\?\volume{`)
	j := strings.Index(path, `}`)
	if i != 0 || j < 0 || v.UUID == "" || !strings.EqualFold(path[len(`\\?\volume{`):j], v.UUID) {
		return ErrIdentity
	}
	return nil
}
