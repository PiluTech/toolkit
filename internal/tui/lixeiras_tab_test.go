package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

type fakeLix struct {
	mu       sync.Mutex
	info     LixInfo
	loadErr  error
	loads    int
	plan     LixPlan
	planErr  error
	plans    [][]string
	execs    []string
	execFn   func(ctx context.Context, id string) (LixExec, error)
	blockRun chan struct{} // se não nil, Execute espera (para testar o Ctrl+C durante o apagar)
}

func (f *fakeLix) Load(context.Context) (LixInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	return f.info, f.loadErr
}

func (f *fakeLix) Plan(_ string, ids []string) (LixPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plans = append(f.plans, ids)
	return f.plan, f.planErr
}

func (f *fakeLix) Execute(ctx context.Context, id string) (LixExec, error) {
	f.mu.Lock()
	f.execs = append(f.execs, id)
	fn, block := f.execFn, f.blockRun
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
		}
	}
	if fn != nil {
		return fn(ctx, id)
	}
	return LixExec{Result: &LixResult{Kind: ResultOK, Title: "Apagado: 3 itens · 1,0 KB", Lines: []string{"Espaço livre medido: 1,0 GB → 1,0 GB"}, Text: "Volume: SSD\n  [ok] $RECYCLE.BIN: apagado por inteiro\n"}}, nil
}

func (f *fakeLix) execCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.execs)
}

func lixSample() LixInfo {
	return LixInfo{OS: "darwin", Volumes: []LixVolume{
		{ID: "/Volumes/SSD", Name: "SSD (/Volumes/SSD)", Detail: "EXFAT · USB · disk5", Eligible: true, Token: "SSD", TokenOK: true,
			Notes: []string{"Nota do volume."},
			Entries: []LixEntry{
				{ID: "e1", Name: "$RECYCLE.BIN", Category: "lixeira", Origin: "Windows", Items: 12, Bytes: 340_000_000, Marked: true, Markable: true},
				{ID: "e2", Name: ".Trashes", Category: "lixeira", Origin: "macOS", Items: 3, Bytes: 5000, Marked: true, Markable: true},
				{ID: "e3", Name: ".DS_Store", Category: "resto de sistema", Origin: "macOS", Items: 1, Bytes: 6148, Markable: true},
				{ID: "e4", Name: "System Volume Information", Category: "só mostrar", Origin: "Windows", Items: 2, Bytes: 100, Note: "só mostrar: nunca é apagada"},
			}},
		{ID: "/", Name: "Macintosh HD (/)", Detail: "APFS", Refusal: "é o volume do sistema"},
	}}
}

func lixPlanSample() LixPlan {
	return LixPlan{ID: "plano-1", Text: "Volume: SSD (/Volumes/SSD)\n  Será apagado de vez:\n   - $RECYCLE.BIN\n  ! Não há como desfazer.\n", Entries: 2, Items: 15, Bytes: 340_005_000, Volume: "SSD (/Volumes/SSD)", Token: "SSD", TokenOK: true}
}

var lixTheme = Theme{Mono: true, NoMotion: true}

func lixRun(tab *LixTab, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch m := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range m {
			lixRun(tab, c)
		}
	case tickMsg:
	default:
		_, next := tab.Update(m)
		lixRun(tab, next)
	}
}

func newLix(t *testing.T, be LixBackend, lang diagfmt.Lang) *LixTab {
	t.Helper()
	tab := NewLixTab(context.Background(), be, lixTheme, lang)
	lixRun(tab, tab.Init())
	return tab
}

func lkeys(tab *LixTab, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "ctrl+u":
			msg = tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
		default:
			msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		}
		_, cmd := tab.Update(msg)
		lixRun(tab, cmd)
	}
}

func lixType(tab *LixTab, s string) {
	for _, r := range s {
		k := string(r)
		if r == ' ' {
			k = "space"
		}
		lkeys(tab, k)
	}
}

