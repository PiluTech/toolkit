package cli

import (
	"context"
	"fmt"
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
		deps.Lixeiras.Prepare = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, map[string]bool) (LixPrepared, error) {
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
	r := be.result(&lixeiras.Result{Aborted: "x", QueryFailed: true, Items: []lixeiras.ItemResult{{Name: "a", Status: lixeiras.StatusSkipped, Reason: lixeiras.LeftQuery}}})
	if r.Kind != tui.ResultError || r.Title != "Não consegui conferir o disco agora" || !strings.Contains(strings.Join(r.Lines, "\n"), "Nada foi apagado; tente de novo") || strings.Contains(strings.Join(r.Lines, "\n"), "identidade") {
		t.Errorf("%+v", r)
	}
}

func TestLimparDiscoQueSaiuNaPreparacao(t *testing.T) {
	for lang, want := range map[string]string{"pt": "o disco saiu: nada foi apagado", "en": "the disk is gone: nothing was deleted", "es": "el disco salió: no se borró nada"} {
		deps, fp, _ := limparSetup(t, lang, false, "")
		deps.Lixeiras.Prepare = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, map[string]bool) (LixPrepared, error) {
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
