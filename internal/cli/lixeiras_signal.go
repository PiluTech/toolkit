package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// lixSignalExit é o código de saída do segundo sinal NA CLI (convenção do shell: 128 + SIGINT).
const lixSignalExit = 130

// errLixBySystem é a causa do cancelamento quando o sinal foi SIGTERM ou SIGHUP (o relatório diz "interrompido pelo sistema");
// o Ctrl+C (SIGINT) cancela sem causa e o relatório continua dizendo "(Ctrl+C)".
var errLixBySystem = errors.New("interrompido pelo sistema")

// lixSignals liga o cancelamento do apagar da CLI (sem TUI) aos sinais: o PRIMEIRO (Ctrl+C, SIGTERM ou SIGHUP) cancela o contexto
// e o apagar para entre os itens, mostrando o parcial; o SEGUNDO encerra o processo na hora (exit). stop libera tudo. Na TUI NÃO se usa
// isto: o tui.Run trata os sinais (o 2º é engolido até o prazo de 10 s) porque encerrar com a tela aberta deixaria o terminal em
// alt-screen/raw.
func lixSignals(parent context.Context, sigs <-chan os.Signal, exit func(int)) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer cancel(nil)
		for n := 0; ; {
			select {
			case s := <-sigs:
				select {
				case <-done: // o stop já veio: sinal tardio não encerra o processo
					return
				default:
				}
				if n++; n >= 2 {
					exit(lixSignalExit)
					return
				}
				if s == syscall.SIGTERM || s == syscall.SIGHUP {
					cancel(errLixBySystem)
				} else {
					cancel(nil)
				}
			case <-done:
				return
			}
		}
	}()
	return ctx, func() { close(done); cancel(nil) }
}

// notifyLixSignals assina os sinais do apagar no processo real.
func notifyLixSignals(parent context.Context) (context.Context, func()) {
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	ctx, stop := lixSignals(parent, ch, os.Exit)
	return ctx, func() { signal.Stop(ch); stop() }
}
