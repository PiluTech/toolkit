package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

// Na TUI quem trata os sinais é o tui.Run (o 2º sinal nunca encerra o processo com a tela aberta): o backend não instala tratador
// próprio nem chama os.Exit.
func TestLixBackendExecuteNaoInstalaTratadorDeSinaisProprio(t *testing.T) {
	deps, _, _ := lixTUIDeps(t, "")
	deps.Lixeiras.Signals = func(context.Context) (context.Context, func()) {
		t.Error("o backend da TUI não pode instalar o tratador de sinais da CLI (ele encerra o processo no 2º sinal)")
		return context.Background(), func() {}
	}
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
	if _, err := be.Execute(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
}

// "Interrompido (Ctrl+C)" é só para a tecla; sinal diz "pelo sistema", na faixa e no relatório impresso.
func TestLixBackendMotivoDaInterrupcaoTeclaXSinal(t *testing.T) {
	for _, c := range []struct {
		name          string
		cause         error
		wantSystem    bool
		lang          string
		wantTxt       string
		wantTxtAbsent string
	}{
		{"tecla", nil, false, "", "Ctrl+C", "pelo sistema"},
		{"sinal", tui.ErrLixSignal, true, "", "pelo sistema", "Ctrl+C"},
		{"sinal en", tui.ErrLixSignal, true, "en", "by the system", "Ctrl+C"},
		{"sinal es", tui.ErrLixSignal, true, "es", "por el sistema", "Ctrl+C"},
	} {
		deps, fp, _ := lixTUIDeps(t, c.lang)
		fp.result.Interrupted = true
		fp.result.Items = append(fp.result.Items, lixeiras.ItemResult{Name: "outra", Status: lixeiras.StatusInterrupted, Reason: lixeiras.LeftInterrupted})
		be := &lixBackend{deps: deps, lang: deps.diagLang()}
		p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
		ctx, cancel := context.WithCancelCause(context.Background())
		fp.onExecute = func() { cancel(c.cause) } // cancelado DURANTE o apagar
		ex, err := be.Execute(ctx, p.ID)
		if err != nil || ex.Result == nil {
			t.Fatalf("%s: %+v %v", c.name, ex, err)
		}
		all := strings.Join(ex.Result.Lines, "\n") + "\n" + ex.Result.Text
		if !strings.Contains(all, c.wantTxt) || strings.Contains(all, c.wantTxtAbsent) {
			t.Errorf("%s: quer %q e sem %q:\n%s", c.name, c.wantTxt, c.wantTxtAbsent, all)
		}
	}
}

// Na CLI, SIGTERM/SIGHUP são "pelo sistema"; o Ctrl+C (SIGINT) continua como estava.
func TestLixSignalsCausaDoCancelamento(t *testing.T) {
	for _, c := range []struct {
		sig    syscall.Signal
		system bool
	}{{syscall.SIGINT, false}, {syscall.SIGTERM, true}, {syscall.SIGHUP, true}} {
		sigs := make(chan os.Signal, 1)
		ctx, stop := lixSignals(context.Background(), sigs, func(int) {})
		sigs <- c.sig
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatalf("%v: não cancelou", c.sig)
		}
		if got := errors.Is(context.Cause(ctx), errLixBySystem); got != c.system {
			t.Errorf("%v: pelo sistema=%v, quer %v", c.sig, got, c.system)
		}
		stop()
	}
}
