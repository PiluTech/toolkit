package cli

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestLixSignalsPrimeiroCancelaSegundoEncerra(t *testing.T) {
	for _, first := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		ch := make(chan os.Signal, 2)
		exited := make(chan int, 1)
		ctx, stop := lixSignals(context.Background(), ch, func(c int) { exited <- c })
		ch <- first
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatalf("%v: o primeiro sinal não cancelou", first)
		}
		select {
		case c := <-exited:
			t.Fatalf("%v: o primeiro sinal encerrou o processo (%d)", first, c)
		case <-time.After(50 * time.Millisecond):
		}
		ch <- syscall.SIGTERM
		select {
		case c := <-exited:
			if c != lixSignalExit {
				t.Errorf("código de saída %d, quer %d", c, lixSignalExit)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%v: o segundo sinal não encerrou", first)
		}
		stop()
	}
}

func TestLixSignalsStopNaoEncerra(t *testing.T) {
	ch := make(chan os.Signal, 2)
	exited := make(chan int, 1)
	ctx, stop := lixSignals(context.Background(), ch, func(c int) { exited <- c })
	stop()
	<-ctx.Done()
	ch <- os.Interrupt
	ch <- os.Interrupt
	select {
	case c := <-exited:
		t.Fatalf("depois do stop o sinal encerrou o processo (%d)", c)
	case <-time.After(50 * time.Millisecond):
	}
}
