package cli

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

func TestLimparCanceladoOuConsultaQueFalhaNaPreparacao(t *testing.T) {
	for _, c := range []struct {
		lang      string
		cancelled bool
		want      string
	}{
		{"pt", true, "interrompido antes de apagar: nada foi apagado"},
		{"en", true, "interrupted before deleting: nothing was deleted"},
		{"es", true, "interrumpido antes de borrar: no se borró nada"},
		{"pt", false, "não consegui conferir o disco agora. Nada foi apagado; tente de novo"},
		{"en", false, "could not check the disk right now. Nothing was deleted; try again"},
		{"es", false, "no pude comprobar el disco ahora. No se borró nada; inténtelo de nuevo"},
	} {
		deps, fp, _ := limparSetup(t, c.lang, false, "")
		ctx, cancel := context.WithCancel(context.Background())
		deps.Lixeiras.Prepare = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, map[string]bool, map[string]bool) (LixPrepared, error) {
			if c.cancelled {
				cancel()
				return nil, fmt.Errorf("x: %w", context.Canceled)
			}
			return nil, fmt.Errorf("x: %w", lixeiras.ErrQuery)
		}
		var out, errb strings.Builder
		root := NewRootCmdWith(&out, &errb, deps)
		root.SetArgs([]string{"lixeiras", "limpar", "--no-update-check", "--volume", "/Volumes/SSD", "--sim"})
		err := root.ExecuteContext(ctx)
		cancel()
		if err == nil || !strings.Contains(errb.String(), c.want) || fp.executed != 0 {
			t.Errorf("%s cancelado=%v: err=%v stderr=%q", c.lang, c.cancelled, err, errb.String())
		}
	}
}

func TestLixResultadoComConsultaQueFalhou(t *testing.T) {
	deps, _, _ := lixTUIDeps(t, "")
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	r := be.result(&lixeiras.Result{Aborted: "x", QueryFailed: true, Untouched: true, Items: []lixeiras.ItemResult{{Name: "a", Status: lixeiras.StatusSkipped, Reason: lixeiras.LeftQuery}}})
	if r.Kind != tui.ResultError || r.Title != "Não consegui conferir o disco agora" || !strings.Contains(strings.Join(r.Lines, "\n"), "Nada foi apagado; tente de novo") || strings.Contains(strings.Join(r.Lines, "\n"), "identidade") {
		t.Errorf("%+v", r)
	}
}

func TestLimparDiscoQueSaiuNaPreparacao(t *testing.T) {
	for lang, want := range map[string]string{"pt": "o disco saiu: nada foi apagado", "en": "the disk is gone: nothing was deleted", "es": "el disco salió: no se borró nada"} {
		deps, fp, _ := limparSetup(t, lang, false, "")
		deps.Lixeiras.Prepare = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, map[string]bool, map[string]bool) (LixPrepared, error) {
			return nil, fmt.Errorf("x: %w", lixeiras.ErrGone)
		}
		var out, errb strings.Builder
		root := NewRootCmdWith(&out, &errb, deps)
		root.SetArgs([]string{"lixeiras", "limpar", "--no-update-check", "--volume", "/Volumes/SSD", "--sim"})
		if err := root.Execute(); err == nil || !strings.Contains(errb.String(), want) || fp.executed != 0 {
			t.Errorf("%s: err=%v stderr=%q", lang, err, errb.String())
		}
	}
}

func TestLimparDiscoTrocadoNaPreparacao(t *testing.T) {
	for lang, want := range map[string]string{"pt": "não é o que foi lido", "en": "not the one that was read", "es": "no es el que se leyó"} {
		deps, fp, _ := limparSetup(t, lang, false, "")
		deps.Lixeiras.Prepare = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, map[string]bool, map[string]bool) (LixPrepared, error) {
			return nil, fmt.Errorf("x: %w", lixeiras.ErrIdentity)
		}
		_, errOut, err := runLimparCmd(t, deps, "--sim", "--volume", "/Volumes/SSD")
		if err == nil || !strings.Contains(errOut, want) || fp.executed != 0 {
			t.Errorf("%s: err=%v stderr=%q", lang, err, errOut)
		}
	}
}

// Ctrl+C que chega com o último volume já terminado não vira "não terminou por inteiro" nem promete "outros volumes".
func TestLimparInterrupcaoDepoisDeTerminar(t *testing.T) {
	deps, fp, _ := limparSetup(t, "", false, "")
	fp.result.Interrupted = true
	out, errOut, err := runLimparCmd(t, deps, "--sim", "--volume", "/Volumes/SSD")
	if err != nil || strings.Contains(errOut, "outros volumes") || strings.Contains(out, "parcial") {
		t.Errorf("err=%v stderr=%q\n%s", err, errOut, out)
	}
}

// Listagem que falhou não é "esse volume não existe".
func TestVolumePedidoComListagemQueFalhou(t *testing.T) {
	for _, args := range [][]string{{"lixeiras", "--no-update-check", "--volume", "/Volumes/SSD"}, {"lixeiras", "limpar", "--no-update-check", "--sim", "--volume", "/Volumes/SSD"}} {
		deps, fp, _ := limparSetup(t, "", false, "")
		setReport(t, &deps, &lixeiras.Report{OS: "darwin", Skipped: []string{"diskutil list external: saiu com 1"}})
		var out, errb bytes.Buffer
		root := NewRootCmdWith(&out, &errb, deps)
		root.SetArgs(args)
		err := root.Execute()
		all := out.String() + errb.String()
		if err != nil {
			all += err.Error()
		}
		if err == nil || !strings.Contains(all, "diskutil list external") || strings.Contains(all, "nenhum volume") || fp.executed != 0 {
			t.Errorf("%v: err=%v\n%s", args, err, all)
		}
	}
}

// Disco tirado antes de abrir pode falhar já no caminho (fs.ErrNotExist): a CLI diz o mesmo que a TUI.
func TestLimparPontoDeMontagemQueSumiu(t *testing.T) {
	deps, fp, _ := limparSetup(t, "", false, "")
	deps.Lixeiras.Prepare = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, map[string]bool, map[string]bool) (LixPrepared, error) {
		return nil, &fs.PathError{Op: "lstat", Path: "/Volumes/SSD", Err: fs.ErrNotExist}
	}
	_, errOut, err := runLimparCmd(t, deps, "--sim", "--volume", "/Volumes/SSD")
	if err == nil || !strings.Contains(errOut, "o disco saiu: nada foi apagado") || fp.executed != 0 {
		t.Errorf("err=%v stderr=%q", err, errOut)
	}
}