func lview(tab *LixTab, w, h int) string { return tab.View(w, h) }

func openSSD(t *testing.T, be *fakeLix, lang diagfmt.Lang) *LixTab {
	t.Helper()
	tab := newLix(t, be, lang)
	lkeys(tab, "enter")
	if tab.screen != lixEntries {
		t.Fatalf("o disco não abriu: %q", lview(tab, 100, 30))
	}
	return tab
}

func TestLixDiscosMostraCandidatosERecusadosComMotivo(t *testing.T) {
	be := &fakeLix{info: lixSample()}
	tab := newLix(t, be, diagfmt.PT)
	v := lview(tab, 100, 24)
	for _, want := range []string{"SSD (/Volumes/SSD)", "EXFAT · USB", "recusado: é o volume do sistema", "2 disco(s)"} {
		if !strings.Contains(v, want) {
			t.Errorf("tela de discos sem %q:\n%s", want, v)
		}
	}
	// o recusado não abre: aviso com o motivo, nunca vai para as pastas
	lkeys(tab, "down", "enter")
	if tab.screen != lixDisks || !strings.Contains(tab.Status(), "é o volume do sistema") {
		t.Errorf("disco recusado abriu ou não explicou: screen=%v status=%q", tab.screen, tab.Status())
	}
}

func TestLixPastasMarcamPadraoEMostrarNaoMarca(t *testing.T) {
	be := &fakeLix{info: lixSample()}
	tab := openSSD(t, be, diagfmt.PT)
	v := lview(tab, 110, 24)
	for _, want := range []string{"[x] $RECYCLE.BIN", "[x] .Trashes", "[ ] .DS_Store", "[-] System Volume Information", "marcados: 2", "Nota do volume."} {
		if !strings.Contains(v, want) {
			t.Errorf("sem %q:\n%s", want, v)
		}
	}
	// o que só é mostrado não marca: o espaço só avisa
	lkeys(tab, "down", "down", "down", "space")
	if strings.Contains(lview(tab, 110, 24), "[x] System") || !strings.Contains(tab.Status(), "Só para mostrar") {
		t.Errorf("o só-mostrar marcou ou não avisou: %q", tab.Status())
	}
	// espaço marca e desmarca; t marca tudo que dá; b volta às lixeiras
	lkeys(tab, "up", "space")
	if !strings.Contains(lview(tab, 110, 24), "[x] .DS_Store") {
		t.Error("espaço não marcou o resto de sistema")
	}
	lkeys(tab, "b")
	if v := lview(tab, 110, 24); !strings.Contains(v, "[ ] .DS_Store") || !strings.Contains(v, "[x] $RECYCLE.BIN") {
		t.Errorf("b devia marcar só as lixeiras:\n%s", v)
	}
	lkeys(tab, "t")
	if v := lview(tab, 110, 24); !strings.Contains(v, "[x] .DS_Store") || strings.Contains(v, "[x] System") {
		t.Errorf("t devia marcar tudo que dá, menos o só-mostrar:\n%s", v)
	}
	lkeys(tab, "space") // desmarca o .DS_Store de novo? (cursor em .DS_Store)
}

func TestLixPlanoSoLeituraNaoExecuta(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "p")
	v := lview(tab, 100, 24)
	if !tab.view || !strings.Contains(strings.ToLower(v), "plano (só leitura)") || !strings.Contains(v, "Não há como desfazer.") {
		t.Fatalf("plano:\n%s", v)
	}
	if be.execCount() != 0 || len(be.plans) != 1 || len(be.plans[0]) != 2 {
		t.Errorf("p só pede o plano das 2 marcadas: plans=%v execs=%d", be.plans, be.execCount())
	}
	lkeys(tab, "esc")
	if tab.view {
		t.Error("Esc devia voltar à lista")
	}
}

