package lixeiras

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strconv"
	"time"

	"github.com/PiluTech/toolkit/internal/textsafe"
)

// RootScan é o resultado da leitura da raiz.
type RootScan struct {
	Entries    []Entry
	Incomplete bool
	Err        string
}

// Limits seguram a leitura: um volume com milhões de itens na lixeira não pode travar a ferramenta nem encher a memória.
// Passou do limite, o resultado diz "pelo menos" (Truncated).
type Limits struct {
	VolumeTimeout time.Duration // tempo máximo de UM volume (padrão 90 s): volume travado não prende a ferramenta
	MaxItems      int           // itens por entrada da lista (padrão 500 000)
	MaxDepth      int           // profundidade dentro da entrada (padrão 64)
	MaxRoot       int           // entradas lidas na raiz do volume (padrão 200 000)
}

func (l Limits) volumeTimeout() time.Duration {
	if l.VolumeTimeout > 0 {
		return l.VolumeTimeout
	}
	return 90 * time.Second
}
func (l Limits) items() int { return orDefault(l.MaxItems, 500_000) }
func (l Limits) depth() int { return orDefault(l.MaxDepth, 64) }
func (l Limits) root() int  { return orDefault(l.MaxRoot, 200_000) }

func orDefault(v, d int) int {
	if v <= 0 {
		return d
	}
	return v
}

// Options são os dados do volume que a leitura precisa.
type Options struct {
	Fold     bool // o sistema de arquivos não distingue maiúsculas
	ReadOnly bool // volume montado somente leitura: mostra, nunca marca como apagável
	Limits   Limits
	// GOOS e UID (com UIDKnown) são o sistema e o usuário que rodam o toolkit: só eles decidem o que é "do próprio usuário"
	// (.Trash-<uid> no Linux, .Trashes/<uid> no macOS). Sem UIDKnown nada é "do próprio usuário".
	GOOS     string
	UID      int
	UIDKnown bool
}

// ScanRoot lê a RAIZ de um volume já aberto (fsys é a raiz: o *os.Root na vida real, MapFS nos testes) e devolve as
// entradas da lista fechada. SÓ LEITURA, sem seguir link nem ponto de reanálise e sem atravessar outro dispositivo: cada nome
// é conferido com Lstat e só uma PASTA comum é percorrida. Só a raiz é lida (nada de varredura do volume).
//
// O erro devolvido é só o do contexto (cancelado ou prazo). Erro de leitura no meio da raiz e corte em MaxRoot NÃO são
// silenciosos: o resultado volta Incomplete, e uma lista incompleta não tem nada apagável (docs/lixeiras.md).
func ScanRoot(ctx context.Context, fsys Tree, o Options) (RootScan, error) {
	rootDev, rootKnown := uint64(0), false
	if fi, err := fsys.Lstat("."); err == nil {
		rootDev, rootKnown = deviceOf(fi)
	}
	var rs RootScan
	var scanErr error
	n := 0
	err := fsys.ReadDir(".", func(d fs.DirEntry) bool {
		if err := ctx.Err(); err != nil {
			scanErr = err
			return false
		}
		if n++; n > o.Limits.root() {
			rs.Incomplete = true
			rs.Err = fmt.Sprintf("limite de %d entradas na raiz", o.Limits.root())
			return false
		}
		spec, ok := Classify(d.Name(), o.Fold)
		if !ok {
			return true
		}
		e, err := scanEntry(ctx, fsys, d.Name(), spec, rootDev, rootKnown, o)
		if err != nil {
			scanErr = err
			return false
		}
		rs.Entries = append(rs.Entries, e)
		return true
	})
	sort.Slice(rs.Entries, func(i, j int) bool { return rs.Entries[i].Raw < rs.Entries[j].Raw })
	if scanErr != nil {
		return rs, scanErr
	}
	if err != nil {
		rs.Incomplete = true
		rs.Err = textsafe.Line(err.Error())
	}
	if rs.Incomplete {
		for i := range rs.Entries {
			e := &rs.Entries[i]
			e.Deletable, e.DefaultMarked, e.Why = false, false, WhyIncomplete
		}
	}
	return rs, nil
}

// dirBatch é quantas entradas se leem de cada vez: um diretório com milhões de nomes não vira milhões de strings na memória
// antes de os limites poderem agir.
const dirBatch = 1024

