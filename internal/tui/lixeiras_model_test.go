package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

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
