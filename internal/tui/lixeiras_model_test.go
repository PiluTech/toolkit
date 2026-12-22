package tui

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

func lixModel(t *testing.T, be LixBackend, w, h int) (*Model, *LixTab) {
	t.Helper()
	tab := NewLixTab(context.Background(), be, lixTheme, diagfmt.PT)
	m := NewWithAreas(Options{Version: "v0", Mono: true, NoMotion: true}, []AreaDef{{Key: "maquina", Title: "Máquina", Short: "Máq", Tabs: []Tab{tab}}})
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	runModel(m, tab.Init())
	return m, tab
}

// runModel entrega ao Model as mensagens de um comando (batch inclusive), como o runtime faria.
func runModel(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			runModel(m, c)
		}
	case tickMsg:
	default:
		_, next := m.Update(msg)
		runModel(m, next)
	}
}

// startAsync roda em segundo plano os comandos de um batch (o Execute que bloqueia) e entrega as mensagens por um canal: o Model não
// é thread-safe, então quem trata a mensagem é a thread do teste, como o runtime faz.
func startAsync(cmd tea.Cmd) <-chan tea.Msg {
	out := make(chan tea.Msg, 4)
	var run func(c tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch m := c().(type) {
		case nil, tickMsg:
		case tea.BatchMsg:
			for _, sub := range m {
				go run(sub)
			}
		default:
			out <- m
		}
	}
	go run(cmd)
	return out
}

func lmk(m *Model, k string) tea.Cmd {
	var msg tea.KeyPressMsg
	switch k {
	case "enter":
		msg = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		msg = tea.KeyPressMsg{Code: tea.KeyEscape}
	case "ctrl+c":
		msg = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+u":
		msg = tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "space":
		msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	default:
		msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
	}
	_, cmd := m.Update(msg)
	return cmd
}

// Ponta a ponta no Model: ler, abrir o disco, marcar, confirmar digitando o nome, apagar e ver o resultado, sem que "q", "x" ou
// os números (que a raiz usa) vazem para fora do campo de texto.
func TestLixModelPontaAPontaComVolumeFalso(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	m, tab := lixModel(t, be, 100, 30)
	runModel(m, lmk(m, "enter")) // abre o disco
	runModel(m, lmk(m, "r"))
	if !tab.asking || !tab.Capturing() {
		t.Fatalf("a confirmação tem de capturar as teclas: %q", tab.Status())
	}
	for _, k := range []string{"q", "1", "x", "?", "esc"} {
		if k == "esc" {
			break
		}
		runModel(m, lmk(m, k))
		if m.Quitting() {
			t.Fatalf("a tecla %q saiu da TUI com o campo de texto aberto", k)
		}
	}
	if tab.typed != "q1x?" || be.execCount() != 0 {
		t.Fatalf("typed=%q execs=%v", tab.typed, be.execs)
	}
	runModel(m, lmk(m, "ctrl+u"))
	if tab.typed != "" {
		t.Fatalf("Ctrl+U devia limpar o campo: %q", tab.typed)
	}
	for _, r := range "SSD" {
		runModel(m, lmk(m, string(r)))
	}
	runModel(m, lmk(m, "enter"))
	if be.execCount() != 1 || !strings.Contains(m.View().Content, "Apagado") && !strings.Contains(strings.ToLower(m.View().Content), "resultado do apagar") {
		t.Fatalf("execs=%v\n%s", be.execs, m.View().Content)
	}
	if m.currentResult() == nil || m.currentResult().Kind != ResultOK {
		t.Errorf("faixa de resultado: %+v", m.currentResult())
	}
}

