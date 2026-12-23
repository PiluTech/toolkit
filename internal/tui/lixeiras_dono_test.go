package tui

import (
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

func lixForeignSample() LixInfo {
	i := lixSample()
	v := &i.Volumes[0]
	v.Entries = []LixEntry{
		{ID: "meu", Name: ".Trashes/501", Category: "lixeira", Origin: "macOS", Items: 1, Bytes: 10, Marked: true, Markable: true},
		{ID: "outro", Name: ".Trashes/502", Category: "lixeira", Origin: "macOS", Items: 1, Bytes: 10, Markable: true, Explicit: true, Tag: "outra conta", Note: "id 502, de outra conta ou computador: só por escolha explícita"},
	}
	return i
}

func planned(be *fakeLix) string {
	be.mu.Lock()
	defer be.mu.Unlock()
	return strings.Join(be.plans[len(be.plans)-1], ",")
}

func TestLixMarcarTudoNaoIncluiOutraConta(t *testing.T) {
	be := &fakeLix{info: lixForeignSample(), plan: lixPlanSample()}
	tab := openSSD(t, be, diagfmt.PT)
	for _, k := range []string{"t", "b"} {
		lkeys(tab, k, "p", "esc")
		if got := planned(be); got != "meu" {
			t.Errorf("%s: plano = %s", k, got)
		}
	}
	lkeys(tab, "down", "space", "p", "esc")
	if got := planned(be); got != "meu,outro" {
		t.Errorf("marcado um a um: plano = %s", got)
	}
	// "marcar tudo" também não o mantém
	lkeys(tab, "t", "p", "esc")
	if got := planned(be); got != "meu" {
		t.Errorf("t depois: %s", got)
	}
}

func TestLixEscolhaDeOutraContaNaoSobreviveANovaLeitura(t *testing.T) {
	be := &fakeLix{info: lixForeignSample(), plan: lixPlanSample()}
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "down", "space", "c", "p", "esc")
	if got := planned(be); got != "meu" {
		t.Errorf("depois de ler de novo (o disco pode ser outro): %s", got)
	}
}

func TestLixOutraContaTemMotivoEAvisoNaConfirmacao(t *testing.T) {
	plan := lixPlanSample()
	plan.Others = "1 de outras contas ou computadores (id 502)."
	be := &fakeLix{info: lixForeignSample(), plan: plan}
	tab := openSSD(t, be, diagfmt.PT)
	lkeys(tab, "down")
	// a etiqueta vem logo depois do nome: nem um nome comprido nem uma tela de 80 colunas a cortam
	if v := lview(tab, 80, 22); !strings.Contains(v, ".Trashes/502 · outra conta") {
		t.Errorf("lista:\n%s", v)
	}
	lkeys(tab, "space", "r")
	if v := lview(tab, 100, 24); !strings.Contains(v, "(id 502)") {
		t.Errorf("confirmação:\n%s", v)
	}
}