func TestLixNadaMarcadoNaoAbreConfirmacao(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "space", "down", "space") // desmarca as duas lixeiras
	lkeys(tab, "r")
	if tab.asking || len(be.plans) != 0 || !strings.Contains(tab.Status(), "Marque ao menos uma pasta") {
		t.Errorf("sem marcadas não há plano nem confirmação: asking=%v plans=%v status=%q", tab.asking, be.plans, tab.Status())
	}
}

// Nenhuma tecla única apaga: com a confirmação aberta, nenhuma tecla (nem s, y, n, Enter) chama Execute sem o nome digitado.
func TestLixNenhumaTeclaUnicaApaga(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	tab := openSSD(t, be, diagfmt.PT)
	keys := []string{"s", "S", "y", "Y", "n", "r", "p", "b", "t", "c", "d", "a", "x", "q", "j", "k", "1", "?", "enter", "space", "up", "down"}
	// 1) na lista
	for _, k := range keys {
		lkeys(tab, k)
		if tab.screen != lixEntries {
			lkeys(tab, "enter") // voltou à lista de discos por alguma tecla: reabre
		}
	}
	if be.execCount() != 0 {
		t.Fatalf("tecla na lista chamou Execute: %v", be.execs)
	}
	// 2) na confirmação, sem digitar o nome (as letras entram no campo, Enter só vale com o nome igual)
	tab = openSSD(t, &fakeLix{info: lixSample(), plan: lixPlanSample()}, diagfmt.PT)
	be = tab.be.(*fakeLix)
	lkeys(tab, "r")
	if !tab.asking {
		t.Fatalf("r devia abrir a confirmação: %q", tab.Status())
	}
	for _, k := range []string{"s", "y", "enter", "enter", "S", "enter", "esc"} {
		if k == "esc" {
			break
		}
		lkeys(tab, k)
	}
	if be.execCount() != 0 || !tab.asking {
		t.Fatalf("a confirmação apagou sem o nome: execs=%v asking=%v", be.execs, tab.asking)
	}
	// 3) nome errado + Enter
	lkeys(tab, "ctrl+u")
	lixType(tab, "ssd")
	lkeys(tab, "enter")
	lixType(tab, "SSD2")
	lkeys(tab, "ctrl+u")
	lixType(tab, "SSD ")
	lkeys(tab, "enter")
	if be.execCount() != 0 {
		t.Fatalf("nome errado apagou: %v", be.execs)
	}
	// 4) o nome certo + Enter apaga, uma vez, o plano mostrado
	lkeys(tab, "ctrl+u")
	lixType(tab, "SSD")
	lkeys(tab, "enter")
	if be.execCount() != 1 || be.execs[0] != "plano-1" {
		t.Fatalf("nome certo devia apagar o plano mostrado: %v", be.execs)
	}
	if tab.asking || tab.busy != lixIdle || !tab.view {
		t.Errorf("depois do apagar: asking=%v busy=%v view=%v", tab.asking, tab.busy, tab.view)
	}
	v := lview(tab, 100, 24)
	if !strings.Contains(strings.ToLower(v), "resultado do apagar") || !strings.Contains(v, "apagado por inteiro") {
		t.Errorf("relatório inteiro na tela:\n%s", v)
	}
	if r := tab.Result(); r == nil || r.Kind != ResultOK || !strings.Contains(r.Title, "Apagado") {
		t.Errorf("faixa de resultado: %+v", r)
	}
	if !be.loadedAgain() {
		t.Error("depois de apagar a aba relê os discos")
	}
}

func (f *fakeLix) loadedAgain() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.loads >= 2 }

func TestLixEscCancelaAConfirmacao(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "r")
	lixType(tab, "SS")
	lkeys(tab, "esc")
	if tab.asking || be.execCount() != 0 || !strings.Contains(tab.Status(), "Cancelado: nada foi apagado") {
		t.Errorf("Esc: asking=%v execs=%v status=%q", tab.asking, be.execs, tab.Status())
	}
	// reabrir começa com o campo vazio
	lkeys(tab, "r")
	if tab.typed != "" {
		t.Errorf("o campo devia começar vazio: %q", tab.typed)
	}
}

