package lixeiras

import (
	"context"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

// A .Trash da raiz é dividida entre usuários (.Trash/<uid>): no Linux ela só é apagável quando tudo no primeiro nível é a
// pasta do próprio usuário.
var sharedCases = []struct {
	name string
	fs   fstest.MapFS
	why  string // "" = apagável
}{
	{"só o próprio uid", mapFS(".Trash/1000/files/a", ".Trash/1000/info/a"), ""},
	{"só outro uid", mapFS(".Trash/1001/files/b"), "outro-usuario"},
	{"os dois juntos", mapFS(".Trash/1000/files/a", ".Trash/1001/files/b"), "outro-usuario"},
	{"uid com zero à esquerda", mapFS(".Trash/1000/files/a", ".Trash/01000/files/b"), "outro-usuario"},
	{"nome que não é número", mapFS(".Trash/1000/files/a", ".Trash/joao/files/b"), "nao-provado"},
	{"arquivo solto", mapFS(".Trash/1000/files/a", ".Trash/nota.txt"), "nao-provado"},
	{"arquivo com o nome do uid", mapFS(".Trash/1000"), "nao-provado"},
	{"link no lugar da pasta do uid", fstest.MapFS{".Trash/1000": {Data: []byte("x"), Mode: fs.ModeSymlink}}, "nao-provado"},
}

func TestLinuxTrashCompartilhadaSoApagavelSeForTudoDoUsuario(t *testing.T) {
	for _, c := range sharedCases {
		t.Run(c.name, func(t *testing.T) {
			e := byName(scan(t, c.fs, Options{GOOS: "linux", UID: 1000, UIDKnown: true}), ".Trash")
			if e == nil {
				t.Fatal("a .Trash tem de aparecer")
			}
			if c.why == "" {
				if !e.Deletable || !e.DefaultMarked {
					t.Fatalf("só do próprio uid: apagável e marcada: %+v", e)
				}
				return
			}
			if e.Deletable || e.DefaultMarked || e.Why != c.why {
				t.Errorf("Deletable=%v Marked=%v Why=%q, quer recusa %q", e.Deletable, e.DefaultMarked, e.Why, c.why)
			}
		})
	}
}

func TestLinuxTrashCompartilhadaSemUIDOuSemLeituraRecusa(t *testing.T) {
	m := mapFS(".Trash/1000/files/a")
	if e := byName(scan(t, m, Options{GOOS: "linux"}), ".Trash"); e == nil || e.Deletable || e.DefaultMarked {
		t.Errorf("sem uid conhecido: %+v", e)
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("permissão Unix sem root")
	}
	f := newVolFixture(t)
	uid := strconv.Itoa(os.Getuid())
	f.put(t, ".Trash/"+uid+"/files/a", "a")
	_ = os.Chmod(f.path(".Trash/"+uid), 0o000)
	t.Cleanup(func() { _ = os.Chmod(f.path(".Trash/"+uid), 0o700) })
	es := scan(t, realRoot(t, f.dir), Options{GOOS: "linux", UID: os.Getuid(), UIDKnown: true})
	if e := byName(es, ".Trash"); e == nil || e.Deletable || e.DefaultMarked {
		t.Errorf("erro de leitura: %+v", e)
	}
}

// forged monta a entrada como se uma leitura a tivesse dado por apagável: o portão antes de apagar tem de provar de novo no
// disco, sem confiar nela.
func forged(t *testing.T, f *volFix) (*Prepared, Entry) {
	t.Helper()
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	fi, err := root.Lstat(".Trash")
	if err != nil {
		t.Fatal(err)
	}
	p := &Prepared{Volume: f.v, goos: "linux", deps: f.deps, root: root}
	return p, Entry{Raw: ".Trash", Pattern: ".Trash", Kind: "pasta", State: StateOK, Deletable: true, Evidence: true, ident: fi}
}

func TestPortaoDaTrashCompartilhadaProvaDeNovo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid Unix")
	}
	own := strconv.Itoa(os.Getuid())
	other := strconv.Itoa(os.Getuid() + 7)
	cases := map[string]func(t *testing.T, f *volFix){
		"só outro uid": func(t *testing.T, f *volFix) { f.put(t, ".Trash/"+other+"/files/b", "b") },
		"os dois juntos": func(t *testing.T, f *volFix) {
			f.put(t, ".Trash/"+own+"/files/a", "a")
			f.put(t, ".Trash/"+other+"/files/b", "b")
		},
		"nome que não é número": func(t *testing.T, f *volFix) { f.put(t, ".Trash/joao/files/b", "b") },
		"arquivo solto":         func(t *testing.T, f *volFix) { f.put(t, ".Trash/nota.txt", "n") },
		"link no lugar da pasta do uid": func(t *testing.T, f *volFix) {
			if err := os.MkdirAll(f.path(".Trash"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.path("Fotos"), f.path(".Trash/"+own)); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newVolFixture(t)
			check := f.sentinels(t)
			setup(t, f)
			p, e := forged(t, f)
			var it ItemResult
			p.removeTop2(e, &it)
			if f.spy.calls.Load() != 0 || it.Status != StatusSkipped || it.Reason != LeftGate {
				t.Errorf("calls=%d item=%+v", f.spy.calls.Load(), it)
			}
			check()
		})
	}
	t.Run("só o próprio uid sai", func(t *testing.T) {
		f := newVolFixture(t)
		check := f.sentinels(t)
		f.put(t, ".Trash/"+own+"/files/a", "a")
		p, e := forged(t, f)
		var it ItemResult
		p.removeTop2(e, &it)
		if it.Status != StatusDone || exists(f.path(".Trash")) {
			t.Errorf("item=%+v", it)
		}
		check()
	})
}

