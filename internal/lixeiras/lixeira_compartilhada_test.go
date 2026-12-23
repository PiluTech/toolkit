package lixeiras

import (
	"context"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

// forged monta a entrada de UMA conta como se uma leitura a tivesse dado por apagável e marcada: o portão antes de apagar tem
// de provar de novo, sem confiar nela.
func forged(t *testing.T, f *volFix, owner string) (*Prepared, Entry) {
	t.Helper()
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	top, err := root.Lstat(".Trash")
	if err != nil {
		t.Fatal(err)
	}
	fi, err := root.Lstat(".Trash/" + owner)
	if err != nil {
		t.Fatal(err)
	}
	p := &Prepared{Volume: f.v, goos: "linux", deps: f.deps, root: root}
	return p, Entry{Raw: ".Trash", Pattern: ".Trash", Kind: "pasta", State: StateOK, Sub: ".Trash/" + owner, Owner: owner,
		Deletable: true, DefaultMarked: true, Evidence: true, ident: fi, top: top}
}

func TestPortaoDaLixeiraCompartilhadaRecalculaODono(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("uid Unix sem root")
	}
	own := strconv.Itoa(os.Getuid())
	other := strconv.Itoa(os.Getuid() + 7)
	run := func(t *testing.T, owner string, uid func() (int, bool)) (*volFix, ItemResult) {
		f := newVolFixture(t)
		check := f.sentinels(t)
		f.put(t, ".Trash/"+own+"/files/a", "a")
		f.put(t, ".Trash/"+other+"/files/b", "b")
		if uid != nil {
			f.deps.UID = uid
		}
		p, e := forged(t, f, owner)
		it := ItemResult{}
		if err := p.choiceGate(e); err != nil {
			skip(&it, LeftGate, err)
		} else {
			p.removeOwner(e, &it)
		}
		check()
		return f, it
	}
	for name, c := range map[string]struct {
		owner string
		uid   func() (int, bool)
	}{
		"de outro":        {other, nil},
		"sem uid":         {own, func() (int, bool) { return 0, false }},
		"rodando de root": {own, func() (int, bool) { return 0, true }},
	} {
		t.Run(name, func(t *testing.T) {
			f, it := run(t, c.owner, c.uid)
			if f.spy.calls.Load() != 0 || it.Reason != LeftGate {
				t.Errorf("calls=%d item=%+v", f.spy.calls.Load(), it)
			}
		})
	}
	t.Run("a própria sai e a de outro fica", func(t *testing.T) {
		f, it := run(t, own, nil)
		if it.Status != StatusDone || exists(f.path(".Trash/"+own)) || !exists(f.path(".Trash/"+other+"/files/b")) {
			t.Errorf("item=%+v", it)
		}
	})
}

// removeOwner é o que removeTop faz com a pasta de uma conta depois dos portões e da identidade (que no Linux pedem o lsblk).
func (p *Prepared) removeOwner(e Entry, it *ItemResult) {
	t := &tally{ctx: context.Background(), deps: p.deps, touched: &p.touched, anyRemoved: &p.removed, maxDepth: p.lim.depth()}
	p.removeOwnerDir(e, it, t)
	t.finish(it)
}

// No primeiro nível o apagar só desce no nome provado.
func TestApagarLixeiraCompartilhadaSoDesceNaPastaProvada(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, ".Trash/1000/files/a", "a")
	f.put(t, ".Trash/1001/files/b", "b")
	f.put(t, ".Trash/novo.txt", "n")
	root, err := os.OpenRoot(f.path(".Trash"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	var touched, removed bool
	tl := &tally{ctx: context.Background(), deps: f.deps, touched: &touched, anyRemoved: &removed, maxDepth: 64, only: map[string]bool{"1000": true}, onlyDirs: true}
	tl.empty(root, "", 0)
	if exists(f.path(".Trash/1000")) || !exists(f.path(".Trash/1001/files/b")) || !exists(f.path(".Trash/novo.txt")) || len(tl.left) != 0 {
		t.Errorf("left=%+v", tl.left)
	}
}

// brokenTree entrega a pasta do próprio usuário e falha no meio da listagem.
type brokenTree struct{ Tree }

func (b brokenTree) ReadDir(name string, fn func(fs.DirEntry) bool) error {
	if err := b.Tree.ReadDir(name, fn); err != nil {
		return err
	}
	return fs.ErrPermission
}

// Pasta compartilhada que falha no meio da listagem não é dividida: fica inteira, sem nada apagável.
func TestLixeiraCompartilhadaComErroDeListagemNaoEApagavel(t *testing.T) {
	tr := brokenTree{FromFS(mapFS(".Trash/1000/files/a"))}
	rs, err := ScanRoot(context.Background(), tr, Options{GOOS: "linux", UID: 1000, UIDKnown: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range rs.Entries {
		if e.Deletable || e.DefaultMarked {
			t.Errorf("%+v", e)
		}
	}
}

// Pasta de outra conta que nem abre continua dizendo de quem é, sem travar a própria.
func TestPastaDeOutraContaSemLeituraNaoTravaAPropria(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("permissão Unix sem root")
	}
	f := newVolFixture(t)
	own, other := strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getuid()+7)
	f.put(t, ".Trash/"+own+"/files/a", "a")
	f.put(t, ".Trash/"+other+"/files/b", "b")
	_ = os.Chmod(f.path(".Trash/"+other), 0o000)
	t.Cleanup(func() { _ = os.Chmod(f.path(".Trash/"+other), 0o700) })
	es := scan(t, realRoot(t, f.dir), Options{GOOS: "linux", UID: os.Getuid(), UIDKnown: true})
	if got, want := marks(es), ".Trash/"+own+":M .Trash/"+other+":-"; got != want {
		t.Errorf("got %s quer %s", got, want)
	}
	lines, blocking := Blocked(VolumeReport{Volume: Volume{Eligible: true}, Entries: es}, diagfmt.PT)
	if blocking || !strings.Contains(strings.Join(lines, "\n"), ".Trash/"+other) {
		t.Errorf("blocking=%v lines=%v", blocking, lines)
	}
}

// A pasta que aparece entre a prova e a leitura dos nomes não é apagada: o apagar só desce na pasta provada.
func TestPastaQueSurgeEntreAProvaEALeituraFica(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid Unix")
	}
	f := newVolFixture(t)
	own := strconv.Itoa(os.Getuid())
	other := strconv.Itoa(os.Getuid() + 7)
	f.put(t, ".Trash/"+own+"/files/a", "a")
	called := false
	f.deps.afterProof = func() { called = true; f.put(t, ".Trash/"+other+"/files/b", "b") }
	p, e := forged(t, f, own)
	var it ItemResult
	p.removeOwner(e, &it)
	if !called || !exists(f.path(".Trash/"+other+"/files/b")) || exists(f.path(".Trash/"+own)) {
		t.Errorf("chamado=%v item=%+v", called, it)
	}
}