func TestLixConfirmacaoMostraPlanoAvisoENomeNosTresIdiomas(t *testing.T) {
	for lang, want := range map[diagfmt.Lang][]string{
		diagfmt.PT: {"Apagar de vez as pastas marcadas?", "Não há como desfazer.", "Digite o nome do disco"},
		diagfmt.EN: {"Delete the marked folders for good?", "There is no undo.", "Type the disk name"},
		diagfmt.ES: {"¿Borrar definitivamente las carpetas marcadas?", "No hay forma de deshacer.", "Escriba el nombre del disco"},
	} {
		be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
		tab := openSSD(t, be, lang)
		lkeys(tab, "r")
		v := lview(tab, 100, 30)
		for _, w := range want {
			if !strings.Contains(strings.ToLower(v), strings.ToLower(w)) { // o título vai em caixa alta sem cor
				t.Errorf("%v: sem %q:\n%s", lang, w, v)
			}
		}
		if !strings.Contains(v, ": SSD (") {
			t.Errorf("%v: a tela tem de dizer o que digitar:\n%s", lang, v)
		}
	}
}

func TestLixPlanoMudouMostraDeNovoEPedeOutraConfirmacao(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	changed := LixPlan{ID: "plano-2", Text: "Volume: SSD\n   - $RECYCLE.BIN (cresceu)\n  ! Não há como desfazer.\n", Entries: 1, Items: 40, Bytes: 9, Volume: "SSD", Token: "SSD", TokenOK: true}
	calls := 0
	be.execFn = func(context.Context, string) (LixExec, error) {
		calls++
		if calls == 1 {
			return LixExec{Changed: &changed}, nil
		}
		return LixExec{Result: &LixResult{Kind: ResultOK, Title: "Apagado", Text: "ok\n"}}, nil
	}
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "r")
	lixType(tab, "SSD")
	lkeys(tab, "enter")
	if !tab.asking || tab.typed != "" || tab.plan.ID != "plano-2" || !strings.Contains(tab.Status(), "O plano mudou") {
		t.Fatalf("plano mudou: asking=%v typed=%q plan=%q status=%q", tab.asking, tab.typed, tab.plan.ID, tab.Status())
	}
	if !strings.Contains(lview(tab, 100, 30), "cresceu") {
		t.Error("o plano novo tem de aparecer")
	}
	// só o plano NOVO, depois de digitar de novo, é executado
	lkeys(tab, "enter")
	if be.execCount() != 1 {
		t.Fatalf("Enter sem digitar apagou: %v", be.execs)
	}
	lixType(tab, "SSD")
	lkeys(tab, "enter")
	if be.execCount() != 2 || be.execs[1] != "plano-2" {
		t.Errorf("execs = %v", be.execs)
	}
}

func TestLixDiscoTiradoNoMeio(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	be.execFn = func(context.Context, string) (LixExec, error) {
		return LixExec{}, errors.Join(ErrLixGone, errors.New("identidade"))
	}
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "r")
	lixType(tab, "SSD")
	be.mu.Lock()
	be.info = LixInfo{OS: "darwin"} // o disco saiu da listagem
	be.mu.Unlock()
	lkeys(tab, "enter")
	if r := tab.Result(); r == nil || r.Kind != ResultError || !strings.Contains(r.Title, "não está mais lá") {
		t.Fatalf("resultado: %+v", r)
	}
	if tab.screen != lixDisks || !strings.Contains(lview(tab, 100, 24), "Nenhum SSD externo") {
		t.Errorf("com o disco fora a aba volta aos discos e diz que não há disco:\n%s", lview(tab, 100, 24))
	}
}

func TestLixDiscoSaiDaListaDepoisDeLer(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	tab := openSSD(t, be, diagfmt.PT)
	be.mu.Lock()
	be.info = LixInfo{OS: "darwin", Volumes: []LixVolume{lixSample().Volumes[1]}}
	be.mu.Unlock()
	lkeys(tab, "c")
	if tab.screen != lixDisks || !strings.Contains(tab.Status(), "O disco saiu da lista") {
		t.Errorf("screen=%v status=%q", tab.screen, tab.Status())
	}
}

