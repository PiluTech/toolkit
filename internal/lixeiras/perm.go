package lixeiras

import (
	"errors"
	"syscall"
)

// permKind separa as duas negações de permissão, que têm causas e remédios diferentes: EPERM ("operação não permitida": no
// macOS é a proteção de privacidade, TCC) e EACCES (dono ou modo da pasta). No Windows o acesso negado é do segundo tipo.
func permKind(err error) string {
	if errors.Is(err, syscall.EPERM) {
		return PermPrivacy
	}
	return PermMode
}
