package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

var lixTheme = tui.Theme{Mono: true, NoMotion: true}

// lixTUIDeps prepara o Deps da aba: leitura sintética e um Prepare falso (o apagar de verdade só roda sobre volumes que o
// próprio teste cria; veja internal/lixeiras/tui_real_darwin_test.go).
func lixTUIDeps(t *testing.T, lang string) (Deps, *fakePrep, *[]func(lixeiras.Entry) bool) {
	t.Helper()
	deps, _ := lixDeps(t, lixReport(), lang)
	fp := &fakePrep{items: []lixeiras.Entry{lixReport().Volumes[0].Entries[0]}}
	fp.result = &lixeiras.Result{Volume: lixReport().Volumes[0].Volume, Items: []lixeiras.ItemResult{{Name: "$RECYCLE.BIN", Status: lixeiras.StatusDone, RemovedItems: 3, RemovedBytes: 1010}},
		RemovedItems: 3, RemovedBytes: 1010, FreeBefore: 1_000_000_000, FreeAfter: 3_000_000_000, Measured: true}
	var wants []func(lixeiras.Entry) bool
	deps.Lixeiras.PrepareBy = func(_ context.Context, _ string, _ lixeiras.Deps, _ lixeiras.Volume, _ lixeiras.Limits, want func(lixeiras.Entry) bool, _ map[string]bool) (LixPrepared, error) {
		wants = append(wants, want)
		return fp, nil
	}
	deps.Lixeiras.Signals = func(parent context.Context) (context.Context, func()) { return context.WithCancel(parent) }
	return deps, fp, &wants
}

func TestLixBackendLoadMapeiaVolumesEntradasETokens(t *testing.T) {
	deps, _, _ := lixTUIDeps(t, "")
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	info, err := be.Load(context.Background())
	if err != nil || len(info.Volumes) != 2 {
		t.Fatalf("Load: %+v %v", info, err)
	}
	ssd, sys := info.Volumes[0], info.Volumes[1]
	if !ssd.Eligible || !ssd.TokenOK || ssd.Token != "/Volumes/SSD" { // o rótulo tem controle: vale o ponto de montagem
		t.Errorf("token: %+v", ssd)
	}
	if strings.ContainsAny(ssd.Name, "\x1b\u202e\a") {
		t.Errorf("nome do volume sem limpar: %q", ssd.Name)
	}
	if sys.Eligible || sys.Refusal == "" || len(sys.Entries) != 0 {
		t.Errorf("o recusado vem com motivo e sem pastas: %+v", sys)
	}
	var marks []string
	for _, e := range ssd.Entries {
		marks = append(marks, e.Name+":"+map[bool]string{true: "M", false: "-"}[e.Marked]+map[bool]string{true: "k", false: "x"}[e.Markable])
	}
	if got := strings.Join(marks, " "); got != "$RECYCLE.BIN:Mk .DS_Store:-k System Volume Information:-x" {
		t.Errorf("marcas = %s", got)
	}
	if ssd.Entries[2].Note == "" || len(ssd.Notes) == 0 {
		t.Errorf("o só-mostrar tem motivo e a permissão do Mac vira nota: %+v", ssd)
	}
}

func lixPlanFor(t *testing.T, be *lixBackend, ids ...string) tui.LixPlan {
	t.Helper()
	if _, err := be.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, err := be.Plan(be.read, "/Volumes/SSD", ids, nil)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	return p
}