func TestLixSemDiscoExternoEListagemQueFalhou(t *testing.T) {
	be := &fakeLix{info: LixInfo{OS: "linux"}}
	v := lview(newLix(t, be, diagfmt.PT), 100, 24)
	if !strings.Contains(v, "Nenhum SSD externo, pendrive ou cartão encontrado") {
		t.Errorf("sem disco:\n%s", v)
	}
	be = &fakeLix{info: LixInfo{OS: "linux", Skipped: []string{"lsblk: não encontrado"}}}
	v = lview(newLix(t, be, diagfmt.PT), 100, 24)
	if strings.Contains(v, "Nenhum SSD externo") || !strings.Contains(v, "NÃO quer dizer que não há SSD") || !strings.Contains(v, "lsblk: não encontrado") {
		t.Errorf("a listagem falhou: nunca dizer 'nenhum disco':\n%s", v)
	}
}

func TestLixErroDeLeituraEPermissaoNoMac(t *testing.T) {
	be := &fakeLix{loadErr: errors.New("boom")}
	tab := newLix(t, be, diagfmt.PT)
	v := lview(tab, 100, 24)
	if !strings.Contains(v, "Não deu para ler os discos.") || !strings.Contains(v, "boom") || !strings.Contains(v, "Nada foi alterado.") {
		t.Errorf("erro:\n%s", v)
	}
	be.mu.Lock()
	be.loadErr, be.info = nil, LixInfo{OS: "darwin", Volumes: []LixVolume{{ID: "/Volumes/X", Name: "X (/Volumes/X)", Eligible: true, TokenOK: true, Token: "X",
		Notes: []string{"O macOS recusou a operação em alguma pasta (EPERM). Em Ajustes do Sistema › Privacidade e Segurança, libere o Terminal em \"Volumes removíveis\"."}}}}
	be.mu.Unlock()
	lkeys(tab, "c")
	lkeys(tab, "enter")
	v = lview(tab, 100, 24)
	if !strings.Contains(v, "Volumes removíveis") || !strings.Contains(v, "Nenhuma lixeira") {
		t.Errorf("a permissão do Mac tem de dizer onde ligar:\n%s", v)
	}
}

func TestLixLeituraCancelavelComEsc(t *testing.T) {
	block := make(chan struct{})
	be := &blockingLoad{fakeLix: fakeLix{info: lixSample()}, release: block}
	tab := NewLixTab(context.Background(), be, lixTheme, diagfmt.PT)
	cmd := tab.Init() // a leitura não termina
	if tab.busy != lixReading || !strings.Contains(lview(tab, 80, 24), "Esc cancela a leitura") {
		t.Fatalf("lendo: busy=%v\n%s", tab.busy, lview(tab, 80, 24))
	}
	if keys := tab.Keys(); len(keys) != 1 || keys[0].Key != "Esc" {
		t.Errorf("teclas lendo: %v", keys)
	}
	lkeys(tab, "esc")
	if tab.busy != lixIdle || !strings.Contains(tab.Status(), "Leitura cancelada") {
		t.Fatalf("Esc: busy=%v status=%q", tab.busy, tab.Status())
	}
	close(block)
	// a resposta atrasada da leitura cancelada é ignorada
	done := make(chan tea.Msg, 1)
	go func() { done <- batchLoad(cmd) }()
	if m := <-done; m != nil {
		tab.Update(m)
	}
	if len(tab.info.Volumes) != 0 {
		t.Errorf("a leitura cancelada não pode preencher a lista: %+v", tab.info)
	}
	lkeys(tab, "c") // ler de novo
}

type blockingLoad struct {
	fakeLix
	release chan struct{}
}