// Ctrl+C: antes de apagar a raiz sai; durante o apagar o primeiro só para o apagar e o segundo sai.
func TestLixModelCtrlCPrimeiroParaOSegundoSai(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample(), blockRun: make(chan struct{})}
	be.execFn = func(ctx context.Context, _ string) (LixExec, error) {
		if ctx.Err() == nil {
			return LixExec{}, errors.New("sem cancelamento")
		}
		return LixExec{Result: &LixResult{Kind: ResultPartial, Title: "Interrompido", Text: "parcial\n"}}, nil
	}
	m, tab := lixModel(t, be, 100, 30)
	runModel(m, lmk(m, "enter"))
	runModel(m, lmk(m, "r"))
	for _, r := range "SSD" {
		runModel(m, lmk(m, string(r)))
	}
	msgs := startAsync(lmk(m, "enter"))
	waitExec(t, be)
	lmk(m, "ctrl+c")
	if m.Quitting() || !tab.interrupting {
		t.Fatalf("o primeiro Ctrl+C só pede para parar: quit=%v interrupting=%v", m.Quitting(), tab.interrupting)
	}
	select {
	case msg := <-msgs:
		_, next := m.Update(msg)
		runModel(m, next)
	case <-time.After(5 * time.Second):
		t.Fatal("o apagar não parou com o primeiro Ctrl+C")
	}
	if tab.Result() == nil || tab.Result().Kind != ResultPartial {
		t.Errorf("resultado parcial: %+v", tab.Result())
	}
	// fora do apagar o Ctrl+C sai como sempre
	lmk(m, "ctrl+c")
	if !m.Quitting() {
		t.Error("sem apagar em curso, o Ctrl+C sai")
	}
}

func TestLixModelSegundoCtrlCSaiNaHoraDoApagar(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample(), blockRun: make(chan struct{})}
	m, _ := lixModel(t, be, 100, 30)
	runModel(m, lmk(m, "enter"))
	runModel(m, lmk(m, "r"))
	for _, r := range "SSD" {
		runModel(m, lmk(m, string(r)))
	}
	startAsync(lmk(m, "enter"))
	waitExec(t, be)
	lmk(m, "ctrl+c")
	if m.Quitting() {
		t.Fatal("o primeiro não sai")
	}
	lmk(m, "ctrl+c")
	if !m.Quitting() {
		t.Error("o segundo Ctrl+C encerra na hora")
	}
}

func plainOf(s string) string { return ansiRE.ReplaceAllString(s, "") }

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;:]*[A-Za-z]")

// Nome errado + Enter: o motivo aparece NA TELA, junto do campo, em 80x24 (a barra de estado é curta e cortava a frase).
func TestLixModelNomeErradoMostraOMotivoEm80x24(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	m, _ := lixModel(t, be, 80, 24)
	runModel(m, lmk(m, "enter"))
	runModel(m, lmk(m, "r"))
	for _, r := range "ssd" { // o cabeçalho sem cor põe o nome em MAIÚSCULAS: digitar assim não confere
		runModel(m, lmk(m, string(r)))
	}
	runModel(m, lmk(m, "enter"))
	v := m.View().Content
	if !strings.Contains(v, "não confere com o nome do disco") || be.execCount() != 0 {
		t.Fatalf("o motivo tem de estar na tela e nada pode sair:\n%s", v)
	}
	if !strings.Contains(v, "maiúsculas e minúsculas contam") {
		t.Errorf("a tela avisa que a caixa conta:\n%s", v)
	}
}

// A barra de teclas não oferece "?" nem "q" enquanto o campo de texto está aberto (são letras do nome), nem durante o apagar.
func TestLixModelBarraDeTeclasNaConfirmacao(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample(), blockRun: make(chan struct{})}
	m, tab := lixModel(t, be, 100, 30)
	bar := func() string { return strings.Split(plainOf(m.View().Content), "\n")[29] }
	runModel(m, lmk(m, "enter"))
	if !strings.Contains(bar(), "q sair") {
		t.Fatalf("fora da confirmação a barra mantém ? e q: %q", bar())
	}
	runModel(m, lmk(m, "r"))
	if b := bar(); strings.Contains(b, "q sair") || strings.Contains(b, "? ajuda") || !strings.Contains(b, "Ctrl+C") {
		t.Errorf("com o campo aberto a barra não pode oferecer q nem ?: %q", b)
	}
	for _, r := range "SSD" {
		runModel(m, lmk(m, string(r)))
	}
	startAsync(lmk(m, "enter"))
	waitExec(t, be)
	if b := bar(); strings.Contains(b, "q sair") || strings.Contains(b, "? ajuda") {
		t.Errorf("apagando: %q", b)
	}
	_ = tab
}

