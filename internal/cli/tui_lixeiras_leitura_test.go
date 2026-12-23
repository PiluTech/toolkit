package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

// drain roda o cmd (e os de um Batch) e devolve as mensagens, sem entregá-las à aba.
func lixDrain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, lixDrain(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

// A leitura que a tela descartou (Esc) não pode virar plano: a marca feita sobre a leitura antiga levaria, como escolhido pela
// pessoa, um item que na leitura nova é de dono não provado.
func TestLixTabLeituraDescartadaNaoViraEscolha(t *testing.T) {
	entry := func(explicit bool) *lixeiras.Report {
		return &lixeiras.Report{OS: "darwin", Volumes: []lixeiras.VolumeReport{{
			Volume: lixeiras.Volume{Mount: "/Volumes/SSD", Label: "SSD", FS: "exfat", Mounted: true, Eligible: true},
			Entries: []lixeiras.Entry{{Raw: "$RECYCLE.BIN", Name: "$RECYCLE.BIN", Pattern: "$RECYCLE.BIN", Category: lixeiras.CatTrash, Origin: lixeiras.OriginWindows,
				DefaultMarked: !explicit, Explicit: explicit, Deletable: true, Kind: "pasta", State: lixeiras.StateOK, Items: 1, Bytes: 10}},
		}}}
	}
	rep := entry(false)
	deps, _ := lixDeps(t, rep, "")
	deps.Lixeiras.Collect = func(context.Context, string, lixeiras.Deps, string, lixeiras.Limits) *lixeiras.Report { return rep }
	var chosen []map[string]bool
	deps.Lixeiras.PrepareBy = func(_ context.Context, _ string, _ lixeiras.Deps, _ lixeiras.Volume, _ lixeiras.Limits, _ func(lixeiras.Entry) bool, c map[string]bool) (LixPrepared, error) {
		chosen = append(chosen, c)
		return &fakePrep{result: &lixeiras.Result{}}, nil
	}
	tab := NewLixeirasTab(context.Background(), deps, tui.Theme{Mono: true, NoMotion: true})
	send := func(msgs []tea.Msg) {
		for _, m := range msgs {
			tab.Update(m)
		}
	}
	press := func(k tea.KeyPressMsg) tea.Cmd { _, cmd := tab.Update(k); return cmd }
	key := func(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

	send(lixDrain(tab.Init()))
	send(lixDrain(press(tea.KeyPressMsg{Code: tea.KeyEnter}))) // abre o disco: a lixeira vazia vem marcada
	rep = entry(true)                                          // agora há $I/$R soltos, sob a mesma chave
	late := lixDrain(press(key('c')))                          // a leitura termina no backend...
	press(tea.KeyPressMsg{Code: tea.KeyEscape})                // ...mas a tela a cancela antes de tratá-la
	send(late)
	press(key('r'))
	view := tab.View(110, 30) + tab.Status()
	for _, r := range "SSD" {
		press(key(r))
	}
	send(lixDrain(press(tea.KeyPressMsg{Code: tea.KeyEnter})))
	for _, c := range chosen {
		if len(c) != 0 {
			t.Errorf("foi como escolhido pela pessoa o que ela não marcou: %v", c)
		}
	}
	if len(chosen) != 0 || !strings.Contains(view, "c para ler de novo") {
		t.Errorf("o plano tinha de ser recusado; prepares=%d\n%s", len(chosen), view)
	}
}

// Plan só vale sobre a ÚLTIMA leitura, mesmo sem nenhum item de outra conta no meio.
func TestLixBackendPlanRecusaLeituraAntiga(t *testing.T) {
	deps, _, _ := lixTUIDeps(t, "")
	be := &lixBackend{deps: deps, lang: deps.diagLang()}
	first, err := be.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := be.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	id := lixeiras.EntryKey(lixReport().Volumes[0].Entries[0])
	if _, err := be.Plan(first.Read, "/Volumes/SSD", []string{id}, nil); !errors.Is(err, tui.ErrLixStale) {
		t.Errorf("leitura antiga: %v", err)
	}
}
