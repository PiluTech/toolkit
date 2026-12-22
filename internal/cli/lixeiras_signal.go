package cli

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// lixSignalExit é o código de saída do segundo Ctrl+C (convenção do shell: 128 + SIGINT).
const lixSignalExit = 130

// lixSignals liga o cancelamento do apagar aos sinais: o PRIMEIRO (Ctrl+C, SIGTERM ou SIGHUP, os três iguais) cancela o contexto
// e o apagar para entre os itens, mostrando o parcial; o SEGUNDO encerra o processo na hora (exit). stop libera tudo.
func lixSignals(parent context.Context, sigs <-chan os.Signal, exit func(int)) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer cancel()
		for n := 0; ; {
			select {
			case <-sigs:
				select {
				case <-done: // o stop já veio: sinal tardio não encerra o processo
					return
				default:
				}
				if n++; n >= 2 {
					exit(lixSignalExit)
					return
				}
				cancel()
			case <-done:
				return
			}
		}
	}()
	return ctx, func() { close(done); cancel() }
}

// notifyLixSignals assina os sinais do apagar no processo real.
func notifyLixSignals(parent context.Context) (context.Context, func()) {
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	ctx, stop := lixSignals(parent, ch, os.Exit)
	return ctx, func() { signal.Stop(ch); stop() }
}