// Em cores (tema padrão) a tela da confirmação mede o mesmo que sem cor e nunca passa da largura.
func TestLixConfirmacaoEmCoresIgualASemCor(t *testing.T) {
	long := "/Volumes/" + strings.Repeat("Disco-Externo-Com-Nome-Longo-", 4)
	info := lixSample()
	info.Volumes[0].Token = long
	be := &fakeLix{info: info, plan: lixPlanSample()}
	be.plan.Token = long
	for _, size := range [][2]int{{80, 24}, {60, 20}, {60, 16}} {
		w, h := size[0], size[1]
		var plain, color string
		for _, th := range []Theme{{Mono: true, NoMotion: true}, {NoMotion: true}} {
			tab := NewLixTab(context.Background(), be, th, diagfmt.PT)
			lixRun(tab, tab.Init())
			lkeys(tab, "enter", "r")
			lixType(tab, "ssd")
			v := tab.View(w, h)
			for _, l := range strings.Split(v, "\n") {
				if lipgloss.Width(l) > w {
					t.Errorf("%dx%d mono=%v: linha com %d colunas: %q", w, h, th.Mono, lipgloss.Width(l), l)
				}
			}
			if th.Mono {
				plain = v
			} else {
				color = plainOf(v)
			}
		}
		if !strings.EqualFold(plain, color) { // sem cor o título vai em MAIÚSCULAS: é a única diferença permitida
			t.Errorf("%dx%d: com cor a tela difere da sem cor:\n%s\n---\n%s", w, h, plain, color)
		}
	}
}

// 60x16 é o menor tamanho da TUI: todas as telas da aba cabem.
func TestLixModel60x16(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	m, _ := lixModel(t, be, 60, 16)
	check := func(stage string) {
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != 16 {
			t.Errorf("%s: %d linhas", stage, len(lines))
		}
		for _, l := range lines {
			if lipgloss.Width(l) > 60 {
				t.Errorf("%s: linha larga: %q", stage, l)
			}
		}
	}
	check("discos")
	runModel(m, lmk(m, "enter"))
	check("pastas")
	runModel(m, lmk(m, "r"))
	check("confirmação")
	if !strings.Contains(m.View().Content, "▏") {
		t.Errorf("o campo de texto tem de aparecer em 60x16:\n%s", m.View().Content)
	}
	for _, r := range "SSD" {
		runModel(m, lmk(m, string(r)))
	}
	runModel(m, lmk(m, "enter"))
	check("resultado")
}

// O disco sai DURANTE o apagar: o resultado parcial (o que saiu e o que ficou) continua na tela, não é trocado pela lista de discos.
func TestLixDiscoSaiDuranteOApagarMantemORelatorio(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	be.execFn = func(context.Context, string) (LixExec, error) {
		be.mu.Lock()
		be.info = LixInfo{OS: "darwin"} // o disco some da listagem enquanto apaga
		be.mu.Unlock()
		return LixExec{Result: &LixResult{Kind: ResultPartial, Title: "Parcial: 1 de 2 pastas", Lines: []string{"O disco saiu no meio."}, Text: "Volume: SSD\n  [ok] $RECYCLE.BIN: apagado por inteiro\n  [ficou] .Trashes: o disco saiu\n"}}, nil
	}
	m, tab := lixModel(t, be, 100, 30)
	runModel(m, lmk(m, "enter"))
	runModel(m, lmk(m, "r"))
	for _, r := range "SSD" {
		runModel(m, lmk(m, string(r)))
	}
	runModel(m, lmk(m, "enter"))
	v := m.View().Content
	if !strings.Contains(v, "o disco saiu") || !strings.Contains(v, "apagado por inteiro") || tab.Result() == nil || tab.Result().Kind != ResultPartial {
		t.Fatalf("o relatório parcial tem de continuar na tela:\n%s", v)
	}
	runModel(m, lmk(m, "esc")) // ao voltar, a lista relida mostra que não há mais disco
	if !strings.Contains(m.View().Content, "Nenhum SSD externo") {
		t.Errorf("depois de fechar o relatório, a lista relida:\n%s", m.View().Content)
	}
}
