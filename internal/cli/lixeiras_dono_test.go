package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/diagfmt"

	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

// donoReport: um disco com a lixeira da conta atual (marcada) e a de outra conta (só por escolha).
func donoReport(withOwn bool) *lixeiras.Report {
	entry := func(id string, mine bool) lixeiras.Entry {
		return lixeiras.Entry{Raw: ".Trashes", Name: ".Trashes", Pattern: ".Trashes", Category: lixeiras.CatTrash, Origin: lixeiras.OriginMac, Sub: ".Trashes/" + id, Owner: id,
			DefaultMarked: mine, Explicit: !mine, Deletable: true, Kind: "pasta", State: lixeiras.StateOK, Items: 1, Bytes: 10}
	}
	es := []lixeiras.Entry{entry("502", false)}
	if withOwn {
		es = append([]lixeiras.Entry{entry("501", true)}, es...)
	}
	return &lixeiras.Report{OS: "darwin", Volumes: []lixeiras.VolumeReport{{Volume: lixeiras.Volume{Mount: "/Volumes/SSD", Label: "SSD", FS: "exfat", Mounted: true, Eligible: true}, Entries: es}}}
}

type donoRun struct {
	out, errOut string
	err         error
	prepares    int
	executed    int
	chosen      map[string]bool
}

func runDono(t *testing.T, rep *lixeiras.Report, args ...string) donoRun {
	t.Helper()
	var r donoRun
	deps, _ := lixDeps(t, rep, "")
	fp := &fakePrep{result: &lixeiras.Result{Volume: rep.Volumes[0].Volume, Items: []lixeiras.ItemResult{{Name: ".Trashes", Status: lixeiras.StatusDone}}}}
	deps.Lixeiras.Prepare = func(_ context.Context, _ string, _ lixeiras.Deps, _ lixeiras.Volume, _ lixeiras.Limits, incl, chosen map[string]bool) (LixPrepared, error) {
		r.prepares++
		r.chosen = chosen
		fp.items = lixeiras.Select(rep.Volumes[0].Entries, incl, chosen)
		return fp, nil
	}
	deps.Interactive = func() bool { return false }
	deps.Stdin = strings.NewReader("")
	r.out, r.errOut, r.err = runLimparCmd(t, deps, args...)
	r.executed = fp.executed
	return r
}

func TestLimparSimNuncaIncluiItemDeOutraConta(t *testing.T) {
	r := runDono(t, donoReport(true), "--volume", "/Volumes/SSD", "--sim")
	if r.err != nil || r.executed != 1 || len(r.chosen) != 0 {
		t.Fatalf("%+v", r)
	}
	plan, rest, ok := strings.Cut(r.out, "Ficam fora")
	if !ok || strings.Contains(plan, ".Trashes/502") || !strings.Contains(rest, "--outra-conta .Trashes/502") {
		t.Errorf("saída:\n%s", r.out)
	}
}

func TestLimparOutraContaIncluiSoOItemNomeado(t *testing.T) {
	rep := donoReport(true)
	r := runDono(t, rep, "--volume", "/Volumes/SSD", "--sim", "--outra-conta", ".Trashes/502")
	if r.err != nil || r.executed != 1 || len(r.chosen) != 1 || !r.chosen[lixeiras.EntryKey(rep.Volumes[0].Entries[1])] {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.out, "1 de outras contas ou computadores (id 502)") || strings.Contains(r.out, "Ficam fora") {
		t.Errorf("saída:\n%s", r.out)
	}
}

func TestLimparOutraContaDesconhecidaNaoApagaNada(t *testing.T) {
	for _, n := range []string{".Trashes/999", ".Trashes", "Fotos", ".trashes/502/x"} {
		r := runDono(t, donoReport(true), "--volume", "/Volumes/SSD", "--sim", "--outra-conta", n)
		if r.err == nil || r.prepares != 0 || r.executed != 0 || !strings.Contains(r.err.Error(), "--outra-conta") {
			t.Errorf("%q: %+v", n, r)
		}
	}
}

