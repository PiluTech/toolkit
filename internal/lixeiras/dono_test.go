package lixeiras

import (
	"context"
	"io/fs"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

const (
	sidMe    = "S-1-5-21-1-2-3-1001"
	sidOther = "S-1-5-21-1-2-3-1002"
	sidEntra = "S-1-12-1-11-22-33-44"
)

// marks resume a leitura: nome do item + M (vem marcado), E (só por escolha) ou - (não dá para apagar).
func marks(es []Entry) string {
	var out []string
	for _, e := range es {
		n := e.Raw
		if e.Sub != "" {
			n = e.Sub
		}
		switch {
		case e.DefaultMarked:
			n += ":M"
		case e.Explicit:
			n += ":E"
		default:
			n += ":-"
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func TestSoALixeiraDaContaAtualVemMarcada(t *testing.T) {
	mac := Options{GOOS: "darwin", UID: 501, UIDKnown: true, Fold: true}
	lin := Options{GOOS: "linux", UID: 1000, UIDKnown: true}
	win := Options{GOOS: "windows", SID: sidMe, Fold: true}
	cases := []struct {
		name string
		fs   fstest.MapFS
		o    Options
		want string
	}{
		{"mac só a própria", mapFS(".Trashes/501/a"), mac, ".Trashes/501:M"},
		{"mac só a de outro", mapFS(".Trashes/502/a"), mac, ".Trashes/502:E"},
		{"mac as duas", mapFS(".Trashes/501/a", ".Trashes/502/b"), mac, ".Trashes/501:M .Trashes/502:E"},
		{"linux as duas", mapFS(".Trash/1000/files/a", ".Trash/1001/files/b"), lin, ".Trash/1000:M .Trash/1001:E"},
		{"linux .Trash-uid", mapFS(".Trash-1000/files/a", ".Trash-1001/files/b"), lin, ".Trash-1000:M .Trash-1001:E"},
		{"windows vários SIDs", mapFS("$RECYCLE.BIN/"+sidMe+"/$Rabc123", "$RECYCLE.BIN/"+sidOther+"/$Rabc123", "$RECYCLE.BIN/"+sidEntra+"/$Rabc123"), win,
			"$RECYCLE.BIN/" + sidEntra + ":E $RECYCLE.BIN/" + sidMe + ":M $RECYCLE.BIN/" + sidOther + ":E"},
		{"windows RECYCLER", mapFS("RECYCLER/"+sidMe+"/a", "RECYCLER/"+sidOther+"/a"), win, "RECYCLER/" + sidMe + ":M RECYCLER/" + sidOther + ":E"},
		{"windows conta Entra", mapFS("$RECYCLE.BIN/" + sidEntra + "/$Rabc123"), Options{GOOS: "windows", SID: sidEntra, Fold: true}, "$RECYCLE.BIN/" + sidEntra + ":M"},
		{"windows sem SID", mapFS("$RECYCLE.BIN/" + sidMe + "/$Rabc123"), Options{GOOS: "windows", Fold: true}, "$RECYCLE.BIN/" + sidMe + ":E"},
		{"windows SYSTEM", mapFS("$RECYCLE.BIN/S-1-5-18/$Rabc123"), Options{GOOS: "windows", SID: "S-1-5-18", Fold: true}, "$RECYCLE.BIN/S-1-5-18:E"},
		{"RECYCLED não tem dono", mapFS("RECYCLED/INFO2"), win, "RECYCLED:E"},
		{"outro sistema no mac", mapFS(".Trash-501/files/a", ".Trash/501/files/a", "$RECYCLE.BIN/"+sidMe+"/$Rabc123"), mac,
			"$RECYCLE.BIN/" + sidMe + ":E .Trash-501:E .Trash/501:E"},
		{"outro sistema no windows", mapFS(".Trashes/501/a", ".Trash-1000/files/a"), win, ".Trash-1000:E .Trashes/501:E"},
		{"outro sistema no linux", mapFS(".Trashes/1000/a"), lin, ".Trashes/1000:E"},
		{"root no mac", mapFS(".Trashes/0/a", ".Trashes/501/b"), Options{GOOS: "darwin", UIDKnown: true, Fold: true}, ".Trashes/0:E .Trashes/501:E"},
		{"root no linux", mapFS(".Trash/0/files/a", ".Trash-0/files/a"), Options{GOOS: "linux", UIDKnown: true}, ".Trash-0:E .Trash/0:E"},
		{"uid desconhecido", mapFS(".Trashes/501/a"), Options{GOOS: "darwin", Fold: true}, ".Trashes/501:E"},
		{"soltos do sistema não travam", mapFS(".Trashes/501/a", ".Trashes/.DS_Store", ".Trashes/._501", ".Trashes/desktop.ini"), mac, ".Trashes/501:M"},
		{"desconhecido não trava a própria", mapFS(".Trash/1000/files/a", ".Trash/nota.txt", ".Trash/joao/x"), lin, ".Trash/1000:M"},
		{"só desconhecido é recusado", mapFS(".Trash/joao/files/a"), lin, ".Trash:-"},
		{"link no lugar da subpasta", fstest.MapFS{".Trashes/501": {Mode: fs.ModeSymlink}, ".Trashes/502/a": file(1)}, mac, ".Trashes/502:E"},
		{"só link é recusado", fstest.MapFS{".Trashes/501": {Mode: fs.ModeSymlink}}, mac, ".Trashes:-"},
		{"lixeira vazia do próprio sistema", fstest.MapFS{".Trashes": {Mode: fs.ModeDir | 0o755}}, mac, ".Trashes:M"},
		{"lixeira vazia vista como root", fstest.MapFS{".Trashes": {Mode: fs.ModeDir | 0o755}}, Options{GOOS: "darwin", UIDKnown: true, Fold: true}, ".Trashes:E"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := marks(scan(t, c.fs, c.o)); got != c.want {
				t.Errorf("\n got %s\nquer %s", got, c.want)
			}
		})
	}
}

func TestItemDeOutraContaTemTamanhoEId(t *testing.T) {
	es := scan(t, mapFS(".Trashes/501/a", ".Trashes/502/b", ".Trashes/502/c"), Options{GOOS: "darwin", UID: 501, UIDKnown: true, Fold: true})
	if len(es) != 2 || es[1].Owner != "502" || es[1].Items != 2 || es[1].Bytes != 2 {
		t.Fatalf("%+v", es)
	}
	if !Markable(es[1]) || len(Select(es, nil, nil)) != 1 {
		t.Errorf("marcável só por escolha: %+v", es[1])
	}
	note := EntryNote(es[1], diagfmt.PT)
	if !strings.Contains(note, "502") || !strings.Contains(note, "outra conta ou computador") {
		t.Errorf("nota = %q", note)
	}
}

// ownFix planta .Trashes/<eu> e .Trashes/<outro> num volume de teste.
func ownFix(t *testing.T) (f *volFix, own, other string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("uid Unix sem root")
	}
	f = newVolFixture(t)
	own, other = strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getuid()+7)
	f.put(t, ".Trashes/"+own+"/a", "a")
	f.put(t, ".Trashes/"+other+"/b", "bb")
	return f, own, other
}

func keysOf(t *testing.T, _ *volFix, subs ...string) map[string]bool {
	t.Helper()
	m := map[string]bool{}
	for _, s := range subs {
		top, _, _ := strings.Cut(s, "/")
		m[EntryKey(Entry{Raw: top, Sub: s})] = true
	}
	return m
}

func (f *volFix) prepareChosen(t *testing.T, chosen map[string]bool) *Prepared {
	t.Helper()
	p, err := Prepare(context.Background(), "darwin", f.deps, f.v, Limits{}, nil, chosen)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	t.Cleanup(p.Close)
	return p
}

func TestApagarSoAPropriaDeixaADeOutroEAPastaDeCima(t *testing.T) {
	f, own, other := ownFix(t)
	check := f.sentinels(t)
	f.put(t, ".Trashes/.DS_Store", "ds")
	res := f.prepareChosen(t, nil).Execute(context.Background())
	if !res.OK() || res.RemovedItems != 1 {
		t.Fatalf("res = %+v", res)
	}
	if exists(f.path(".Trashes/"+own)) || !exists(f.path(".Trashes/"+other+"/b")) || !exists(f.path(".Trashes/.DS_Store")) {
		t.Error("saiu o que não devia, ou ficou o que era para sair")
	}
	check()
}

// Dois donos escolhidos na mesma pasta: apagar o primeiro muda o ModTime de cima e o segundo tem de sair do mesmo jeito.
func TestApagarAsDuasComEscolhaTiraAPastaDeCima(t *testing.T) {
	f, _, other := ownFix(t)
	p := f.prepareChosen(t, keysOf(t, f, ".Trashes/"+other))
	res := p.Execute(context.Background())
	if len(p.Items()) != 2 || !res.OK() || res.RemovedItems != 2 || exists(f.path(".Trashes")) {
		t.Fatalf("itens=%d res=%+v", len(p.Items()), res)
	}
}

// Um want que aceita tudo não basta: o item de outro precisa estar na escolha.
func TestItemDeOutroSemEscolhaNaoEntraNemPassaNoPortao(t *testing.T) {
	f, _, other := ownFix(t)
	p, err := PrepareBy(context.Background(), "darwin", f.deps, f.v, Limits{}, func(Entry) bool { return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, e := range p.Items() {
		if e.Explicit {
			t.Errorf("entrou sem escolha: %+v", e)
		}
	}
	// forjado no plano: o portão recusa
	all := f.prepareChosen(t, keysOf(t, f, ".Trashes/"+other))
	all.chosen = nil
	res := all.Execute(context.Background())
	if !exists(f.path(".Trashes/" + other + "/b")) {
		t.Fatalf("apagou a de outro sem escolha: %+v", res)
	}
	// e quem passa a rodar como outra conta (ou root) não leva o que vinha marcado
	f.put(t, ".Trashes/"+strconv.Itoa(os.Getuid())+"/a", "a")
	mine := f.prepareChosen(t, nil)
	mine.deps.UID = func() (int, bool) { return 0, true }
	before := f.spy.calls.Load()
	if res := mine.Execute(context.Background()); f.spy.calls.Load() != before || res.OK() {
		t.Errorf("como root: %+v", res)
	}
}

func TestDonoTrocadoEntreAVarreduraEOApagarFica(t *testing.T) {
	for name, swap := range map[string]func(t *testing.T, f *volFix, own string){
		"outra pasta no lugar": func(t *testing.T, f *volFix, own string) {
			must(t, os.Rename(f.path(".Trashes/"+own), f.path("keep/antiga")))
			f.put(t, ".Trashes/"+own+"/de-outra-pessoa", "z")
		},
		"link no lugar": func(t *testing.T, f *volFix, own string) {
			must(t, os.Rename(f.path(".Trashes/"+own), f.path("keep/antiga")))
			must(t, os.Symlink(f.path("Fotos"), f.path(".Trashes/"+own)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, own, _ := ownFix(t)
			check := f.sentinels(t)
			p := f.prepareChosen(t, nil)
			swap(t, f, own)
			res := p.Execute(context.Background())
			if res.OK() || f.spy.calls.Load() != 0 {
				t.Errorf("res = %+v", res)
			}
			check()
		})
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestPlanoMostraDeNovoQuandoOsDonosMudam(t *testing.T) {
	f, _, _ := ownFix(t)
	p := f.prepareChosen(t, nil)
	f.put(t, ".Trashes/4242/c", "c")
	changed, err := p.Rescan(context.Background())
	if err != nil || !changed {
		t.Errorf("changed=%v err=%v", changed, err)
	}
}

func TestPlanoDizQuantasSaoDeOutraContaEDeQueId(t *testing.T) {
	f, _, other := ownFix(t)
	p := f.prepareChosen(t, keysOf(t, f, ".Trashes/"+other))
	for l, want := range map[diagfmt.Lang]string{diagfmt.PT: "1 de outras contas ou computadores (id " + other + ")", diagfmt.EN: "1 from other accounts or computers (id " + other + ")", diagfmt.ES: "1 de otras cuentas u ordenadores (id " + other + ")"} {
		if got := PlanText(p.Volume, p.Items(), l); !strings.Contains(got, want) {
			t.Errorf("%v: %s", l, got)
		}
	}
}

// Pasta compartilhada vazia não guarda nada de ninguém e vem marcada; o portão usa a MESMA condição da leitura (sem conta
// conhecida, recusa). O aviso de contas diz que o número se repete.
func TestPortaoDaPastaVaziaESemContaConhecida(t *testing.T) {
	f := newVolFixture(t)
	if err := os.Mkdir(f.path(".Trashes"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := f.prepareChosen(t, nil)
	if len(p.Items()) != 1 {
		t.Fatalf("plano = %+v", p.Items())
	}
	p.deps.UID = func() (int, bool) { return -1, false }
	if res := p.Execute(context.Background()); res.OK() || f.spy.calls.Load() != 0 || !exists(f.path(".Trashes")) {
		t.Fatalf("sem conta conhecida: %+v", res)
	}
	for _, l := range []diagfmt.Lang{diagfmt.PT, diagfmt.EN, diagfmt.ES} {
		if s := noteText(NoteOwners, l); !strings.Contains(s, "501") || !strings.Contains(s, "1000") {
			t.Errorf("%v: %s", l, s)
		}
	}
}
