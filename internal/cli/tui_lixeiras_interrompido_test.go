package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

func TestLixBackendExecuteCanceladoNaPreparacaoNaoDizQueODiscoSaiu(t *testing.T) {
	for _, prepErr := range []error{fmt.Errorf("x: %w", lixeiras.ErrIdentity), fmt.Errorf("x: %w", context.Canceled), nil} {
		deps, fp, _ := lixTUIDeps(t, "")
		ctx, cancel := context.WithCancel(context.Background())
		deps.Lixeiras.PrepareBy = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, func(lixeiras.Entry) bool, map[string]bool) (LixPrepared, error) {
			cancel()
			if prepErr != nil {
				return nil, prepErr
			}
			return fp, nil
		}
		be := &lixBackend{deps: deps, lang: deps.diagLang()}
		p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
		_, err := be.Execute(ctx, p.ID)
		if !errors.Is(err, tui.ErrLixInterrupted) || errors.Is(err, tui.ErrLixGone) {
			t.Errorf("prepare=%v: %v", prepErr, err)
		}
		if fp.executed != 0 || (prepErr == nil && !fp.closed) {
			t.Errorf("prepare=%v: executed=%d closed=%v", prepErr, fp.executed, fp.closed)
		}
	}
}

func TestLixBackendExecuteConsultaQueFalhaOuEstouraOPrazo(t *testing.T) {
	for _, prepErr := range []error{fmt.Errorf("x: %w", lixeiras.ErrQuery), fmt.Errorf("x: %w", context.DeadlineExceeded)} {
		deps, _, _ := lixTUIDeps(t, "")
		deps.Lixeiras.PrepareBy = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, func(lixeiras.Entry) bool, map[string]bool) (LixPrepared, error) {
			return nil, prepErr
		}
		be := &lixBackend{deps: deps, lang: deps.diagLang()}
		p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
		_, err := be.Execute(context.Background(), p.ID)
		if !errors.Is(err, tui.ErrLixQuery) || errors.Is(err, tui.ErrLixGone) {
			t.Errorf("%v: %v", prepErr, err)
		}
	}
}

func TestLixBackendResultadoDiscoQueSaiuEInterrompidoAntes(t *testing.T) {
	deps, _, _ := lixTUIDeps(t, "")
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	item := []lixeiras.ItemResult{{Name: "a", Status: lixeiras.StatusSkipped, Reason: lixeiras.LeftGone}}
	r := be.result(&lixeiras.Result{Aborted: "x", Gone: true, Untouched: true, Items: item})
	if r.Kind != tui.ResultError || r.Title != "O disco saiu" || !strings.Contains(strings.Join(r.Lines, "\n"), "Nada foi apagado") || strings.Contains(strings.Join(r.Lines, "\n"), "identidade") {
		t.Errorf("saiu: %+v", r)
	}
	r = be.result(&lixeiras.Result{Interrupted: true, Untouched: true, Items: item})
	if r.Kind != tui.ResultInfo || r.Title != "Interrompido antes de apagar: nada foi apagado" || strings.Contains(strings.Join(r.Lines, "\n"), "parcial") {
		t.Errorf("interrompido: %+v", r)
	}
}

func TestLixBackendDiscoTrocadoNaoEDiscoQueSaiu(t *testing.T) {
	deps, _, _ := lixTUIDeps(t, "")
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	if err := be.openErr(fmt.Errorf("x: %w", lixeiras.ErrIdentity)); !errors.Is(err, tui.ErrLixSwapped) || errors.Is(err, tui.ErrLixGone) {
		t.Errorf("trocado: %v", err)
	}
	if err := be.openErr(fmt.Errorf("x: %w", lixeiras.ErrGone)); !errors.Is(err, tui.ErrLixGone) || errors.Is(err, tui.ErrLixSwapped) {
		t.Errorf("saiu: %v", err)
	}
}
