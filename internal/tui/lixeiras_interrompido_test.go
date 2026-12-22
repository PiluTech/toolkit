package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

func lixConfirm(t *testing.T, be *fakeLix, lang diagfmt.Lang) *LixTab {
	t.Helper()
	tab := openSSD(t, be, lang)
	lkeys(tab, "r")
	lixType(tab, "SSD")
	return tab
}

func TestLixErrosDaPreparacaoNosTresIdiomas(t *testing.T) {
	cases := []struct {
		err  error
		want map[diagfmt.Lang]string
	}{
		{ErrLixInterrupted, map[diagfmt.Lang]string{diagfmt.PT: "Interrompido antes de apagar: nada foi apagado", diagfmt.EN: "Interrupted before deleting: nothing was deleted", diagfmt.ES: "Interrumpido antes de borrar: no se borró nada"}},
		{fmt.Errorf("%w: diskutil", ErrLixQuery), map[diagfmt.Lang]string{diagfmt.PT: "Não consegui conferir o disco agora. Nada foi apagado; tente de novo", diagfmt.EN: "Could not check the disk right now. Nothing was deleted; try again", diagfmt.ES: "No pude comprobar el disco ahora. No se borró nada; inténtelo de nuevo"}},
	}
	for _, c := range cases {
		for lang, want := range c.want {
			be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
			be.execFn = func(context.Context, string) (LixExec, error) { return LixExec{}, c.err }
			tab := lixConfirm(t, be, lang)
			_, cmd := tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			msg := startAsync(cmd)
			_, _ = tab.Update(<-msg) // sem a releitura: é a mensagem da própria execução
			if !strings.Contains(tab.notice, want) {
				t.Errorf("%v: aviso %q, quer %q", lang, tab.notice, want)
			}
			if r := tab.Result(); r == nil || strings.Contains(r.Title+strings.Join(r.Lines, " "), "não está mais lá") {
				t.Errorf("%v: faixa %+v", lang, r)
			}
		}
	}
}

func TestLixConsultaQueFalhaSeguidaDeReleituraQueFalhaNaoDizQueSaiu(t *testing.T) {
	for _, info := range []LixInfo{
		{OS: "darwin", Volumes: []LixVolume{{ID: "dev:/dev/disk5s1|", Name: "/dev/disk5s1", Refusal: "não deu para identificar", QueryFailed: true}}},
		{OS: "darwin", Volumes: []LixVolume{{ID: "/Volumes/SSD", Name: "SSD", Refusal: "não deu para abrir", QueryFailed: true}}},
		{OS: "darwin", Skipped: []string{"diskutil list external: saiu com 1"}},
	} {
		be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
		be.execFn = func(context.Context, string) (LixExec, error) {
			be.mu.Lock()
			be.info = info
			be.mu.Unlock()
			return LixExec{}, ErrLixQuery
		}
		tab := lixConfirm(t, be, diagfmt.PT)
		lkeys(tab, "enter")
		if s := tab.Status(); !strings.Contains(s, "Não consegui conferir o disco agora") || strings.Contains(s, "saiu") {
			t.Errorf("%+v: status %q", info, s)
		}
	}
}

// Sinal durante a preparação: não há relatório nem "parou entre os itens".
func TestRunSinalNaPreparacaoNaoCitaRelatorio(t *testing.T) {
	for _, err := range []error{ErrLixInterrupted, ErrLixQuery, errors.New("x")} {
		be := &fakeLix{info: lixSample(), plan: lixPlanSample(), blockRun: make(chan struct{})}
		be.execFn = func(context.Context, string) (LixExec, error) { return LixExec{}, err }
		m, tab := lixModel(t, be, 100, 30)
		runModel(m, lmk(m, "enter"))
		runModel(m, lmk(m, "r"))
		for _, r := range "SSD" {
			runModel(m, lmk(m, string(r)))
		}
		msgs := startAsync(lmk(m, "enter"))
		waitExec(t, be)
		m.Update(signalMsg{sig: syscall.SIGINT})
		m.Update(<-msgs)
		nothing, _, _ := tab.SignalDetail()
		if m.FinalReport() != "" || !nothing {
			t.Errorf("%v: relatório=%q nothing=%v", err, m.FinalReport(), nothing)
		}
	}
}

func TestSignalErrorNosTresIdiomas(t *testing.T) {
	for _, c := range []struct {
		lang             diagfmt.Lang
		head, nothing    string
		report, noReport string
	}{
		{diagfmt.PT, "encerrado por", "nada foi apagado", "relatório parcial mostra o que saiu", "leia os discos de novo"},
		{diagfmt.EN, "closed by", "nothing was deleted", "partial report shows what was removed", "read the disks again"},
		{diagfmt.ES, "cerrado por", "no se borró nada", "informe parcial muestra lo que salió", "lea los discos de nuevo"},
	} {
		e := &SignalError{Signal: syscall.SIGINT, Lang: c.lang, NothingDeleted: true}
		s := e.Error()
		if !strings.HasPrefix(s, c.head) || !strings.Contains(s, c.nothing) || strings.Contains(s, c.report) {
			t.Errorf("%v nada apagado: %q", c.lang, s)
		}
		if s := (&SignalError{Signal: syscall.SIGTERM, Lang: c.lang, Report: "r"}).Error(); !strings.Contains(s, c.report) {
			t.Errorf("%v relatório: %q", c.lang, s)
		}
		for _, e := range []*SignalError{{Signal: syscall.SIGHUP, Lang: c.lang, Report: "r"}, {Signal: syscall.SIGTERM, Lang: c.lang, TimedOut: true}, {Signal: syscall.SIGTERM, Lang: c.lang, Unfinished: true}} {
			if s := e.Error(); !strings.HasPrefix(s, c.head) || !strings.Contains(s, c.noReport) || strings.Contains(s, c.report) {
				t.Errorf("%v: %q", c.lang, s)
			}
		}
	}
}

