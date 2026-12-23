//go:build windows

package lixeiras

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// FILE_DISPOSITION_INFO_EX: apagar, com semântica POSIX, ignorando o atributo somente leitura (como o Remove do Go).
const dispositionFlags = 0x1 | 0x2 | 0x10

// rmdirOnly abre o próprio item (sem seguir link), confere NO HANDLE que é pasta e marca esse handle para apagar: um arquivo
// posto no lugar nunca sai. O caminho é o do handle da raiz aberta (GUID do volume), nunca o da letra. (A VERIFICAR em VM em
// FAT32/exFAT.)
func rmdirOnly(r *os.Root, name string) error {
	if !oneName(name) {
		return errName
	}
	f, err := r.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), volumeNameGUID)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return ErrIdentity
	}
	p, err := windows.UTF16PtrFromString(strings.TrimRight(windows.UTF16ToString(buf[:n]), `\`) + `\` + name)
	if err != nil {
		return err
	}
	fail := func(err error) error { return &fs.PathError{Op: "rmdir", Path: name, Err: err} }
	h, err := windows.CreateFile(p, windows.DELETE|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return fail(err)
	}
	// junção e link para pasta também têm o atributo de pasta: ficam, como o ENOTDIR do Unix
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errNotDir
	}
	ex := [4]byte{dispositionFlags}
	err = windows.SetFileInformationByHandle(h, windows.FileDispositionInfoEx, &ex[0], uint32(len(ex)))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		// FAT/exFAT: só a forma antiga, que recusa pasta somente leitura
		old := [1]byte{1}
		err = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &old[0], uint32(len(old)))
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) && info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0 {
			return errReadOnlyDir
		}
	}
	if err != nil {
		return fail(err)
	}
	return nil
}
