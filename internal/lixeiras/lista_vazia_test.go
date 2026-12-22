package lixeiras

import (
	"context"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/exec/exectest"
)

// `diskutil list external` válido e sem nenhum disco já aconteceu com o disco ligado: antes de afirmar "nenhum disco", uma
// (e só uma) nova consulta.
func TestCollectListaVaziaConsultaDeNovo(t *testing.T) {
	info := macInfo(Dict{"MountPoint": "/Volumes/SSD"})
	for _, c := range []struct {
		name           string
		lists          []exectest.Reply
		volumes, asked int
		skipped        bool
	}{
		{"vazia e depois presente", []exectest.Reply{listEmpty(), listPresent()}, 1, 2, false},
		{"vazia duas vezes", []exectest.Reply{listEmpty(), listEmpty(), listPresent()}, 0, 2, false},
		{"vazia e depois erro", []exectest.Reply{listEmpty(), exectest.Exit(1, "")}, 0, 2, true},
		{"com disco: uma consulta só", []exectest.Reply{listPresent()}, 1, 1, false},
	} {
		f := seqRunner(t, info, c.lists...)
		r := Collect(context.Background(), "darwin", Deps{Runner: f}, "", Limits{})
		if len(r.Volumes) != c.volumes || count(f, macListExt) != c.asked || (len(r.Skipped) > 0) != c.skipped {
			t.Errorf("%s: %d volumes, %d consultas, skipped=%v", c.name, len(r.Volumes), count(f, macListExt), r.Skipped)
		}
	}
}

// Cancelado na pausa: a leitura não afirma "nenhum disco".
func TestCollectListaVaziaCanceladaNaPausa(t *testing.T) {
	f := seqRunner(t, macInfo(nil), listEmpty(), listPresent())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var r exec.Runner = pauseCanceler{f, cancel}
	rep := Collect(ctx, "darwin", Deps{Runner: r}, "", Limits{})
	if len(rep.Volumes) != 0 || !strings.Contains(strings.Join(rep.Skipped, " "), "cancelado") || count(f, macListExt) != 1 {
		t.Errorf("volumes=%d skipped=%v consultas=%d", len(rep.Volumes), rep.Skipped, count(f, macListExt))
	}
}

type cancelNaHora struct {
	exec.Runner
	cancel context.CancelFunc
}

func (c cancelNaHora) Run(ctx context.Context, cmd exec.Cmd) (exec.Result, error) {
	res, err := c.Runner.Run(ctx, cmd)
	if cmd.String() == macListExt {
		c.cancel()
	}
	return res, err
}

// Cancelado junto com a resposta vazia: também não se afirma "nenhum disco".
func TestCollectListaVaziaCanceladaNaResposta(t *testing.T) {
	f := seqRunner(t, macInfo(nil), listEmpty(), listPresent())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rep := Collect(ctx, "darwin", Deps{Runner: cancelNaHora{f, cancel}}, "", Limits{})
	if !strings.Contains(strings.Join(rep.Skipped, " "), "cancelado") || count(f, macListExt) != 1 {
		t.Errorf("skipped=%v consultas=%d", rep.Skipped, count(f, macListExt))
	}
}