func TestLimparSoItensDeOutraContaNaoApagaEDizComoEscolher(t *testing.T) {
	r := runDono(t, donoReport(false), "--volume", "/Volumes/SSD", "--sim")
	if r.err != nil || r.prepares != 0 || !strings.Contains(r.out, "--outra-conta .Trashes/502") || !strings.Contains(r.out, "Nada marcado") {
		t.Errorf("%+v", r)
	}
}

func TestLimparIncluirDeLixeiraApontaAOpcaoCerta(t *testing.T) {
	r := runDono(t, donoReport(true), "--dry-run", "--incluir", ".Trashes")
	if r.err == nil || !strings.Contains(r.err.Error(), "--outra-conta") {
		t.Errorf("%+v", r)
	}
}

func TestLixBackendItemDeOutraContaSoVaiNaEscolhaExplicita(t *testing.T) {
	rep := donoReport(true)
	deps, _ := lixDeps(t, rep, "")
	var got []map[string]bool
	deps.Lixeiras.PrepareBy = func(_ context.Context, _ string, _ lixeiras.Deps, _ lixeiras.Volume, _ lixeiras.Limits, _ func(lixeiras.Entry) bool, chosen map[string]bool) (LixPrepared, error) {
		got = append(got, chosen)
		return &fakePrep{result: &lixeiras.Result{}}, nil
	}
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	info, err := be.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	es := info.Volumes[0].Entries
	if es[1].Name != ".Trashes/502" || !es[1].Explicit || es[1].Marked || !es[1].Markable || !strings.Contains(es[1].Note, "502") {
		t.Fatalf("entrada = %+v", es[1])
	}
	mine, other := es[0].ID, es[1].ID
	p, err := be.Plan(info.Read, "/Volumes/SSD", []string{mine}, nil)
	if err != nil || p.Others != "" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := be.Plan(info.Read, "/Volumes/SSD", []string{mine, other}, nil); !errors.Is(err, tui.ErrLixStale) {
		t.Fatalf("item de outra conta sem marca da pessoa: %v", err)
	}
	p, err = be.Plan(info.Read, "/Volumes/SSD", []string{mine, other}, []string{other})
	if err != nil || !strings.Contains(p.Others, "502") {
		t.Fatalf("%+v %v", p, err)
	}
	_, _ = be.Execute(context.Background(), p.ID)
	if len(got) != 1 || len(got[0]) != 1 || !got[0][other] {
		t.Errorf("chosen = %v", got)
	}
}

// Sem aspas o PowerShell expande $RECYCLE para vazio; o cmd não tira aspas simples, então a opção as aceita.
func TestLimparNomeComCifraoVaiEntreAspas(t *testing.T) {
	e := lixeiras.Entry{Raw: "$RECYCLE.BIN", Name: "$RECYCLE.BIN", Pattern: "$RECYCLE.BIN", Category: lixeiras.CatTrash, Sub: "$RECYCLE.BIN/S-1-5-21-9", Owner: "S-1-5-21-9",
		Explicit: true, Deletable: true, Kind: "pasta", State: lixeiras.StateOK, Items: 1}
	for _, goos := range []string{"windows", "darwin", "linux"} {
		var b strings.Builder
		printLeftOut(&b, goos, lixeiras.Volume{Mount: "E:"}, []lixeiras.Entry{e}, diagfmt.PT)
		if !strings.Contains(b.String(), "--outra-conta '$RECYCLE.BIN/S-1-5-21-9'") {
			t.Errorf("%s:\n%s", goos, b.String())
		}
	}
	chosen, err := chooseOthers([]lixeiras.Entry{e}, []string{"'$RECYCLE.BIN/S-1-5-21-9'"}, diagfmt.PT)
	if err != nil || !chosen[lixeiras.EntryKey(e)] {
		t.Errorf("%v %v", chosen, err)
	}
}
