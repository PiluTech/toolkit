package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/msg"
	"github.com/PiluTech/toolkit/internal/textsafe"
)

// maxPlanRounds é quantas vezes o plano pode mudar entre mostrar e apagar antes de a CLI desistir.
const maxPlanRounds = 3

type limparFlags struct {
	json    bool
	dryRun  bool
	sim     bool
	volume  string
	incluir []string
}

func newLimparCmd(deps Deps) *cobra.Command {
	var f limparFlags
	c := &cobra.Command{
		Use:   "limpar",
		Short: msg.LimparShort,
		Long:  msg.LimparLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLimpar(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), deps, f)
		},
	}
	c.Flags().BoolVar(&f.json, "json", false, msg.FlagLixeirasJSON)
	c.Flags().BoolVar(&f.dryRun, "dry-run", false, msg.FlagLimparDry)
	c.Flags().BoolVar(&f.sim, "sim", false, msg.FlagLimparSim)
	c.Flags().StringVar(&f.volume, "volume", "", msg.FlagLixeirasVolume)
	c.Flags().StringArrayVar(&f.incluir, "incluir", nil, msg.FlagLimparIncluir)
	return c
}

func (d Deps) lixPrepare(ctx context.Context, v lixeiras.Volume, incl map[string]bool) (LixPrepared, error) {
	ld := d.Lixeiras.Deps
	if ld.Runner == nil {
		ld.Runner = d.runner()
	}
	if d.Lixeiras.Prepare != nil {
		return d.Lixeiras.Prepare(ctx, d.GOOS, ld, v, d.Lixeiras.Limits, incl)
	}
	return lixeiras.Prepare(ctx, d.GOOS, ld, v, d.Lixeiras.Limits, incl)
}

type limparVolumeOut struct {
	Volume lixeiras.Volume  `json:"volume"`
	Plan   []lixeiras.Entry `json:"plan"`
	Result *lixeiras.Result `json:"result,omitempty"`
	Err    string           `json:"err,omitempty"`
}

func runLimpar(ctx context.Context, out, errOut io.Writer, deps Deps, f limparFlags) error {
	if ctx == nil {
		ctx = context.Background()
	}
	lang := diagfmt.LangFromEnv(deps.UpdateCheck.env)
	T := func(pt, en, es string) string { return diagfmt.T(lang, pt, en, es) }

	// 1) tudo o que dá para recusar antes de ler qualquer coisa
	if f.sim && f.volume == "" {
		return errors.New(T("--sim só vale junto de --volume (a confirmação sem digitar é por volume)", "--sim only works together with --volume (confirming without typing is per volume)", "--sim solo vale junto con --volume (confirmar sin escribir es por volumen)"))
	}
	incl, err := lixeiras.ParseInclude(f.incluir)
	if err != nil {
		var ie *lixeiras.IncludeError
		if errors.As(err, &ie) {
			return errors.New(includeMsg(ie, lang))
		}
		return err
	}
	if !f.dryRun && !f.sim && !deps.interactive() {
		return errors.New(T("sem terminal para confirmar: nada foi apagado. Use --volume <ponto> --sim, ou --dry-run para só ver o plano", "no terminal to confirm: nothing was deleted. Use --volume <mount> --sim, or --dry-run to only see the plan", "sin terminal para confirmar: no se borró nada. Use --volume <punto> --sim, o --dry-run para solo ver el plan"))
	}

	// 2) leitura (com prazo) e plano do que está marcado
	rctx, cancel := context.WithTimeout(ctx, lixeirasTimeout)
	_, _ = fmt.Fprintln(errOut, msg.LixeirasReading)
	rep := deps.lixeirasCollect(rctx, f.volume)
	cancel()
	if f.volume != "" && len(rep.Volumes) == 0 {
		return fmt.Errorf(msg.LixeirasNoVolume, printable(f.volume))
	}
	var cands []lixeiras.Volume
	for _, vr := range rep.Volumes {
		if vr.Volume.Eligible {
			cands = append(cands, vr.Volume)
		}
	}
	planOut := out
	if f.json {
		planOut = errOut
	}
	var outs []limparVolumeOut
	failed := []string{}
	for _, vr := range rep.Volumes {
		if !vr.Volume.Eligible || vr.Incomplete {
			continue
		}
		sel := lixeiras.Select(vr.Entries, incl)
		if len(sel) == 0 {
			continue
		}
		vo := limparVolumeOut{Volume: vr.Volume, Plan: sel}
		err := limparVolume(ctx, planOut, errOut, deps, f, lang, vr.Volume, cands, incl, sel, &vo)
		if err != nil {
			vo.Err = textsafe.Line(err.Error())
			failed = append(failed, volumeLabel(vr.Volume))
			_, _ = fmt.Fprintf(errOut, "! %s: %s\n", volumeLabel(vr.Volume), textsafe.Line(err.Error()))
		} else if vo.Result != nil && !vo.Result.OK() {
			failed = append(failed, volumeLabel(vr.Volume))
		}
		outs = append(outs, vo)
	}
	if len(outs) == 0 {
		_, _ = fmt.Fprintln(planOut, T("Nada marcado para apagar.", "Nothing marked for deletion.", "Nada marcado para borrar."))
	}
	if f.json {
		b, jerr := json.MarshalIndent(struct {
			DryRun  bool              `json:"dry_run"`
			Volumes []limparVolumeOut `json:"volumes"`
		}{f.dryRun, outs}, "", "  ")
		if jerr != nil {
			return jerr
		}
		_, _ = fmt.Fprintln(out, jsonSafe(string(b)))
	}
	if len(failed) > 0 {
		return fmt.Errorf("%s: %s", T("não terminou por inteiro", "did not finish in full", "no terminó por completo"), strings.Join(failed, ", "))
	}
	return nil
}