// A releitura que vem depois de "Interrompido antes de apagar" não troca o aviso, mesmo sem o disco na lista.
func TestLixInterrompidoAntesSeguidoDeReleituraVaziaMantemOAviso(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	be.execFn = func(context.Context, string) (LixExec, error) {
		be.mu.Lock()
		be.info = LixInfo{OS: "darwin"}
		be.mu.Unlock()
		return LixExec{}, ErrLixInterrupted
	}
	tab := lixConfirm(t, be, diagfmt.PT)
	lkeys(tab, "enter")
	if s := tab.Status(); !strings.Contains(s, "Interrompido antes de apagar") || strings.Contains(s, "saiu") {
		t.Errorf("status %q", s)
	}
}

func TestLixDiscoTrocadoNosTresIdiomas(t *testing.T) {
	for lang, want := range map[diagfmt.Lang]string{diagfmt.PT: "não é o que foi lido", diagfmt.EN: "not the one that was read", diagfmt.ES: "no es el que se leyó"} {
		be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
		be.execFn = func(context.Context, string) (LixExec, error) { return LixExec{}, fmt.Errorf("%w: x", ErrLixSwapped) }
		tab := lixConfirm(t, be, lang)
		_, cmd := tab.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		_, _ = tab.Update(<-startAsync(cmd))
		r := tab.Result()
		if r == nil || !strings.Contains(tab.notice, want) {
			t.Fatalf("%v: aviso %q faixa %+v", lang, tab.notice, r)
		}
		all := tab.notice + r.Title + strings.Join(r.Lines, " ")
		for _, gone := range []string{"saiu", "não está mais lá", "is gone", "not there anymore", "salió", "ya no está"} {
			if strings.Contains(all, gone) {
				t.Errorf("%v: diz que sumiu: %q", lang, all)
			}
		}
	}
}

// Disco presente e só recusado não é "saiu da lista (tirado ou desmontado)".
func TestLixReleituraComDiscoRecusadoNaoDizQueSaiu(t *testing.T) {
	be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
	tab := openSSD(t, be, diagfmt.PT)
	info := lixSample()
	info.Volumes[0].Eligible, info.Volumes[0].Refusal = false, "é uma imagem de disco"
	be.info = info
	lkeys(tab, "c")
	if s := tab.Status(); !strings.Contains(s, "é uma imagem de disco") || strings.Contains(s, "saiu da lista") {
		t.Errorf("status %q", s)
	}
}

// O que o resultado diz (nada chamado, terminado por inteiro) chega à saída por sinal.
func TestRunSinalComResultadoLevaUntouchedEComplete(t *testing.T) {
	for _, c := range []struct {
		res                        LixResult
		wantNothing, wantCompleted bool
	}{
		{LixResult{Text: "r", Untouched: true}, true, false},
		{LixResult{Text: "r", Complete: true}, false, true},
		{LixResult{Text: "r"}, false, false},
	} {
		be := &fakeLix{info: lixSample(), plan: lixPlanSample(), blockRun: make(chan struct{})}
		res := c.res
		be.execFn = func(context.Context, string) (LixExec, error) { return LixExec{Result: &res}, nil }
		m, tab := lixModel(t, be, 100, 30)
		runModel(m, lmk(m, "enter"))
		runModel(m, lmk(m, "r"))
		for _, r := range "SSD" {
			runModel(m, lmk(m, string(r)))
		}
		msgs := startAsync(lmk(m, "enter"))
		waitExec(t, be)
		m.Update(signalMsg{sig: syscall.SIGTERM})
		m.Update(<-msgs)
		nothing, completed, _ := tab.SignalDetail()
		if nothing != c.wantNothing || completed != c.wantCompleted || m.FinalReport() != "r" {
			t.Errorf("%+v: nothing=%v completed=%v relatório=%q", c.res, nothing, completed, m.FinalReport())
		}
	}
}

// Consulta que falhou seguida de uma releitura sem o disco é uma ausência só: o aviso não vira "o disco saiu".
func TestLixConsultaQueFalhaSeguidaDeReleituraSemODisco(t *testing.T) {
	outro := lixSample()
	outro.Volumes = outro.Volumes[1:]
	for _, info := range []LixInfo{{OS: "darwin"}, outro} {
		be := &fakeLix{info: lixSample(), plan: lixPlanSample()}
		be.execFn = func(context.Context, string) (LixExec, error) {
			be.mu.Lock()
			be.info = info
			be.mu.Unlock()
			return LixExec{}, ErrLixQuery
		}
		tab := lixConfirm(t, be, diagfmt.PT)
		lkeys(tab, "enter")
		if s := tab.Status(); !strings.Contains(s, "Não consegui conferir o disco agora") || strings.Contains(s, "saiu") {
			t.Errorf("%d discos: status %q", len(info.Volumes), s)
		}
	}
}
