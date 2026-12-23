package lixeiras

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// O .Trashes que o Finder cria na raiz de um volume tem modo 1333 (-wx-wx-wt): ninguém lista a pasta, mas cada usuário entra
// na PRÓPRIA subpasta (.Trashes/<uid>). O os.Root recusa atravessar esse modo (abre cada pedaço do caminho para leitura:
// "permission denied"), então a subpasta própria é aberta como uma raiz de verdade, pelo caminho do ponto de montagem, e a
// identidade é amarrada: .Trashes e a subpasta são pastas comuns (sem link), no mesmo dispositivo da raiz do volume, a subpasta
// é do uid de quem roda, o descritor aberto é o mesmo arquivo que o Lstat viu, e depois de aberta os dois continuam os mesmos.

// subOpener é a capacidade opcional de uma Tree de abrir a subpasta própria de uma pasta que não deixa listar.
type subOpener interface {
	// OpenOwnSub abre parent/name (parent é um nome da raiz; name, só dígitos) como raiz própria e devolve a Tree, a identidade
	// (Lstat) da subpasta e o fechamento. Qualquer dúvida é erro.
	OpenOwnSub(parent, name string, uid int) (Tree, fs.FileInfo, func() error, error)
}

var errNoSub = errors.New("subpasta própria indisponível")

func (t rootTree) OpenOwnSub(parent, name string, uid int) (Tree, fs.FileInfo, func() error, error) {
	sub, sfi, err := openOwnSubRoot(Deps{}, t.r, t.mount, parent, name, uid)
	if err != nil {
		return nil, nil, nil, err
	}
	return rootTree{r: sub}, sfi, sub.Close, nil
}

// openOwnSubRoot é o passo a passo descrito no topo do arquivo. Quem chama fecha a raiz devolvida.
func openOwnSubRoot(d Deps, r *os.Root, mount, parent, name string, uid int) (*os.Root, fs.FileInfo, error) {
	if mount == "" || parent == "" || !digits(name) || strings.ContainsAny(parent, "/\\") || strconv.Itoa(uid) != name {
		return nil, nil, errNoSub
	}
	rfi, err := r.Lstat(".")
	if err != nil {
		return nil, nil, err
	}
	rootDev, ok := deviceOf(rfi)
	if !ok {
		return nil, nil, errNoSub
	}
	pfi, err := r.Lstat(parent) // o Lstat da própria pasta 1333 funciona (só atravessá-la é que não)
	if err != nil {
		return nil, nil, err
	}
	if kindOf(pfi) != "pasta" || !sameDev(pfi, rootDev) {
		return nil, nil, errNoSub
	}
	// o .Trashes que o CAMINHO do ponto de montagem alcança tem de ser o mesmo que a raiz aberta vê (ponto de montagem trocado por
	// um link para outra pasta do mesmo dispositivo não passa)
	if afi, err := os.Lstat(filepath.Join(mount, parent)); err != nil || !d.same()(pfi, afi) {
		return nil, nil, errNoSub
	}
	abs := filepath.Join(mount, parent, name)
	sfi, err := os.Lstat(abs)
	if err != nil {
		return nil, nil, err
	}
	if kindOf(sfi) != "pasta" || !sameDev(sfi, rootDev) {
		return nil, nil, errNoSub
	}
	if own, ok := sysOwner(sfi); !ok || own != uid {
		return nil, nil, errNoSub
	}
	if d.beforeOpen != nil {
		d.beforeOpen(r, name)
	}
	sub, err := os.OpenRoot(abs)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*os.Root, fs.FileInfo, error) {
		_ = sub.Close()
		return nil, nil, err
	}
	// com o descritor aberto: a subpasta pelo caminho é a mesma (arquivo, ModTime e tipo) e o .Trashes continua o mesmo
	st, err := sub.Stat(".")
	if err != nil {
		return fail(errNoSub)
	}
	sfi2, err := os.Lstat(abs)
	if err != nil || verifyOpened(d.same(), sfi, st, sfi2) != nil {
		return fail(errNoSub)
	}
	pfi2, err := r.Lstat(parent)
	if err != nil || kindOf(pfi2) != "pasta" || !d.same()(pfi, pfi2) {
		return fail(errNoSub)
	}
	return sub, sfi, nil
}

func sameDev(fi fs.FileInfo, dev uint64) bool {
	d, ok := deviceOf(fi)
	return ok && d == dev
}

// scanOwnTrashes tenta o caso do .Trashes sem leitura: lê o conteúdo de .Trashes/<uid> do próprio usuário e passa o item a ser
// ele. Devolve false (sem erro) quando não dá: a entrada segue o caminho normal (não lida, não apagável). Só o erro do contexto
// sobe.
func scanOwnTrashes(ctx context.Context, fsys Tree, name string, rootDev uint64, rootKnown bool, o Options, e *Entry) (bool, error) {
	op, ok := fsys.(subOpener)
	if !ok {
		return false, nil
	}
	uid := strconv.Itoa(o.UID)
	sub, sfi, closeSub, err := op.OpenOwnSub(name, uid, o.UID)
	if err != nil {
		return false, nil //nolint:nilerr // não dá para abrir a subpasta própria: a entrada fica não lida e não apagável
	}
	defer func() { _ = closeSub() }()
	e.Sub, e.Owner, e.OtherSubs, e.NoRead, e.ident = name+"/"+uid, uid, true, false, sfi
	return true, walk(ctx, sub, ".", rootDev, rootKnown, o.Limits, e)
}