// removeTop2 é o que removeTop faz depois dos portões e da identidade (que no Linux pedem o lsblk).
func (p *Prepared) removeTop2(e Entry, it *ItemResult) {
	t := &tally{ctx: context.Background(), deps: p.deps, touched: &p.touched, anyRemoved: &p.removed, maxDepth: p.lim.depth()}
	p.removeDirEntry(e, it, t)
	t.finish(it)
}

// Pasta de outro usuário que aparece DEPOIS da prova e antes de os nomes serem lidos: fica, e a .Trash também.
func TestApagarTrashCompartilhadaSoDesceNaPastaProvada(t *testing.T) {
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
	tl := &tally{ctx: context.Background(), deps: f.deps, touched: &touched, anyRemoved: &removed, maxDepth: 64, onlyTop: "1000"}
	tl.empty(root, "", 0)
	if exists(f.path(".Trash/1000")) || !exists(f.path(".Trash/1001/files/b")) || !exists(f.path(".Trash/novo.txt")) || len(tl.left) != 2 {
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

func TestProvaDaTrashCompartilhadaRecusaComErroDeListagem(t *testing.T) {
	tr := brokenTree{FromFS(mapFS(".Trash/1000/files/a"))}
	if why := sharedTrashRefusal(tr, ".Trash", 1000, true); why != WhyUnproven {
		t.Errorf("why = %q", why)
	}
}

func TestPortaoDaTrashCompartilhadaSemUIDNaoApaga(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid Unix")
	}
	f := newVolFixture(t)
	f.put(t, ".Trash/"+strconv.Itoa(os.Getuid())+"/files/a", "a")
	f.deps.UID = func() (int, bool) { return 0, false }
	p, e := forged(t, f)
	var it ItemResult
	p.removeTop2(e, &it)
	if f.spy.calls.Load() != 0 || it.Reason != LeftGate {
		t.Errorf("calls=%d item=%+v", f.spy.calls.Load(), it)
	}
}

// O motivo "de outro usuário" não é trocado por "não foi lida por inteiro" quando a pasta dele nem abre.
func TestMotivoDeOutroUsuarioSobreviveAPastaSemLeitura(t *testing.T) {
	for _, st := range []EntryState{StateOK, StateNoPerm, StateError} {
		e := Entry{Raw: ".Trash", Name: ".Trash", Category: CatTrash, State: st, Why: WhyOtherUser}
		want := whyText(WhyOtherUser, diagfmt.PT)
		if got := EntryNote(e, diagfmt.PT); got != want {
			t.Errorf("%s: EntryNote = %q", st, got)
		}
		lines, _ := Blocked(VolumeReport{Volume: Volume{Eligible: true}, Entries: []Entry{e}}, diagfmt.PT)
		if !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Errorf("%s: plano = %q", st, lines)
		}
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
	p, e := forged(t, f)
	var it ItemResult
	p.removeTop2(e, &it)
	if !called || !exists(f.path(".Trash/"+other+"/files/b")) || exists(f.path(".Trash/"+own)) {
		t.Errorf("chamado=%v item=%+v", called, it)
	}
}
