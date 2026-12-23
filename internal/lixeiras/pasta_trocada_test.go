package lixeiras

import (
	"context"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

// toFile troca a pasta p por um arquivo de mesmo nome (a pasta fica em keep/).
func (f *volFix) toFile(t *testing.T, rel string) {
	t.Helper()
	must(t, os.MkdirAll(f.path("keep"), 0o755))
	must(t, os.Rename(f.path(rel), f.path("keep/antiga")))
	must(t, os.WriteFile(f.path(rel), []byte("não é pasta"), 0o644))
}

func (f *volFix) isFile(t *testing.T, rel string, res *Result) {
	t.Helper()
	if fi, err := os.Lstat(f.path(rel)); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("o arquivo posto no lugar da pasta saiu: %v", err)
	}
	if res.OK() || res.Items[0].Reason != LeftChanged {
		t.Errorf("disse que apagou: %+v", res.Items[0])
	}
}

func TestPastaDaContaUnicaTrocadaPorArquivo(t *testing.T) {
	// a remoção da pasta de topo só aceita pasta: o que tomou o nome depois da prova fica
	t.Run("sem pasta de conta", func(t *testing.T) {
		f := newVolFixture(t)
		f.put(t, "$RECYCLE.BIN/$IAB12CD.txt", "i")
		chosen := f.allChosen()
		f.deps.afterProof = func() { f.toFile(t, "$RECYCLE.BIN") }
		f.isFile(t, "$RECYCLE.BIN", f.prepareChosen(t, chosen).Execute(context.Background()))
	})
	for name, c := range map[string]struct{ setup, swapOn, rel string }{
		"pasta comum":           {".Spotlight-V100/a", ".Spotlight-V100", ".Spotlight-V100"},
		"a de cima da conta":    {".Trashes/UID/a", ".Trashes", ".Trashes"},
		"a da conta":            {".Trashes/UID/a", "UID", ".Trashes/UID"},
		"subpasta de uma pasta": {".Spotlight-V100/sub/a", "sub", ".Spotlight-V100/sub"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newVolFixture(t)
			uid := strconv.Itoa(os.Getuid())
			r := strings.NewReplacer("UID", uid)
			f.put(t, r.Replace(c.setup), "x")
			done := false
			f.deps.remove = func(root *os.Root, n string, dir bool) error {
				if n == r.Replace(c.swapOn) && !done {
					done = true
					f.toFile(t, r.Replace(c.rel))
				}
				return f.spy.remove(root, n, dir)
			}
			var p *Prepared
			if strings.HasPrefix(c.setup, ".Spotlight") {
				p = f.prepare(t, ".Spotlight-V100")
			} else {
				p = f.prepareChosen(t, nil)
			}
			res := p.Execute(context.Background())
			if fi, err := os.Lstat(f.path(r.Replace(c.rel))); err != nil || !fi.Mode().IsRegular() {
				t.Errorf("o arquivo posto no lugar da pasta saiu: %v", err)
			}
			// a de cima só sai se der: o que havia dentro da conta saiu mesmo
			if name != "a de cima da conta" && (res.OK() || res.Items[0].Reason != LeftChanged) {
				t.Errorf("disse que apagou: %+v", res.Items[0])
			}
		})
	}
}

// No lugar da pasta da conta surge um arquivo depois da prova: no primeiro nível só se desce em pasta.
func TestPastaDaContaViraArquivoDepoisDaProva(t *testing.T) {
	f, own, _ := ownFix(t)
	f.deps.afterProof = func() { f.toFile(t, ".Trashes/"+own) }
	f.isFile(t, ".Trashes/"+own, f.prepareChosen(t, nil).Execute(context.Background()))
}

// Surge algo que não é da lixeira e a data da pasta continua a mesma: só a prova refeita no descritor segura.
func TestLixeiraSemContaRefazAProvaNoDescritor(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/$IAB12CD.txt", "i")
	p := f.prepareChosen(t, f.allChosen())
	before, err := os.Lstat(f.path("$RECYCLE.BIN"))
	must(t, err)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-9/a", "a")
	must(t, os.Chtimes(f.path("$RECYCLE.BIN"), before.ModTime(), before.ModTime()))
	res := p.Execute(context.Background())
	if res.OK() || res.Items[0].Reason != LeftChanged || f.spy.calls.Load() != 0 || !exists(f.path("$RECYCLE.BIN/$IAB12CD.txt")) {
		t.Errorf("res = %+v", res.Items)
	}
}

// A pasta compartilhada vazia só vem marcada no sistema dela.
func TestPastaVaziaDeOutroSistemaNaoVemMarcada(t *testing.T) {
	for name, c := range map[string]struct {
		dir  string
		o    Options
		mark bool
	}{
		".Trashes no linux":       {".Trashes", Options{GOOS: "linux", UID: 1000, UIDKnown: true}, false},
		"$RECYCLE.BIN no mac":     {"$RECYCLE.BIN", Options{GOOS: "darwin", UID: 501, UIDKnown: true, Fold: true}, false},
		".Trash vazia no linux":   {".Trash", Options{GOOS: "linux", UID: 1000, UIDKnown: true}, false},
		"RECYCLER vazia no win":   {"RECYCLER", Options{GOOS: "windows", SID: sidMe, Fold: true}, false},
		"$RECYCLE.BIN no windows": {"$RECYCLE.BIN", Options{GOOS: "windows", SID: sidMe, Fold: true}, true},
	} {
		e := byName(scan(t, fstest.MapFS{c.dir: {Mode: fs.ModeDir | 0o755}}, c.o), c.dir)
		if e == nil || e.DefaultMarked != c.mark {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

func TestNotaDaPropriaSubpastaFalaDoIDENaoDaPessoa(t *testing.T) {
	for l, c := range map[diagfmt.Lang]struct{ want, nope string }{
		diagfmt.PT: {"id da conta atual", "seu usuário"},
		diagfmt.EN: {"id of the current account", "your own"},
		diagfmt.ES: {"id de la cuenta actual", "su usuario"},
	} {
		for _, code := range []string{NoteTrashesOwn, NoteTrashesNoRead} {
			if s := noteText(code, l); !strings.Contains(s, c.want) || strings.Contains(s, c.nope) {
				t.Errorf("%v %s: %s", l, code, s)
			}
		}
	}
}