func TestLixBackendPlanEExecuteUsamPrepareByComAEscolhaDaTela(t *testing.T) {
	deps, fp, wants := lixTUIDeps(t, "")
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
	if !strings.Contains(p.Text, "Não há como desfazer.") || !strings.Contains(p.Text, "$RECYCLE.BIN") || strings.Contains(p.Text, ".DS_Store") || p.Token != "/Volumes/SSD" {
		t.Fatalf("plano: %+v", p)
	}
	ex, err := be.Execute(context.Background(), p.ID)
	if err != nil || ex.Result == nil || ex.Changed != nil || fp.executed != 1 || !fp.closed {
		t.Fatalf("Execute: %+v %v executed=%d closed=%v", ex, err, fp.executed, fp.closed)
	}
	r := ex.Result
	if r.Kind != tui.ResultOK || !strings.Contains(r.Title, "Apagado: 3 itens") || !strings.Contains(strings.Join(r.Lines, "\n"), "Espaço livre medido: 1 GB → 3 GB") || !strings.Contains(r.Text, "apagado por inteiro") {
		t.Errorf("resultado: %+v", r)
	}
	// a escolha da tela chega ao pacote: só a entrada marcada
	want := (*wants)[0]
	rep := lixReport().Volumes[0].Entries
	if !want(rep[0]) || want(rep[1]) || want(rep[2]) {
		t.Error("PrepareBy recebeu uma escolha diferente da da tela")
	}
	// plano de uso único
	if _, err := be.Execute(context.Background(), p.ID); !errors.Is(err, tui.ErrLixNoPlan) {
		t.Errorf("plano reusado: %v", err)
	}
}

func TestLixBackendPlanoMudouMostraDeNovoAteTresVezes(t *testing.T) {
	deps, fp, _ := lixTUIDeps(t, "")
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
	grown := lixReport().Volumes[0].Entries[0]
	grown.Items, grown.Bytes = 500, 5_000_000
	fp.items = []lixeiras.Entry{grown}
	ex, err := be.Execute(context.Background(), p.ID)
	if err != nil || ex.Changed == nil || ex.Result != nil || fp.executed != 0 {
		t.Fatalf("o plano cresceu: tem de mostrar de novo e não apagar: %+v %v executed=%d", ex, err, fp.executed)
	}
	if !strings.Contains(ex.Changed.Text, "500 itens") || ex.Changed.ID == p.ID {
		t.Errorf("plano novo: %+v", ex.Changed)
	}
	// confirmado o plano NOVO (agora igual ao que está no disco), apaga
	ex, err = be.Execute(context.Background(), ex.Changed.ID)
	if err != nil || ex.Result == nil || fp.executed != 1 {
		t.Fatalf("segunda rodada: %+v %v", ex, err)
	}
	// o plano que não para de mudar: depois de 3 rodadas, recusa sem apagar
	p = lixPlanFor(t, be, lixeiras.EntryKey(grown))
	fp.executed = 0
	for round := 0; round < 5; round++ {
		g := grown
		g.Items = 1000 << round
		fp.items = []lixeiras.Entry{g}
		ex, err = be.Execute(context.Background(), p.ID)
		if err != nil {
			break
		}
		if ex.Changed == nil {
			t.Fatalf("rodada %d: devia mostrar de novo: %+v", round, ex)
		}
		p = *ex.Changed
	}
	if err == nil || fp.executed != 0 || !strings.Contains(err.Error(), "mudou várias vezes") {
		t.Errorf("depois de 3 rodadas tem de recusar: err=%v executed=%d", err, fp.executed)
	}
}

func TestLixBackendDiscoQueSaiViraErrLixGone(t *testing.T) {
	deps, _, _ := lixTUIDeps(t, "")
	deps.Lixeiras.PrepareBy = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, func(lixeiras.Entry) bool, map[string]bool) (LixPrepared, error) {
		return nil, lixeiras.ErrGone
	}
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
	if _, err := be.Execute(context.Background(), p.ID); !errors.Is(err, tui.ErrLixGone) {
		t.Errorf("identidade perdida: %v", err)
	}
	if _, err := be.Plan(be.read, "/Volumes/OUTRO", nil, nil); !errors.Is(err, tui.ErrLixGone) {
		t.Errorf("disco que não está na leitura: %v", err)
	}
}

