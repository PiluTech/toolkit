package tui

import (
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

// A tela manda ao Plan a leitura que mostra e, como escolha da pessoa, só os itens de outra conta que ela marcou.
func TestLixPlanRecebeALeituraMostradaESoAEscolhaDaPessoa(t *testing.T) {
	info := lixSample()
	info.Read = 7
	info.Volumes[0].Entries[1].Explicit, info.Volumes[0].Entries[1].Marked = true, false
	be := &fakeLix{info: info}
	tab := newLix(t, be, diagfmt.PT)
	for _, k := range []tea.KeyPressMsg{{Code: tea.KeyEnter}, {Code: tea.KeyDown}, {Code: ' ', Text: " "}, {Code: 'p', Text: "p"}} {
		tab.Update(k)
	}
	if !reflect.DeepEqual(be.plans, [][]string{{"e1", "e2"}}) || !reflect.DeepEqual(be.reads, []int{7}) || !reflect.DeepEqual(be.chosen, [][]string{{"e2"}}) {
		t.Errorf("plans=%v reads=%v chosen=%v", be.plans, be.reads, be.chosen)
	}
}