func (b *blockingLoad) Load(ctx context.Context) (LixInfo, error) {
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return b.fakeLix.Load(ctx)
}

// batchLoad roda o comando de leitura (o primeiro item do Batch) e devolve a mensagem.
func batchLoad(cmd tea.Cmd) tea.Msg {
	if m, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range m {
			if msg := c(); msg != nil {
				if _, tick := msg.(tickMsg); !tick {
					return msg
				}
			}
		}
	}
	return nil
}

func TestLixCtrlCDuranteOApagarParaEntreItensEOSegundoSai(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample(), blockRun: make(chan struct{})}
	be.execFn = func(ctx context.Context, _ string) (LixExec, error) {
		if ctx.Err() == nil {
			return LixExec{}, errors.New("o contexto devia estar cancelado pelo primeiro Ctrl+C")
		}
		return LixExec{Result: &LixResult{Kind: ResultPartial, Title: "Interrompido", Text: "parcial\n"}}, nil
	}
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "r")
	lixType(tab, "SSD")
	_, cmd := tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if tab.busy != lixRunning || !tab.Capturing() {
		t.Fatalf("apagando: busy=%v", tab.busy)
	}
	msgs := startAsync(cmd)
	waitExec(t, be)
	// nenhuma outra tecla age durante o apagar
	_, c2 := tab.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if c2 != nil || be.execCount() != 1 {
		t.Error("tecla durante o apagar não pode fazer nada")
	}
	if !tab.Interrupt() {
		t.Fatal("o primeiro Ctrl+C é da aba")
	}
	if tab.Interrupt() {
		t.Error("o segundo Ctrl+C é da raiz (sai na hora)")
	}
	select {
	case msg := <-msgs:
		_, next := tab.Update(msg)
		lixRun(tab, next)
	case <-time.After(5 * time.Second):
		t.Fatal("o apagar não parou")
	}
	if tab.busy != lixIdle || tab.Result() == nil || tab.Result().Kind != ResultPartial {
		t.Errorf("depois de interrompido: busy=%v res=%+v", tab.busy, tab.Result())
	}
}

// Fora do apagar, o Ctrl+C não é da aba (a raiz sai como sempre).
func TestLixInterruptForaDoApagarNaoConsome(t *testing.T) {
	tab := newLix(t, &fakeLix{info: lixSample()}, diagfmt.PT)
	if tab.Interrupt() {
		t.Error("sem apagar em curso o Ctrl+C é da raiz")
	}
}

func TestLixTelasCabemEmQualquerTamanhoSemCor(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	info := lixSample()
	info.Volumes[0].Entries[0].Name = "$RECYCLE.BIN\x1b[31m-x\u202e"
	be.info = info
	for _, size := range [][2]int{{80, 24}, {60, 20}, {40, 12}, {120, 40}} {
		w, h := size[0], size[1]
		tab := newLix(t, be, diagfmt.PT)
		check := func(stage string) {
			t.Helper()
			v := lview(tab, w, h)
			lines := strings.Split(v, "\n")
			if len(lines) != h {
				t.Errorf("%dx%d %s: %d linhas, quer %d", w, h, stage, len(lines), h)
			}
			for _, l := range lines {
				if lipgloss.Width(l) > w {
					t.Errorf("%dx%d %s: linha passa da largura (%d): %q", w, h, stage, lipgloss.Width(l), l)
				}
			}
			if strings.ContainsRune(v, 0x1b) || strings.ContainsRune(v, 0x202e) {
				t.Errorf("%dx%d %s: sem cor e sem controle (NO_COLOR): %q", w, h, stage, v)
			}
		}
		check("discos")
		lkeys(tab, "enter")
		check("pastas")
		lkeys(tab, "p")
		check("plano")
		lkeys(tab, "esc", "r")
		check("confirmação")
		lixType(tab, "SSD")
		check("digitando")
	}
}

