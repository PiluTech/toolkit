//go:build windows

package lixeiras

import (
	"os"

	"golang.org/x/sys/windows"
)

// diskFree é o espaço livre para o usuário (GetDiskFreeSpaceEx), lido pelo volume do HANDLE da raiz aberta (o caminho
// final em formato de GUID `\\?\Volume{...}\`), nunca pela letra: se o disco saiu, a letra pode apontar para outro.
// Só consulta. (A VERIFICAR em VM.)
func diskFree(root *os.Root) (uint64, error) {
	f, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]uint16, 1024)
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), volumeNameGUID)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return 0, ErrIdentity
	}
	vol := windows.UTF16ToString(buf[:n])
	// só a raiz do volume: `\\?\Volume{GUID}\`
	if j := indexByte(vol, '}'); j > 0 {
		vol = vol[:j+1] + `\`
	}
	p, err := windows.UTF16PtrFromString(vol)
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return 0, err
	}
	return avail, nil
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}