// readBatches lê o diretório já aberto em lotes e chama fn para cada entrada; fn devolve false para parar.
func readBatches(f fs.File, fn func(fs.DirEntry) bool) error {
	rd, ok := f.(fs.ReadDirFile)
	if !ok {
		return errors.New("não é um diretório")
	}
	for {
		des, err := rd.ReadDir(dirBatch)
		for _, d := range des {
			if !fn(d) {
				return nil
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if len(des) == 0 {
			return nil
		}
	}
}

func kindOf(fi fs.FileInfo) string {
	m := fi.Mode()
	switch {
	case m&fs.ModeSymlink != 0 || isReparse(fi):
		return "link"
	case m.IsDir():
		return "pasta"
	case m.IsRegular():
		return "arquivo"
	}
	return "outro"
}

func scanEntry(ctx context.Context, fsys Tree, name string, spec Spec, rootDev uint64, rootKnown bool, o Options) (Entry, error) {
	e := Entry{
		Raw: name, Name: textsafe.Printable(name), Pattern: spec.Key,
		Category: spec.Category, Origin: spec.Origin, // DefaultMarked nasce false: só decide() liga (retorno antecipado nunca sai marcado)
	}
	fi, err := fsys.Lstat(name)
	if err != nil {
		return fail(e, err), nil
	}
	e.Kind = kindOf(fi)
	e.ident = fi
	if e.Kind == "link" || e.Kind == "outro" {
		e.State = StateIgnored // link ou especial no lugar da pasta: nunca seguido, nunca apagável
		return e, nil
	}
	if (spec.WantDir && e.Kind != "pasta") || (!spec.WantDir && e.Kind != "arquivo") {
		e.State = StateIgnored
		return e, nil
	}
	if dev, ok := deviceOf(fi); ok && rootKnown && dev != rootDev {
		e.State = StateIgnored // a própria entrada é outro ponto de montagem
		e.OtherDevice = 1
		return e, nil
	}
	e.State = StateOK
	if e.Kind == "pasta" {
		e.NoRead = fi.Mode().Perm()&0o444 == 0
	}
	handled := false
	if e.Kind == "pasta" && e.NoRead && spec.Key == ".Trashes" && o.GOOS == "darwin" && o.UIDKnown {
		// .Trashes com modo 1333 (o Finder): só a subpasta do próprio usuário deixa listar; o item passa a ser o CONTEÚDO dela
		h, err := scanOwnTrashes(ctx, fsys, name, rootDev, rootKnown, o, &e)
		if err != nil {
			return e, err
		}
		handled = h
	}
	switch {
	case e.Kind == "arquivo":
		e.Items, e.Bytes = 1, fi.Size()
	case handled:
	default:
		if err := walk(ctx, fsys, name, rootDev, rootKnown, o.Limits, &e); err != nil {
			return e, err
		}
	}
	if ambiguous[spec.Key] {
		e.Evidence = e.State == StateOK && trashEvidence(fsys, name, spec.Key)
	}
	shared := ""
	if sharedTrash(o.GOOS, spec.Key) && e.Kind == "pasta" {
		shared = sharedTrashRefusal(fsys, name, o.UID, o.UIDKnown)
	}
	decide(&e, spec, o, shared)
	return e, nil
}

// ownTrashUID: o nome é ".Trash-<uid>" e o uid é o do usuário que roda (sem zeros à esquerda, sem outra forma de escrever).
func ownTrashUID(raw string, o Options) bool {
	const p = ".trash-"
	if !o.UIDKnown || len(raw) <= len(p) {
		return false
	}
	return raw[len(p):] == strconv.Itoa(o.UID)
}

// ambiguous são os nomes que também aparecem como pasta comum de usuário: só valem como lixeira com prova no conteúdo.
var ambiguous = map[string]bool{"RECYCLER": true, "RECYCLED": true, ".Trash": true}

// decide fixa Deletable, DefaultMarked e Why. A classificação manda primeiro (só mostrar nunca apaga); depois o estado da
// leitura, o volume, e o que há dentro: outro ponto de montagem impede apagar a pasta por INTEIRO. Link, ponto de reanálise e
// item especial dentro NÃO impedem mais (PR 2): o apagar é item a item e remove o próprio link, sem seguir. Nunca vem marcada
// o que não é apagável.
func decide(e *Entry, spec Spec, o Options, shared string) {
	e.Deletable = spec.Deletable
	switch {
	case !spec.Deletable:
		// só mostrar: sem ressalva a explicar
	case shared == WhyOtherUser:
		// antes do estado: a pasta do outro costuma nem ser legível, e o motivo que importa é de quem ela é
		e.Deletable, e.Why = false, WhyOtherUser
	case e.State != StateOK || e.Unreadable > 0:
		e.Deletable, e.Why = false, WhyState
	case o.ReadOnly:
		e.Deletable, e.Why = false, WhyReadOnly
	case e.OtherDevice > 0:
		e.Deletable, e.Why = false, WhyOtherDevice
	case spec.Key == ".Trash-<uid>" && o.GOOS == "linux" && !ownTrashUID(e.Raw, o):
		e.Deletable, e.Why = false, WhyOtherUser // a lixeira de outro usuário não é nossa
	case shared != "":
		e.Deletable, e.Why = false, shared
	case e.Truncated:
		e.Deletable, e.Why = false, WhyTruncated // leitura cortada (MaxItems/MaxDepth): o que há dentro não foi visto por inteiro
	}
	e.DefaultMarked = spec.DefaultMarked && e.Deletable
	if e.DefaultMarked && ambiguous[spec.Key] && !e.Evidence {
		e.DefaultMarked, e.Why = false, WhyNoEvidence
	}
}

// trashEvidence procura, no conteúdo, a prova de que a pasta é mesmo uma lixeira: S-1-5-* (SID), INFO2, $I/$R + 6
// alfanuméricos (+ extensão opcional, Windows) ou a pasta do uid com files/info (freedesktop). desktop.ini sozinho NÃO prova
// nada (qualquer pasta de usuário tem um). Lê só o primeiro nível (e um, para o uid), com teto.
func trashEvidence(fsys Tree, name, key string) bool {
	found, seen := false, 0
	var uids []string
	_ = fsys.ReadDir(name, func(d fs.DirEntry) bool {
		if seen++; seen > 512 {
			return false
		}
		n, low := d.Name(), lowerASCII(d.Name())
		switch key {
		case "RECYCLER", "RECYCLED":
			if low == "info2" || recycleItem(n) {
				found = true
			}
			if key == "RECYCLER" && d.IsDir() && sidName(n) {
				found = true
			}
		case ".Trash":
			if d.IsDir() && digits(n) {
				uids = append(uids, n)
			}
		}
		return !found
	})
	if found {
		return true
	}
	for i, u := range uids {
		if i >= 8 {
			break
		}
		_ = fsys.ReadDir(name+"/"+u, func(d fs.DirEntry) bool {
			if l := lowerASCII(d.Name()); l == "files" || l == "info" {
				found = true
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}

// recycleItem: $I ou $R + exatamente 6 letras/números + extensão opcional (".txt"): o nome que o Windows dá aos itens da
// lixeira. "$Receitas.docx" (um arquivo de usuário) não casa.
func recycleItem(n string) bool {
	if len(n) < 8 || n[0] != '$' || (n[1]|0x20 != 'i' && n[1]|0x20 != 'r') {
		return false
	}
	for i := 2; i < 8; i++ {
		if !alnum(n[i]) {
			return false
		}
	}
	rest := n[8:]
	if rest == "" {
		return true
	}
	if rest[0] != '.' || len(rest) < 2 || len(rest) > 17 {
		return false
	}
	for i := 1; i < len(rest); i++ {
		if !alnum(rest[i]) {
			return false
		}
	}
	return true
}

func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// sidName: S-1-5-<números e hífens> (o identificador de segurança do Windows que dá nome à pasta de cada usuário).
func sidName(n string) bool {
	const p = "S-1-5-"
	if len(n) <= len(p) || n[:len(p)] != p {
		return false
	}
	for i := len(p); i < len(n); i++ {
		if (n[i] < '0' || n[i] > '9') && n[i] != '-' {
			return false
		}
	}
	return true
}

func fail(e Entry, err error) Entry {
	if errors.Is(err, fs.ErrPermission) {
		e.State = StateNoPerm
		e.PermKind = permKind(err)
	} else {
		e.State = StateError
	}
	e.Err = textsafe.Line(err.Error())
	return e
}

type frame struct {
	path  string
	depth int
}

// walk percorre a pasta com uma pilha (sem recursão) e soma em e. Conta itens e bytes de arquivos comuns; link, ponto de
// reanálise e especial entram na conta como 1 item e NÃO são seguidos; pasta em outro dispositivo não entra.
func walk(ctx context.Context, fsys Tree, root string, rootDev uint64, rootKnown bool, lim Limits, e *Entry) error {
	stack := []frame{{root, 0}}
	var ctxErr error
	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		err := fsys.ReadDir(f.path, func(d fs.DirEntry) bool {
			if err := ctx.Err(); err != nil {
				ctxErr = err
				return false
			}
			if e.Items >= lim.items() {
				e.Truncated = true
				return false
			}
			info, err := d.Info()
			if err != nil {
				e.Items++
				e.Unreadable++
				return true
			}
			child := f.path + "/" + d.Name()
			switch kindOf(info) {
			case "arquivo":
				e.Items++
				e.Bytes += info.Size()
			case "pasta":
				if dev, ok := deviceOf(info); ok && rootKnown && dev != rootDev {
					e.OtherDevice++
					return true
				}
				e.Items++
				if f.depth+1 >= lim.depth() {
					e.Truncated = true
					return true
				}
				stack = append(stack, frame{child, f.depth + 1})
			default: // link, ponto de reanálise, pipe, socket, dispositivo
				e.Items++
				e.NotFollowed++
			}
			return true
		})
		if ctxErr != nil {
			return ctxErr
		}
		if e.Truncated && e.Items >= lim.items() {
			return nil
		}
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				e.Unreadable++
				e.State = StateNoPerm
				if e.PermKind == "" {
					e.PermKind = permKind(err)
				}
			} else {
				e.State = StateError
				e.Err = textsafe.Line(err.Error())
			}
		}
	}
	return nil
}