func TestLixTextoNosTresIdiomas(t *testing.T) {
	for lang, want := range map[diagfmt.Lang][]string{
		diagfmt.PT: {"disco(s)", "pasta(s) apagável(is)"},
		diagfmt.EN: {"disk(s)", "deletable folder(s)"},
		diagfmt.ES: {"disco(s)", "carpeta(s) borrable(s)"},
	} {
		tab := newLix(t, &fakeLix{info: lixSample()}, lang)
		v := lview(tab, 110, 24)
		for _, w := range want {
			if !strings.Contains(v, w) {
				t.Errorf("%v: sem %q:\n%s", lang, w, v)
			}
		}
		for _, h := range tab.HelpKeys() {
			if h.Help == "" {
				t.Errorf("%v: ajuda sem frase: %+v", lang, h)
			}
		}
	}
	en := newLix(t, &fakeLix{info: lixSample()}, diagfmt.EN)
	lkeys(en, "enter")
	if v := lview(en, 110, 24); !strings.Contains(v, "marked: 2") {
		t.Errorf("EN:\n%s", v)
	}
	es := newLix(t, &fakeLix{info: lixSample()}, diagfmt.ES)
	lkeys(es, "enter")
	if v := lview(es, 110, 24); !strings.Contains(v, "marcados: 2") || !strings.Contains(v, "1 elemento") && !strings.Contains(v, "elementos") {
		t.Errorf("ES:\n%s", v)
	}
}

func TestLixDetalheEIdentidade(t *testing.T) {
	tab := newLix(t, &fakeLix{info: lixSample()}, diagfmt.PT)
	if tab.Title() != "Lixeiras de discos externos" || tab.Short() != "Lixeiras" || tab.Selected() != 0 || tab.Capturing() {
		t.Errorf("identidade: %q %q", tab.Title(), tab.Short())
	}
	if d := tab.Detail(40, 20); !strings.Contains(d, "SSD (/Volumes/SSD)") {
		t.Errorf("detalhe do disco: %q", d)
	}
	lkeys(tab, "enter", "down", "down", "down")
	d := tab.Detail(40, 30)
	if !strings.Contains(d, "System Volume Information") || !strings.Contains(d, "só mostrar") || !strings.Contains(d, "Não há como desfazer.") {
		t.Errorf("detalhe da pasta: %q", d)
	}
	lkeys(tab, "r")
	if tab.Detail(40, 20) != "" {
		t.Error("sem painel de detalhe durante a confirmação")
	}
}

func TestLixTeclasDaLegenda(t *testing.T) {
	tab := newLix(t, &fakeLix{info: lixSample()}, diagfmt.PT)
	lkeys(tab, "enter")
	for _, h := range tab.Keys() {
		if len([]rune(h.Key)) == 1 {
			if a := act(h.Key); a.Label == "" || baseLabel(h.Label) != a.Label {
				t.Errorf("tecla %q com rótulo %q fora da legenda (%q)", h.Key, h.Label, a.Label)
			}
		}
	}
	var hasR bool
	for _, h := range tab.Keys() {
		if h.Key == "r" {
			hasR = strings.HasSuffix(h.Label, "…")
		}
	}
	if !hasR {
		t.Error("a tecla r abre uma confirmação: leva reticências")
	}
}

// waitExec espera (com prazo) o Execute do backend começar: nunca fica em laço infinito se algo não chegar a executar.
func waitExec(t *testing.T, be *fakeLix) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for be.execCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("o Execute não começou")
		}
		time.Sleep(time.Millisecond)
	}
}

// O aviso do plano (apagar ainda não testado neste sistema) aparece na confirmação, antes dos botões.
func TestLixConfirmacaoMostraOAvisoDoPlano(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	be.plan.Warn = "Atenção: o apagar ainda não foi testado neste sistema em disco de verdade."
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "r")
	if v := lview(tab, 110, 34); !strings.Contains(v, "ainda não foi testado neste sistema em disco de verdade") {
		t.Errorf("a confirmação sem o aviso:\n%s", v)
	}
}
