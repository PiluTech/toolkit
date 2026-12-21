package lixeiras

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"sort"

	"github.com/PiluTech/toolkit/internal/textsafe"
)

// Limits seguram a leitura: um volume com milhões de itens na lixeira não pode travar a ferramenta nem encher a memória.
// Passou do limite, o resultado diz "pelo menos" (Truncated).
type Limits struct {
	MaxItems int // itens por entrada da lista (padrão 500 000)
	MaxDepth int // profundidade dentro da entrada (padrão 64)
	MaxRoot  int // entradas lidas na raiz do volume (padrão 200 000)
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
}

// ScanRoot lê a RAIZ de um volume já aberto (fsys é a raiz: `os.Root.FS()` na vida real, MapFS nos testes) e devolve as
// entradas da lista fechada. SÓ LEITURA, sem seguir link nem ponto de reanálise e sem atravessar outro dispositivo: cada nome
// é conferido com Lstat e só uma PASTA comum é percorrida. Só a raiz é lida (nada de varredura do volume).
func ScanRoot(ctx context.Context, fsys Tree, o Options) ([]Entry, error) {
	rootDev, rootKnown := uint64(0), false
	if fi, err := fsys.Lstat("."); err == nil {
		rootDev, rootKnown = deviceOf(fi)
	}
	var out []Entry
	var scanErr error
	n := 0
	err := fsys.ReadDir(".", func(d fs.DirEntry) bool {
		if err := ctx.Err(); err != nil {
			scanErr = err
			return false
		}
		if n++; n > o.Limits.root() {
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
		out = append(out, e)
		return true
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Raw < out[j].Raw })
	if scanErr != nil {
		return out, scanErr
	}
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return out, nil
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
		Category: spec.Category, Origin: spec.Origin, DefaultMarked: spec.DefaultMarked,
	}
	fi, err := fsys.Lstat(name)
	if err != nil {
		return fail(e, err), nil
	}
	e.Kind = kindOf(fi)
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
	if e.Kind == "arquivo" {
		e.Items, e.Bytes = 1, fi.Size()
	} else if err := walk(ctx, fsys, name, rootDev, rootKnown, o.Limits, &e); err != nil {
		return e, err
	}
	e.Deletable = spec.Deletable && e.State == StateOK && !o.ReadOnly
	return e, nil
}

func fail(e Entry, err error) Entry {
	if errors.Is(err, fs.ErrPermission) {
		e.State = StateNoPerm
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
			} else {
				e.State = StateError
				e.Err = textsafe.Line(err.Error())
			}
		}
	}
	return nil
}
