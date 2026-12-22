//go:build unix

package tui

import (
	"context"
	"errors"
	"syscall"
	"testing"
	"time"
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
