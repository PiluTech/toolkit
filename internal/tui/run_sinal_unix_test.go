//go:build unix

package tui

import (
	"context"
	"errors"
	"io"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Um 2º sinal (INT, TERM ou HUP, em qualquer mistura) durante a espera NUNCA encerra o processo com a TUI aberta: é engolido, e o
// prazo é a saída garantida (passa pelo Run, que restaura o terminal).
func TestRunSegundoSinalDuranteAEsperaEEngolidoEOPrazoEASaida(t *testing.T) {
	mixes := [][]syscall.Signal{{syscall.SIGTERM, syscall.SIGTERM}, {syscall.SIGINT, syscall.SIGTERM}, {syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM}}
	for _, mix := range mixes {
		b := newBusyTab()
		old := signalWait
		signalWait = 1500 * time.Millisecond
		done := startBusyRun(context.Background(), b)
		time.Sleep(300 * time.Millisecond)
		for i, s := range mix {
			if err := syscall.Kill(syscall.Getpid(), s); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				select {
				case <-b.signaled:
				case <-time.After(3 * time.Second):
					t.Fatalf("%v: o apagar não foi avisado", mix)
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		stillRunning(t, done, 300*time.Millisecond, "2º sinal")
		var se *SignalError
		select {
		case err := <-done:
			if !errors.As(err, &se) {
				t.Fatalf("%v: %T %v", mix, err, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%v: o prazo não encerrou o Run", mix)
		}
		if !se.TimedOut || se.Report != "" {
			t.Errorf("%v: no prazo o Run sai sem relatório: %+v", mix, se)
		}
		signalWait = old
		close(b.release)
	}
}

// Ctrl+C DIGITADO depois do sinal é engolido como o 2º sinal: o Run espera o Execute e devolve o relatório.
func TestRunCtrlCDigitadoDepoisDoSinalEspera(t *testing.T) {
	b := newBusyTab()
	in, keys := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- runAreas(context.Background(), Options{Mono: true, NoMotion: true},
			[]tea.ProgramOption{tea.WithInput(in), tea.WithOutput(io.Discard), tea.WithWindowSize(100, 30)},
			[]AreaDef{{Key: "maquina", Title: "Máquina", Short: "Máq", Tabs: []Tab{b}}})
	}()
	time.Sleep(300 * time.Millisecond)
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-b.signaled:
	case <-time.After(3 * time.Second):
		t.Fatal("o apagar não foi avisado")
	}
	if _, err := keys.Write([]byte("\x03")); err != nil {
		t.Fatal(err)
	}
	stillRunning(t, done, 500*time.Millisecond, "Ctrl+C depois do sinal")
	close(b.release)
	if se := wantSignalError(t, done, "parcial\n"); se.TimedOut || se.Unfinished {
		t.Errorf("terminou antes do prazo: %+v", se)
	}
}
