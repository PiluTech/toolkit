//go:build windows

package lixeiras

import "golang.org/x/sys/windows"

// diskFree é o espaço livre para o usuário (GetDiskFreeSpaceEx): só consulta. (A VERIFICAR em VM.)
func diskFree(path string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return 0, err
	}
	return avail, nil
}
