package tui

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// SIGTERM/SIGHUP com o apagar em andamento valem como o 1º Ctrl+C: param entre os itens, a raiz ESPERA o fim do Execute e o
// relatório parcial fica guardado para ser impresso depois que a tela fechar. Sem apagar, o sinal sai como sempre.
func TestLixModelSigtermDuranteOApagarEsperaOFimEGuardaORelatorio(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		be := &fakeLix{info: lixSample(), plan: lixPlanSample(), blockRun: make(chan struct{})}
		be.execFn = func(ctx context.Context, _ string) (LixExec, error) {
			if ctx.Err() == nil {
				return LixExec{}, errors.New("sem cancelamento")
			}
			return LixExec{Result: &LixResult{Kind: ResultPartial, Title: "Interrompido", Text: "Volume: SSD\n  parcial: o que saiu\n"}}, nil
		}
		m, tab := lixModel(t, be, 100, 30)
		runModel(m, lmk(m, "enter"))
		runModel(m, lmk(m, "r"))
		for _, r := range "SSD" {
			runModel(m, lmk(m, string(r)))
		}
		msgs := startAsync(lmk(m, "enter"))
		waitExec(t, be)
		_, cmd := m.Update(signalMsg{sig: sig})
		if cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Fatalf("%v: o sinal com apagar em andamento não pode sair antes do fim do Execute", sig)
			}
		}
		if m.Quitting() || !tab.interrupting || !m.SignalBusy() {
			t.Fatalf("%v: quit=%v interrupting=%v busy=%v", sig, m.Quitting(), tab.interrupting, m.SignalBusy())
		}
		select {
		case msg := <-msgs:
			_, next := m.Update(msg)
			var quit bool
			if next != nil {
				if b, ok := next().(tea.BatchMsg); ok {
					for _, c := range b {
						if c != nil {
							if _, q := c().(tea.QuitMsg); q {
								quit = true
							}
						}
					}
				} else if _, q := next().(tea.QuitMsg); q {
					quit = true
				}
			}
			if !quit && !m.Quitting() {
				t.Fatalf("%v: depois do Execute a raiz tem de sair", sig)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%v: o apagar não parou", sig)
		}
		if got := m.FinalReport(); got != "Volume: SSD\n  parcial: o que saiu\n" {
			t.Errorf("%v: relatório final: %q", sig, got)
		}
	}
}

func TestLixModelSinalSemApagarSaiComoSempre(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	m, _ := lixModel(t, be, 100, 30)
	_, cmd := m.Update(signalMsg{sig: syscall.SIGTERM})
	if cmd == nil {
		t.Fatal("SIGTERM sem apagar tem de sair")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("SIGTERM sem apagar: %T", cmd())
	}
	if m.SignalBusy() || m.FinalReport() != "" {
		t.Errorf("sem apagar não há relatório: busy=%v %q", m.SignalBusy(), m.FinalReport())
	}
	_, cmd = m.Update(signalMsg{sig: syscall.SIGINT})
	if _, ok := cmd().(tea.InterruptMsg); !ok {
		t.Errorf("SIGINT sem apagar vira InterruptMsg como no Bubble Tea: %T", cmd())
	}
}

// Depois de um sinal com o apagar em andamento, Ctrl+C não sai na frente do Execute: vale o mesmo prazo dos sinais. Nem em tela
// normal, nem em tela pequena, nem com um modal aberto. E o aviso da tela deixa de prometer a saída na hora.
func TestLixModelCtrlCDepoisDoSinalEspera(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(m *Model)
	}{
		{"normal", func(*Model) {}},
		{"tela pequena", func(m *Model) { m.Update(tea.WindowSizeMsg{Width: 30, Height: 8}) }},
		{"modal", func(m *Model) { m.modal = modalHelp }},
	} {
		be := &fakeLix{info: lixSample(), plan: lixPlanSample(), blockRun: make(chan struct{})}
		be.execFn = func(context.Context, string) (LixExec, error) { return LixExec{}, nil }
		m, tab := lixModel(t, be, 100, 30)
		runModel(m, lmk(m, "enter"))
		runModel(m, lmk(m, "r"))
		for _, r := range "SSD" {
			runModel(m, lmk(m, string(r)))
		}
		startAsync(lmk(m, "enter"))
		waitExec(t, be)
		lmk(m, "ctrl+c") // o 1º Ctrl+C, antes do sinal, deixa o aviso "Ctrl+C de novo encerra na hora"
		m.Update(signalMsg{sig: syscall.SIGTERM})
		if strings.Contains(tab.notice, "Ctrl+C") {
			t.Errorf("%s: depois do sinal o aviso não pode prometer Ctrl+C: %q", c.name, tab.notice)
		}
		c.setup(m)
		if cmd := lmk(m, "ctrl+c"); cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Errorf("%s: Ctrl+C depois do sinal saiu na frente do Execute", c.name)
			}
		}
		if m.Quitting() {
			t.Errorf("%s: a raiz saiu com o apagar em andamento", c.name)
		}
		close(be.blockRun)
	}
}
