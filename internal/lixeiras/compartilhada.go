package lixeiras

import (
	"context"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/PiluTech/toolkit/internal/textsafe"
)

// Lixeiras compartilhadas entre contas: .Trash/<uid> (Linux), .Trashes/<uid> (macOS), $RECYCLE.BIN/<SID> e RECYCLER/<SID>
// (Windows). Cada pasta de conta é um item próprio, e a de cima só sai quando fica vazia. A prova de dono é o NOME (em
// FAT/exFAT o dono do arquivo vem da montagem e não prova nada), e só vale no sistema que criou a pasta: o mesmo número em
// outro sistema não é a mesma conta. Nada vem marcado para quem roda como root ou SYSTEM. O uid 1000 (ou 501) se repete
// entre computadores, então "a pasta da conta atual" não é prova de que foi a pessoa quem apagou aqueles arquivos.
//
// Arquivos soltos no primeiro nível (e links, e nomes que não são de conta) nunca são apagados junto.

// maxOwners é o teto de pastas de conta numa lixeira compartilhada: passou disso, nada ali é provado.
const maxOwners = 256

// maxFlat é o teto de itens soltos numa $RECYCLE.BIN sem pasta de conta: passou disso, nada ali é provado.
const maxFlat = 10000

// sharedPattern diz se o padrão é de uma pasta dividida em subpastas por conta.
func sharedPattern(pattern string) bool {
	switch pattern {
	case ".Trash", ".Trashes", "$RECYCLE.BIN", "RECYCLER":
		return true
	}
	return false
}

// validOwner: uid (só dígitos) ou SID do Windows, conforme o padrão.
func validOwner(pattern, name string) bool {
	switch pattern {
	case ".Trash", ".Trashes":
		return digits(name)
	case "$RECYCLE.BIN", "RECYCLER":
		return sidName(name)
	}
	return false
}

// junkName são os arquivos que o sistema solta em qualquer pasta: não são lixo de ninguém e não são apagados junto.
func junkName(n string) bool {
	low := lowerASCII(n)
	return low == ".ds_store" || low == "desktop.ini" || strings.HasPrefix(n, "._")
}

// account é quem roda o toolkit.
type account struct {
	goos     string
	uid      int
	uidKnown bool
	sid      string
}

func (o Options) account() account {
	return account{goos: o.GOOS, uid: o.UID, uidKnown: o.UIDKnown, sid: o.SID}
}

// root: root e SYSTEM não têm lixeira "própria" que se possa marcar sozinha.
func (a account) root() bool {
	if a.goos == "windows" {
		return a.sid == "S-1-5-18"
	}
	return a.uidKnown && a.uid == 0
}

// owns diz se a lixeira de padrão pattern e dono owner é da conta atual.
func (a account) owns(pattern, owner string) bool {
	if owner == "" || a.root() {
		return false
	}
	switch pattern {
	case ".Trash", ".Trash-<uid>":
		return a.goos == "linux" && a.uidKnown && owner == strconv.Itoa(a.uid)
	case ".Trashes":
		return a.goos == "darwin" && a.uidKnown && owner == strconv.Itoa(a.uid)
	case "$RECYCLE.BIN", "RECYCLER":
		return a.goos == "windows" && a.sid != "" && lowerASCII(owner) == lowerASCII(a.sid)
	}
	return false
}

// sameSystem: a lixeira é do mesmo sistema que está rodando.
func (a account) sameSystem(o Origin) bool {
	return (o == OriginWindows && a.goos == "windows") || (o == OriginMac && a.goos == "darwin") || (o == OriginLinux && a.goos == "linux")
}

// sid devolve o SID da conta no Windows (fora dele não há).
func (d Deps) sid() string {
	if d.SID != nil {
		if s, ok := d.SID(); ok {
			return s
		}
		return ""
	}
	if s := systemSID(); sidName(s) {
		return s
	}
	return ""
}

// mine: a lixeira é da conta atual, ou é uma pasta compartilhada VAZIA do próprio sistema (não há nada de ninguém). A leitura e
// o portão de apagar usam esta mesma condição.
func (a account) mine(e Entry, spec Spec) bool {
	return a.owns(spec.Key, e.Owner) || (e.emptyShared && a.sameSystem(spec.Origin) && !a.root() && (a.uidKnown || a.sid != ""))
}

// ItemName é o nome do item como aparece na tela e como se escolhe na CLI: "pasta/dono" ou só o nome.
func ItemName(e Entry) string {
	if e.Sub != "" {
		return textsafe.Printable(e.Sub)
	}
	return e.Name
}

// sharedList é o primeiro nível de uma lixeira compartilhada.
type sharedList struct {
	owners   []string // pastas com nome de conta
	unproven bool     // há link, arquivo ou nome que não dá para provar (ou contas demais)
	junk     []string // arquivos soltos do sistema
	items    []string // $I/$R soltos em $RECYCLE.BIN, sem pasta de conta (relato em exFAT/FAT)
	other    bool     // há link ou nome que não é de conta nem item da lixeira
}

func listShared(fsys Tree, name, pattern string) (sharedList, error) {
	var l sharedList
	err := fsys.ReadDir(name, func(d fs.DirEntry) bool {
		info, err := d.Info()
		switch {
		case err == nil && kindOf(info) == "pasta" && validOwner(pattern, d.Name()):
			l.owners = append(l.owners, d.Name())
		case err == nil && kindOf(info) == "arquivo" && junkName(d.Name()):
			l.junk = append(l.junk, d.Name())
		case err == nil && pattern == "$RECYCLE.BIN" && recycleItem(d.Name()) && (kindOf(info) == "arquivo" || kindOf(info) == "pasta") && len(l.items) < maxFlat:
			l.items = append(l.items, d.Name())
			l.unproven = true
		default:
			l.unproven, l.other = true, true
		}
		return len(l.owners) <= maxOwners
	})
	sort.Strings(l.owners)
	if len(l.owners) > maxOwners {
		l.owners, l.unproven, l.other = nil, true, true
	}
	return l, err
}

// flat: sem pasta de conta e só com itens da lixeira (e arquivos do sistema). O dono não é provável: só sai por escolha.
func (l sharedList) flat() bool { return len(l.owners) == 0 && len(l.items) > 0 && !l.other }

// scanOwner lê a pasta de UMA conta dentro da lixeira compartilhada.
func scanOwner(ctx context.Context, fsys Tree, top Entry, owner string, rootDev uint64, rootKnown bool, o Options) (Entry, error) {
	e := Entry{Raw: top.Raw, Name: top.Name, Pattern: top.Pattern, Category: top.Category, Origin: top.Origin,
		Kind: "pasta", State: StateOK, Sub: top.Raw + "/" + owner, Owner: owner, top: top.ident}
	fi, err := fsys.Lstat(e.Sub)
	if err != nil {
		return fail(e, err), nil
	}
	e.ident = fi
	if kindOf(fi) != "pasta" {
		e.State = StateIgnored
		return e, nil
	}
	if dev, ok := deviceOf(fi); ok && rootKnown && dev != rootDev {
		e.State, e.OtherDevice = StateIgnored, 1
		return e, nil
	}
	return e, walk(ctx, fsys, e.Sub, rootDev, rootKnown, o.Limits, &e)
}

// statOwner é o dono do arquivo no sistema de arquivos (só para perceber troca; nunca é prova de conta).
func statOwner(fi fs.FileInfo) int {
	if fi == nil {
		return -1
	}
	if u, ok := sysOwner(fi); ok {
		return u
	}
	return -1
}
