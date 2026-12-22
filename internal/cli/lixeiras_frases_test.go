package cli

import (
	"strings"
	"syscall"
	"testing"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

// Tabela estado -> frase do resultado do apagar. O que se afirma vem do que ACONTECEU (algo saiu? algo ficou? algum Remove
// foi chamado?), nunca da contagem de itens: uma pasta vazia removida conta 0.
func TestLixFraseDoResultadoPorEstado(t *testing.T) {
	done := lixeiras.ItemResult{Name: "a", Status: lixeiras.StatusDone}
	full := lixeiras.ItemResult{Name: "a", Status: lixeiras.StatusDone, RemovedItems: 3}
	part := lixeiras.ItemResult{Name: "b", Status: lixeiras.StatusPartial, Reason: lixeiras.LeftError, RemovedItems: 1}
	skip := lixeiras.ItemResult{Name: "b", Status: lixeiras.StatusSkipped, Reason: lixeiras.LeftError}
	cut := lixeiras.ItemResult{Name: "b", Status: lixeiras.StatusInterrupted, Reason: lixeiras.LeftInterrupted}
	items := func(it ...lixeiras.ItemResult) []lixeiras.ItemResult { return it }

	cases := []struct {
		name  string
		r     lixeiras.Result
		kind  tui.ResultKind
		title string // em pt
	}{
		{"tudo saiu", lixeiras.Result{Items: items(full), RemovedItems: 3, AnyRemoved: true}, tui.ResultOK, "Apagado: 3 itens · 0 B"},
		{"parte saiu", lixeiras.Result{Items: items(full, part), RemovedItems: 4, AnyRemoved: true}, tui.ResultPartial, "Apagado em parte: 4 itens · 0 B; algo ficou"},
		{"só pasta vazia saiu", lixeiras.Result{Items: items(done, skip), AnyRemoved: true}, tui.ResultPartial, "Apagado em parte: algo ficou"},
		{"consulta falhou antes de tudo", lixeiras.Result{Aborted: "x", QueryFailed: true, Untouched: true, Items: items(skip)}, tui.ResultError, "Não consegui conferir o disco agora"},
		{"consulta falhou depois de pasta vazia", lixeiras.Result{Aborted: "x", QueryFailed: true, AnyRemoved: true, Items: items(done, skip)}, tui.ResultError, "Apagado em parte: algo ficou"},
		{"identidade antes de tudo", lixeiras.Result{Aborted: "x", Untouched: true, Items: items(skip)}, tui.ResultError, "Nada foi apagado"},
		{"identidade depois de pasta vazia", lixeiras.Result{Aborted: "x", AnyRemoved: true, Items: items(done, skip)}, tui.ResultError, "Apagado em parte: algo ficou"},
		{"disco saiu", lixeiras.Result{Aborted: "x", Gone: true, Untouched: true, Items: items(skip)}, tui.ResultError, "O disco saiu"},
		{"ctrl+c antes", lixeiras.Result{Interrupted: true, Untouched: true, Items: items(cut)}, tui.ResultInfo, "Interrompido antes de apagar: nada foi apagado"},
		{"sinal antes", lixeiras.Result{Interrupted: true, BySystem: true, Untouched: true, Items: items(cut)}, tui.ResultInfo, "Interrompido antes de apagar: nada foi apagado"},
		{"sinal no meio", lixeiras.Result{Interrupted: true, BySystem: true, AnyRemoved: true, RemovedItems: 3, Items: items(full, cut)}, tui.ResultPartial, "Apagado em parte: 3 itens · 0 B; algo ficou"},
		{"ctrl+c depois de pasta vazia", lixeiras.Result{Interrupted: true, AnyRemoved: true, Items: items(done, cut)}, tui.ResultPartial, "Apagado em parte: algo ficou"},
		{"ctrl+c quando já tinha terminado", lixeiras.Result{Interrupted: true, AnyRemoved: true, RemovedItems: 3, Items: items(full)}, tui.ResultOK, "Apagado: 3 itens · 0 B"},
		{"todo apagar falhou", lixeiras.Result{Items: items(skip)}, tui.ResultError, "Nada foi apagado"},
		{"já não existia", lixeiras.Result{Untouched: true, Items: items(done)}, tui.ResultInfo, "Nada foi apagado: já não havia o que apagar"},
	}
	nothing := map[diagfmt.Lang]string{diagfmt.PT: "nada foi apagado", diagfmt.EN: "nothing was deleted", diagfmt.ES: "no se borró nada"}
	left := map[diagfmt.Lang]string{diagfmt.PT: "algo ficou", diagfmt.EN: "something was left", diagfmt.ES: "algo quedó"}
	midway := map[diagfmt.Lang][]string{
		diagfmt.PT: {"no meio", "o resto", "parcial"},
		diagfmt.EN: {"midway", "the rest", "partial"},
		diagfmt.ES: {"a mitad", "el resto", "parcial"},
	}
	deps, _, _ := lixTUIDeps(t, "")
	for _, c := range cases {
		for _, lang := range []diagfmt.Lang{diagfmt.PT, diagfmt.EN, diagfmt.ES} {
			r := c.r
			be := &lixBackend{deps: deps, lang: lang}
			out := be.result(&r)
			if lang == diagfmt.PT && (out.Title != c.title || out.Kind != c.kind) {
				t.Errorf("%s: título %q tipo %v, quer %q %v", c.name, out.Title, out.Kind, c.title, c.kind)
			}
			strip := strings.ToLower(out.Title + "\n" + strings.Join(out.Lines, "\n"))
			// só as frases do VOLUME: a linha de cada item ("  [--] b: ...") fala daquela pasta
			var vol []string
			for _, ln := range strings.Split(lixeiras.ResultText(&r, lang), "\n") {
				if !strings.HasPrefix(ln, "  [") {
					vol = append(vol, ln)
				}
			}
			report := strings.ToLower(strings.Join(vol, "\n"))
			se := strings.ToLower((&tui.SignalError{Signal: syscall.SIGTERM, Lang: lang, Report: report, NothingDeleted: out.Untouched, Completed: out.Complete}).Error())
			for where, s := range map[string]string{"faixa": strip, "relatório": report, "saída por sinal": se} {
				if r.Removed() && strings.Contains(s, nothing[lang]) {
					t.Errorf("%s/%v/%s: diz que nada foi apagado e algo saiu: %q", c.name, lang, where, s)
				}
				if r.Untouched || r.Complete() {
					for _, w := range midway[lang] {
						if strings.Contains(s, w) {
							t.Errorf("%s/%v/%s: fala em %q sem ter havido meio: %q", c.name, lang, where, w, s)
						}
					}
				}
				if r.Complete() && strings.Contains(s, left[lang]) {
					t.Errorf("%s/%v/%s: diz que algo ficou e nada ficou: %q", c.name, lang, where, s)
				}
			}
			if r.Untouched && r.Interrupted && !strings.Contains(se, nothing[lang]) {
				t.Errorf("%s/%v: saída por sinal %q", c.name, lang, se)
			}
		}
	}
}
