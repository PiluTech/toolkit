package lixeiras

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PiluTech/toolkit/internal/textsafe"
)

// Erros de OpenVolume.
var (
	ErrNotCandidate = errors.New("o volume não é candidato")
	ErrMountLink    = errors.New("o ponto de montagem passa por um link")
	ErrIdentity     = errors.New("o ponto de montagem não é o dispositivo anunciado")
	// ErrQuery: o sistema não respondeu a consulta. Não é o mesmo que o disco ter saído nem mudado.
	ErrQuery = errors.New("não foi possível consultar o disco")
)

// OpenVolume abre a raiz do volume como os.Root e confere a IDENTIDADE no próprio descritor aberto (não no caminho): a raiz
// montada tem de repetir o dispositivo anunciado pelo diskutil/lsblk (st_dev) ou o número de série do volume (Windows). Isso
// recusa uma pasta comum criada em /Volumes/X e um ponto de montagem trocado depois da listagem. O caminho do ponto de
// montagem não pode passar por link. Quem chama fecha a raiz.
func OpenVolume(ctx context.Context, goos string, d Deps, v Volume) (*os.Root, error) {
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
	if err := d.confirmIdentity(ctx, goos, v); err != nil {
		_ = root.Close()
		return nil, err
	}
	return root, nil
}

// queryPause é a espera antes da única nova tentativa de uma consulta que falhou.
const queryPause = 300 * time.Millisecond

// confirmIdentity reconsulta o sistema com a raiz já aberta e exige que o volume daquele ponto de montagem seja o mesmo da
// listagem: mesmo nó, mesmo dispositivo e o MESMO UUID, não vazio. O st_dev e o nó sozinhos não bastam: um volume trocado
// no mesmo ponto de montagem (mesmo nó, outro UUID) passa por eles. Sem UUID = recusado, e não conseguir reconsultar também.
//
// Três recusas diferentes: ctx cancelado (o erro do ctx), consulta que falhou (ErrQuery, com UMA nova tentativa, que refaz a
// comparação inteira) e volume que não é o mesmo (ErrIdentity, sem nova tentativa).
func (d Deps) confirmIdentity(ctx context.Context, goos string, v Volume) error {
	if !validUUID(v.UUID) {
		return fmt.Errorf("%w: o volume não tem UUID", ErrIdentity)
	}
	err := d.compareIdentity(ctx, goos, v)
	if errors.Is(err, ErrQuery) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("conferência interrompida: %w", ctx.Err())
		case <-time.After(queryPause):
		}
		err = d.compareIdentity(ctx, goos, v)
	}
	return err
}

func (d Deps) compareIdentity(ctx context.Context, goos string, v Volume) error {
	now, note, qerr := listVolumes(ctx, goos, d)
	// antes de olhar o resultado: com o ctx cancelado o que a listagem devolveu não vale (e o erro dela perde a causa)
	if ctx.Err() != nil {
		return fmt.Errorf("conferência interrompida: %w", ctx.Err())
	}
	if qerr != nil {
		return fmt.Errorf("%w: %s", ErrQuery, textsafe.Line(qerr.Error()))
	}
	for _, n := range now {
		if n.queryFailed && (n.Device == v.Device || n.Mount == v.Mount) {
			return fmt.Errorf("%w: %s", ErrQuery, n.Detail)
		}
	}
	if len(note) > 0 {
		return fmt.Errorf("%w: não deu para reconsultar o sistema", ErrIdentity)
	}
	for _, n := range now {
		if n.Device != v.Device || n.Mount != v.Mount {
			continue
		}
		if !n.Eligible || !validUUID(n.UUID) || !strings.EqualFold(n.UUID, v.UUID) || n.Dev != v.Dev || !strings.EqualFold(n.Serial, v.Serial) {
			return fmt.Errorf("%w: o volume mudou desde a listagem", ErrIdentity)
		}
		return nil
	}
	return fmt.Errorf("%w: o volume não aparece mais na reconsulta", ErrIdentity)
}