func TestLixBackendInterrompidoEParcial(t *testing.T) {
	deps, fp, _ := lixTUIDeps(t, "en")
	fp.result = &lixeiras.Result{Volume: lixReport().Volumes[0].Volume, Interrupted: true, RemovedItems: 1, RemovedBytes: 5,
		Items: []lixeiras.ItemResult{{Name: "$RECYCLE.BIN", Status: lixeiras.StatusInterrupted, Reason: lixeiras.LeftInterrupted, RemovedItems: 1}}}
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
	ex, _ := be.Execute(context.Background(), p.ID)
	r := ex.Result
	if r.Kind != tui.ResultPartial || !strings.Contains(strings.Join(r.Lines, "\n"), "Interrupted") || !strings.Contains(strings.Join(r.Lines, "\n"), "Could not measure free space") {
		t.Errorf("parcial: %+v", r)
	}
}

// O disco que a pessoa vê, de ponta a ponta, pelo Model da TUI com o volume falso: ler, abrir, marcar, ver o plano, confirmar
// digitando o nome, apagar, ver o resultado, e a releitura. Nada em disco real.
func TestLixTUIPontaAPontaComVolumeFalso(t *testing.T) {
	deps, fp, _ := lixTUIDeps(t, "")
	tab := newLixeirasTab(context.Background(), deps, lixTheme)
	m := tui.NewWithAreas(tui.Options{Version: "v0", Mono: true, NoMotion: true}, []tui.AreaDef{{Key: "maquina", Title: "Máquina", Short: "Máq", Tabs: []tui.Tab{tab}}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	run := func(cmd tea.Cmd) {
		var walk func(c tea.Cmd)
		walk = func(c tea.Cmd) {
			if c == nil {
				return
			}
			switch msg := c().(type) {
			case nil:
			case tea.BatchMsg:
				for _, s := range msg {
					walk(s)
				}
			default:
				if strings.HasSuffix(strings.TrimPrefix(strings.TrimPrefix(typeName(msg), "*"), "tui."), "tickMsg") {
					return
				}
				_, next := m.Update(msg)
				walk(next)
			}
		}
		walk(cmd)
	}
	press := func(keys ...string) {
		for _, k := range keys {
			var msg tea.KeyPressMsg
			switch k {
			case "enter":
				msg = tea.KeyPressMsg{Code: tea.KeyEnter}
			case "down":
				msg = tea.KeyPressMsg{Code: tea.KeyDown}
			case "ctrl+u":
				msg = tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
			default:
				msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
			}
			_, cmd := m.Update(msg)
			run(cmd)
		}
	}
	view := func() string { return m.View().Content }
	run(tab.Init())
	if v := view(); !strings.Contains(v, "/Volumes/SSD") && !strings.Contains(v, "SSD") {
		t.Fatalf("discos:\n%s", v)
	}
	press("enter") // abre o SSD
	v := view()
	for _, want := range []string{"[x] $RECYCLE.BIN", "[ ] .DS_Store", "[-] System Volume Information"} {
		if !strings.Contains(v, want) {
			t.Fatalf("pastas sem %q:\n%s", want, v)
		}
	}
	press("p")
	if !strings.Contains(view(), "Não há como desfazer.") || fp.executed != 0 {
		t.Fatalf("plano:\n%s", view())
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	run(cmd)
	press("r")
	for _, k := range []string{"s", "y"} {
		press(k)
	}
	press("enter")
	if fp.executed != 0 {
		t.Fatal("s, y e Enter sem o nome não apagam")
	}
	press("ctrl+u") // s e y foram parar no campo, como texto
	for _, r := range "/Volumes/SSD" {
		press(string(r))
	}
	press("enter")
	if fp.executed != 1 {
		t.Fatalf("o nome certo + Enter devia apagar uma vez: %d\n%s", fp.executed, view())
	}
	if !strings.Contains(strings.ToLower(view()), "resultado do apagar") || !strings.Contains(view(), "apagado por inteiro") {
		t.Errorf("resultado:\n%s", view())
	}
}

func typeName(v any) string { return fmt.Sprintf("%T", v) }