func volumeLabel(v lixeiras.Volume) string {
	if v.Label != "" {
		return textsafe.Line(v.Label)
	}
	return textsafe.Line(v.Mount)
}

func includeMsg(e *lixeiras.IncludeError, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	n := textsafe.Line(e.Name)
	switch e.Reason {
	case "so-mostrar":
		return fmt.Sprintf(T("--incluir %q: é só para mostrar e nunca é apagado", "--incluir %q: it is show-only and never deleted", "--incluir %q: es solo para mostrar y nunca se borra"), n)
	case "lixeira":
		return fmt.Sprintf(T("--incluir %q: lixeira não se inclui (as marcadas já entram; sem prova no conteúdo nunca)", "--incluir %q: trash folders are not included (marked ones already are; without proof in the contents, never)", "--incluir %q: las papeleras no se incluyen (las marcadas ya entran; sin prueba en el contenido, nunca)"), n)
	}
	return fmt.Sprintf(T("--incluir %q: não é um resto de sistema da lista (%s)", "--incluir %q: not a system leftover from the list (%s)", "--incluir %q: no es un resto del sistema de la lista (%s)"), n, strings.Join(lixeiras.IncludeNames(), ", "))
}

// limparVolume mostra, confirma e apaga UM volume.
func limparVolume(ctx context.Context, planOut, errOut io.Writer, deps Deps, f limparFlags, lang diagfmt.Lang, v lixeiras.Volume, cands []lixeiras.Volume, incl map[string]bool, shown []lixeiras.Entry, vo *limparVolumeOut) error {
	T := func(pt, en, es string) string { return diagfmt.T(lang, pt, en, es) }
	_, _ = fmt.Fprint(planOut, textsafe.Multiline(lixeiras.PlanText(v, shown, lang)))
	if f.dryRun {
		_, _ = fmt.Fprintln(planOut, T("\n--dry-run: nada foi apagado.", "\n--dry-run: nothing was deleted.", "\n--dry-run: no se borró nada."))
		return nil
	}
	token, ok := lixeiras.ConfirmToken(v, cands)
	if !ok && !f.sim {
		return errors.New(T("não há nome imprimível para confirmar este volume: nada foi apagado", "no printable name to confirm this volume: nothing was deleted", "no hay un nombre imprimible para confirmar este volumen: no se borró nada"))
	}
	rd := bufio.NewReader(deps.stdin()) // um leitor só: o buffer do primeiro prompt não pode engolir a resposta do segundo
	confirm := func() (bool, error) {
		if f.sim {
			return true, nil
		}
		_, _ = fmt.Fprintf(errOut, T("\nDigite o nome do volume (%s) para apagar, ou Enter para cancelar: ", "\nType the volume name (%s) to delete, or Enter to cancel: ", "\nEscriba el nombre del volumen (%s) para borrar, o Enter para cancelar: "), textsafe.Line(token))
		line, err := rd.ReadString('\n')
		if err != nil && line == "" {
			return false, nil
		}
		return strings.TrimRight(line, "\r\n") == token, nil
	}
	if yes, err := confirm(); err != nil || !yes {
		_, _ = fmt.Fprintln(errOut, T("Cancelado: nada foi apagado.", "Cancelled: nothing was deleted.", "Cancelado: no se borró nada."))
		return err
	}
	pctx, cancel := context.WithTimeout(ctx, lixeirasTimeout)
	p, err := deps.lixPrepare(pctx, v, incl)
	cancel()
	if err != nil {
		return err
	}
	defer p.Close()
	// o plano vale por pouco tempo: se a pasta foi trocada ou cresceu muito desde o que foi mostrado, mostra de novo
	fresh := p.Items()
	for round := 0; !lixeiras.SameSelection(shown, fresh); round++ {
		if f.sim || round >= maxPlanRounds {
			return errors.New(T("o plano mudou entre mostrar e apagar: nada foi apagado", "the plan changed between showing and deleting: nothing was deleted", "el plan cambió entre mostrar y borrar: no se borró nada"))
		}
		_, _ = fmt.Fprintln(planOut, T("\nO plano mudou desde o que foi mostrado (pasta trocada ou conteúdo que cresceu). Plano atual:", "\nThe plan changed since what was shown (swapped folder or content that grew). Current plan:", "\nEl plan cambió desde lo mostrado (carpeta cambiada o contenido que creció). Plan actual:"))
		_, _ = fmt.Fprint(planOut, textsafe.Multiline(lixeiras.PlanText(v, fresh, lang)))
		vo.Plan = fresh
		if len(fresh) == 0 {
			return nil
		}
		if yes, err := confirm(); err != nil || !yes {
			_, _ = fmt.Fprintln(errOut, T("Cancelado: nada foi apagado.", "Cancelled: nothing was deleted.", "Cancelado: no se borró nada."))
			return err
		}
		shown = fresh
		if _, err := p.Rescan(ctx); err != nil {
			return err
		}
		fresh = p.Items()
	}
	if len(fresh) == 0 {
		return nil
	}
	// Ctrl+C só vale durante o apagar: para entre itens e mostra o parcial (nos prompts, o Ctrl+C normal do terminal)
	ectx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	res := p.Execute(ectx)
	vo.Result = res
	_, _ = fmt.Fprint(planOut, textsafe.Multiline(lixeiras.ResultText(res, lang)))
	return nil
}
