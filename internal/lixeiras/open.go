package lixeiras

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Erros de OpenVolume.
var (
	ErrNotCandidate = errors.New("o volume não é candidato")
	ErrMountLink    = errors.New("o ponto de montagem passa por um link")
	ErrIdentity     = errors.New("o ponto de montagem não é o dispositivo anunciado")
)

// OpenVolume abre a raiz do volume como os.Root e confere a IDENTIDADE no próprio descritor aberto (não no caminho): a raiz
// montada tem de repetir o dispositivo anunciado pelo diskutil/lsblk (st_dev) ou o número de série do volume (Windows). Isso
// recusa uma pasta comum criada em /Volumes/X e um ponto de montagem trocado depois da listagem. O caminho do ponto de
// montagem não pode passar por link. Quem chama fecha a raiz.
func OpenVolume(v Volume) (*os.Root, error) {
	if !v.Eligible || !v.Mounted || v.Mount == "" {
		return nil, ErrNotCandidate
	}
	clean := filepath.Clean(v.Mount)
	if !filepath.IsAbs(clean) {
		return nil, fmt.Errorf("%w: caminho não absoluto", ErrNotCandidate)
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, err
	}
	if !samePath(resolved, clean) {
		return nil, ErrMountLink
	}
	fi, err := os.Lstat(clean)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: não é uma pasta", ErrNotCandidate)
	}
	root, err := os.OpenRoot(clean)
	if err != nil {
		return nil, err
	}
	if err := checkIdentity(root, v); err != nil {
		_ = root.Close()
		return nil, err
	}
	return root, nil
}
