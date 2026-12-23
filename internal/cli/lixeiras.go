package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/msg"
	"github.com/PiluTech/toolkit/internal/textsafe"
)

// lixeirasCommand é o nome do comando (um só lugar: o nome é provisório).
const lixeirasCommand = "lixeiras"

// LixDeps são os pontos injetáveis do `toolkit lixeiras` (zero = a máquina real, só leitura).
type LixDeps struct {
	// Deps troca o Runner e os leitores de sistema da listagem (zero = os do cli.Deps).
	Deps lixeiras.Deps
	// Collect lê os volumes (nil = lixeiras.Collect).
	Collect func(ctx context.Context, goos string, d lixeiras.Deps, onlyMount string, lim lixeiras.Limits) *lixeiras.Report
	Limits  lixeiras.Limits
	Now     func() time.Time
	// PrepareBy é o Prepare da TUI, em que a tela escolhe entrada por entrada (nil = lixeiras.PrepareBy).
	PrepareBy func(ctx context.Context, goos string, d lixeiras.Deps, v lixeiras.Volume, lim lixeiras.Limits, want func(lixeiras.Entry) bool, chosen map[string]bool) (LixPrepared, error)
	// Signals dá o contexto do apagar (nil = os sinais do processo: o primeiro Ctrl+C/SIGTERM/SIGHUP cancela, o segundo encerra).
	Signals func(parent context.Context) (context.Context, func())
	// Prepare abre o volume e lê o plano de novo (nil = lixeiras.Prepare). Os testes da CLI injetam um falso: o apagar de
	// verdade só roda sobre volumes que o próprio teste criou.
	Prepare func(ctx context.Context, goos string, d lixeiras.Deps, v lixeiras.Volume, lim lixeiras.Limits, include, chosen map[string]bool) (LixPrepared, error)
}

// LixPrepared é o que a CLI usa de um volume preparado (lixeiras.Prepared).
type LixPrepared interface {
	Items() []lixeiras.Entry
	Rescan(ctx context.Context) (bool, error)
	Execute(ctx context.Context) *lixeiras.Result
	Close()
}

// lixeirasTimeout é o prazo da leitura (CLI e, no PR 3, a TUI).
const lixeirasTimeout = 5 * time.Minute

func (d Deps) lixSignals(parent context.Context) (context.Context, func()) {
	if d.Lixeiras.Signals != nil {
		return d.Lixeiras.Signals(parent)
	}
	return notifyLixSignals(parent)
}

func (d Deps) lixeirasCollect(ctx context.Context, onlyMount string) *lixeiras.Report {
	ld := d.Lixeiras.Deps
	if ld.Runner == nil {
		ld.Runner = d.runner()
	}
	if ld.Now == nil {
		ld.Now = d.Lixeiras.Now
	}
	collect := d.Lixeiras.Collect
	if collect == nil {
		collect = lixeiras.Collect
	}
	return collect(ctx, d.GOOS, ld, onlyMount, d.Lixeiras.Limits)
}

type lixeirasFlags struct {
	json   bool
	volume string
}

func newLixeirasCmd(deps Deps) *cobra.Command {
	var f lixeirasFlags
	h := lixHelpFor(diagfmt.LangFromEnv(deps.UpdateCheck.env))
	c := &cobra.Command{
		Use:   lixeirasCommand,
		Short: h.short,
		Long:  h.long,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLixeiras(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), deps, f)
		},
	}
	c.AddCommand(newLimparCmd(deps))
	c.Flags().BoolVar(&f.json, "json", false, h.flagJSON)
	c.Flags().StringVar(&f.volume, "volume", "", h.flagVolume)
	return c
}

func runLixeiras(ctx context.Context, out, errOut io.Writer, deps Deps, f lixeirasFlags) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, lixeirasTimeout)
	defer cancel()
	lang := diagfmt.LangFromEnv(deps.UpdateCheck.env)
	if !f.json {
		_, _ = fmt.Fprintln(errOut, msg.LixeirasReading)
	}
	rep := deps.lixeirasCollect(ctx, f.volume)
	if err := missingVolume(rep, f.volume, lang); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil && errors.Is(err, context.DeadlineExceeded) {
		return errors.New(diagfmt.T(lang, "tempo esgotado", "timed out", "tiempo agotado"))
	}
	if f.json {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, jsonSafe(string(b)))
		return err
	}
	_, err := fmt.Fprint(out, textsafe.Multiline(lixeiras.Text(rep, lang)))
	return err
}

// missingVolume é a recusa do --volume que não veio na leitura. Listagem que falhou não prova que o volume não existe.
func missingVolume(rep *lixeiras.Report, volume string, lang diagfmt.Lang) error {
	if volume == "" || len(rep.Volumes) > 0 {
		return nil
	}
	if len(rep.Skipped) > 0 {
		return fmt.Errorf("%s: %s", diagfmt.T(lang, "não deu para listar os volumes", "could not list the volumes", "no se pudieron listar los volúmenes"), textsafe.Line(strings.Join(rep.Skipped, "; ")))
	}
	return fmt.Errorf(msg.LixeirasNoVolume, printable(volume))
}
