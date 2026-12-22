package tui

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// busyTab é uma seção com um apagar "em andamento" que só termina quando o teste libera: OnSignal pede para parar (signaled) e
// o relatório parcial sai em FinalReport depois do fim.
type busyTab struct {
	mu       sync.Mutex
	running  bool
	signals  int
	signaled chan struct{}
	release  chan struct{}
}

type busyDone struct{}

func newBusyTab() *busyTab {
	return &busyTab{running: true, signaled: make(chan struct{}), release: make(chan struct{})}
}

func (b *busyTab) Init() tea.Cmd {
	return func() tea.Msg { <-b.release; return busyDone{} }
}
func (b *busyTab) Capturing() bool { return true }
func (b *busyTab) Title() string   { return "Busy" }
func (b *busyTab) Short() string   { return "B" }
func (b *busyTab) Update(msg tea.Msg) (Tab, tea.Cmd) {
	if _, ok := msg.(busyDone); ok {
		b.mu.Lock()
		b.running = false
		b.mu.Unlock()
	}
	return b, nil
}
func (b *busyTab) View(_, _ int) string { return "" }
func (b *busyTab) Keys() []KeyHint      { return nil }
func (b *busyTab) Status() string       { return "" }
func (b *busyTab) More() int            { return 0 }
func (b *busyTab) Selected() int        { return 0 }
func (b *busyTab) OnSignal() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.running {
		return false
	}
	if b.signals++; b.signals == 1 {
		close(b.signaled)
	}
	return true
}
func (b *busyTab) Running() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.running }
func (b *busyTab) FinalReport() string {
	if b.Running() {
		return ""
	}
	return "parcial\n"
}

func startBusyRun(ctx context.Context, b *busyTab) <-chan error {
	in, _ := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- runAreas(ctx, Options{Mono: true, NoMotion: true},
			[]tea.ProgramOption{tea.WithInput(in), tea.WithOutput(io.Discard), tea.WithWindowSize(100, 30)},
			[]AreaDef{{Key: "maquina", Title: "Máquina", Short: "Máq", Tabs: []Tab{b}}})
	}()
	return done
}

func stillRunning(t *testing.T, done <-chan error, d time.Duration, what string) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("%s: o Run voltou antes do fim do apagar: %v", what, err)
	case <-time.After(d):
	}
}

func wantSignalError(t *testing.T, done <-chan error, wantReport string) *SignalError {
	t.Helper()
	select {
	case err := <-done:
		var se *SignalError
		if !errors.As(err, &se) {
			t.Fatalf("o Run devia devolver SignalError: %T %v", err, err)
		}
		if se.Report != wantReport {
			t.Errorf("relatório %q, quer %q", se.Report, wantReport)
		}
		return se
	case <-time.After(5 * time.Second):
		t.Fatal("o Run não voltou depois do fim do apagar")
	}
	return nil
}

// SIGINT que chega como SINAL é cancelado pelo main (signal.NotifyContext) antes de chegar à TUI: com o apagar em andamento o Run
// segue o MESMO caminho do SIGTERM (para entre os itens, espera o Execute, devolve o relatório) em vez de voltar na hora.
func TestRunCancelamentoDoCtxPorSigintComApagarEmAndamentoEspera(t *testing.T) {
	b := newBusyTab()
	ctx, cancel := context.WithCancel(context.Background())
	done := startBusyRun(ctx, b)
	time.Sleep(200 * time.Millisecond)
	cancel() // o que o main faz ao receber SIGINT
	select {
	case <-b.signaled:
	case <-time.After(3 * time.Second):
		t.Fatal("o apagar não foi avisado do sinal")
	}
	stillRunning(t, done, 300*time.Millisecond, "SIGINT")
	close(b.release)
	se := wantSignalError(t, done, "parcial\n")
	if se.Signal != syscall.SIGINT || se.TimedOut {
		t.Errorf("sinal %v timedOut=%v", se.Signal, se.TimedOut)
	}
}

// Sem apagar em andamento, o cancelamento do ctx continua encerrando o Run (Ctrl+C na CLI e nas outras abas).
func TestRunCancelamentoDoCtxSemApagarContinuaSaindo(t *testing.T) {
	b := newBusyTab()
	close(b.release)
	time.Sleep(10 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	done := startBusyRun(ctx, b)
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		var se *SignalError
		if errors.As(err, &se) {
			t.Errorf("sem apagar não há SignalError: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("o Run não saiu")
	}
}

// A mensagem só fala em relatório quando ele existe E é impresso (SIGHUP não imprime: o terminal se foi), e só diz que o apagar
// parou entre os itens quando há relatório que prove.
func TestSignalErrorDizSoOQueAconteceu(t *testing.T) {
	const early, stopped, cites = "saiu antes de o apagar terminar; leia os discos de novo", "parou entre os itens", "relatório"
	for _, c := range []struct {
		name       string
		err        SignalError
		has, hasNo []string
	}{
		{"relatório impresso", SignalError{Signal: syscall.SIGTERM, Report: "parcial\n"}, []string{stopped, cites}, []string{early}},
		{"SIGHUP", SignalError{Signal: syscall.SIGHUP, Report: "parcial\n"}, []string{"leia os discos de novo"}, []string{cites, early}},
		{"sem relatório", SignalError{Signal: syscall.SIGTERM}, []string{"leia os discos de novo"}, []string{cites, stopped, early}},
		{"saiu antes", SignalError{Signal: syscall.SIGTERM, Unfinished: true}, []string{early}, []string{cites, stopped}},
		{"prazo", SignalError{Signal: syscall.SIGTERM, TimedOut: true, Unfinished: true}, []string{"não terminou em", "leia os discos de novo"}, []string{cites, stopped}},
	} {
		msg := c.err.Error()
		for _, want := range c.has {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: falta %q: %q", c.name, want, msg)
			}
		}
		for _, no := range c.hasNo {
			if strings.Contains(msg, no) {
				t.Errorf("%s: não pode dizer %q: %q", c.name, no, msg)
			}
		}
	}
}
