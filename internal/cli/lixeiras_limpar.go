package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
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
	outra   []string // itens de outra conta ou computador, um nome por vez
}

func newLimparCmd(deps Deps) *cobra.Command {
	var f limparFlags
	h := lixHelpFor(diagfmt.LangFromEnv(deps.UpdateCheck.env))
	c := &cobra.Command{
		Use:   "limpar",
		Short: h.limparShort,
		Long:  h.limparLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLimpar(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), deps, f)
		},
	}
	c.Flags().BoolVar(&f.json, "json", false, h.flagJSON)
	c.Flags().BoolVar(&f.dryRun, "dry-run", false, h.flagDry)
	c.Flags().BoolVar(&f.sim, "sim", false, h.flagSim)
	c.Flags().StringVar(&f.volume, "volume", "", h.flagVolume)
	c.Flags().StringArrayVar(&f.incluir, "incluir", nil, h.flagIncluir)
	c.Flags().StringArrayVar(&f.outra, "outra-conta", nil, h.flagOutra)
	return c
}

func (d Deps) lixPrepare(ctx context.Context, v lixeiras.Volume, incl, chosen map[string]bool) (LixPrepared, error) {
	ld := d.Lixeiras.Deps
	if ld.Runner == nil {
		ld.Runner = d.runner()
	}
	if d.Lixeiras.Prepare != nil {
		return d.Lixeiras.Prepare(ctx, d.GOOS, ld, v, d.Lixeiras.Limits, incl, chosen)
	}
	return lixeiras.Prepare(ctx, d.GOOS, ld, v, d.Lixeiras.Limits, incl, chosen)
}

type limparVolumeOut struct {
	Volume lixeiras.Volume  `json:"volume"`
	Plan   []lixeiras.Entry `json:"plan"`
	// LeftOut: itens de outra conta ou computador que ficaram fora (só saem nomeados com --outra-conta).
	LeftOut []lixeiras.Entry `json:"left_out,omitempty"`
	Result  *lixeiras.Result `json:"result,omitempty"`
	Err     string           `json:"err,omitempty"`
	// Blocked: por que algo NÃO pode ser apagado neste volume (recusa, leitura incompleta, lixeira bloqueada, NTFS no macOS...)
	Blocked []string `json:"blocked,omitempty"`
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
	if len(f.outra) > 0 && f.volume == "" {
		return errors.New(T("--outra-conta só vale junto de --volume (o item é de um volume)", "--outra-conta only works together with --volume (the item belongs to one volume)", "--outra-conta solo vale junto con --volume (el elemento es de un volumen)"))
	}
	if !f.dryRun && !f.sim && !deps.interactive() {
		return errors.New(T("sem terminal para confirmar: nada foi apagado. Use --volume <ponto> --sim, ou --dry-run para só ver o plano", "no terminal to confirm: nothing was deleted. Use --volume <mount> --sim, or --dry-run to only see the plan", "sin terminal para confirmar: no se borró nada. Use --volume <punto> --sim, o --dry-run para solo ver el plan"))
	}

	// 2) leitura (com prazo) e plano do que está marcado
	rctx, cancel := context.WithTimeout(ctx, lixeirasTimeout)
	_, _ = fmt.Fprintln(errOut, msg.LixeirasReading)
	rep := deps.lixeirasCollect(rctx, f.volume)
	cancel()
	if err := missingVolume(rep, f.volume, lang); err != nil {
		return err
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
	in := bufio.NewReader(deps.stdin()) // um leitor só para o comando todo: o buffer de um prompt não pode engolir o do seguinte
	for _, s := range rep.Skipped {
		_, _ = fmt.Fprintf(planOut, "! %s: %s\n", T("não deu para ler", "could not read", "no se pudo leer"), textsafe.Line(s))
	}
	if len(rep.Skipped) > 0 {
		failed = append(failed, T("leitura incompleta", "incomplete read", "lectura incompleta")) // nada de "nada a apagar" com sucesso
	}
	interrupted := false
	for i, vr := range rep.Volumes {
		lines, blocking := lixeiras.Blocked(vr, lang)
		if len(lines) > 0 && (vr.Volume.Eligible || f.volume != "") {
			_, _ = fmt.Fprintf(planOut, "\n%s: %s\n", T("Volume", "Volume", "Volumen"), textsafe.Line(volumeLabel(vr.Volume)))
			for _, ln := range lines {
				_, _ = fmt.Fprintf(planOut, "  ! %s\n", textsafe.Line(ln))
			}
		}
		// pedido por --volume (ou lista incompleta): recusa e problema de leitura saem com código ≠ 0
		if blocking && (f.volume != "" || vr.Incomplete) {
			failed = append(failed, volumeLabel(vr.Volume))
		}
		if !vr.Volume.Eligible || vr.Incomplete {
			if len(lines) > 0 && (f.volume != "" || vr.Volume.Eligible) {
				outs = append(outs, limparVolumeOut{Volume: vr.Volume, Plan: []lixeiras.Entry{}, Blocked: lines})
			}
			continue
		}
		chosen, err := chooseOthers(vr.Entries, f.outra, lang)
		if err != nil {
			return err // antes de preparar qualquer coisa: nada foi apagado
		}
		sel := lixeiras.Select(vr.Entries, incl, chosen)
		vo := limparVolumeOut{Volume: vr.Volume, Plan: sel, Blocked: lines, LeftOut: leftOut(vr.Entries, chosen)}
		if len(sel) == 0 {
			printLeftOut(planOut, deps.GOOS, vr.Volume, vo.LeftOut, lang)
			if len(lines) > 0 || len(vo.LeftOut) > 0 && f.json {
				outs = append(outs, vo)
			}
			continue
		}
		err = limparVolume(ctx, planOut, errOut, in, deps, f, lang, vr.Volume, cands, incl, chosen, sel, &vo)
		if err != nil {
			vo.Err = textsafe.Line(err.Error())
			failed = append(failed, volumeLabel(vr.Volume))
			_, _ = fmt.Fprintf(errOut, "! %s: %s\n", volumeLabel(vr.Volume), textsafe.Line(err.Error()))
		} else if vo.Result != nil && !vo.Result.OK() && !vo.Result.Complete() {
			failed = append(failed, volumeLabel(vr.Volume))
		}
		outs = append(outs, vo)
		if vo.Result != nil && vo.Result.Interrupted {
			interrupted = slices.ContainsFunc(rep.Volumes[i+1:], func(r lixeiras.VolumeReport) bool { return r.Volume.Eligible })
			break // Ctrl+C: não pergunta pelo volume seguinte
		}
	}
	if interrupted {
		_, _ = fmt.Fprintln(errOut, T("Interrompido: os volumes seguintes não foram tocados.", "Interrupted: the following volumes were not touched.", "Interrumpido: los volúmenes siguientes no se tocaron."))
		failed = append(failed, T("interrompido", "interrupted", "interrumpido"))
	}
	if len(outs) == 0 && len(failed) == 0 {
		_, _ = fmt.Fprintln(planOut, T("Nada marcado para apagar (a leitura foi completa).", "Nothing marked for deletion (the read was complete).", "Nada marcado para borrar (la lectura fue completa)."))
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
		return fmt.Sprintf(T("--incluir %q: lixeira não se inclui: a da conta atual já entra; a de outra conta ou computador se nomeia com --outra-conta; sem prova no conteúdo, nunca", "--incluir %q: trash folders are not included: the current account's already is; another account's or computer's is named with --outra-conta; without proof in the contents, never", "--incluir %q: las papeleras no se incluyen: la de la cuenta actual ya entra; la de otra cuenta u ordenador se nombra con --outra-conta; sin prueba en el contenido, nunca"), n)
	}
	return fmt.Sprintf(T("--incluir %q: não é um resto de sistema da lista (%s)", "--incluir %q: not a system leftover from the list (%s)", "--incluir %q: no es un resto del sistema de la lista (%s)"), n, strings.Join(lixeiras.IncludeNames(), ", "))
}

// others devolve os itens do volume que só saem por escolha explícita e podem sair.
func others(entries []lixeiras.Entry) []lixeiras.Entry {
	var out []lixeiras.Entry
	for _, e := range entries {
		if e.Explicit && lixeiras.Markable(e) {
			out = append(out, e)
		}
	}
	return out
}

// chooseOthers traduz os --outra-conta (nome EXATO, como o plano mostra) para as chaves escolhidas. Nome que não bate com
// nenhum item é erro: a pessoa acha que escolheu algo que não está lá.
func chooseOthers(entries []lixeiras.Entry, names []string, l diagfmt.Lang) (map[string]bool, error) {
	chosen := map[string]bool{}
	for _, n := range names {
		if len(n) > 1 && strings.HasPrefix(n, "'") && strings.HasSuffix(n, "'") { // o cmd do Windows entrega as aspas ao programa
			n = n[1 : len(n)-1]
		}
		found := false
		var have []string
		for _, e := range others(entries) {
			have = append(have, lixeiras.ItemName(e))
			if lixeiras.ItemName(e) == n {
				chosen[lixeiras.EntryKey(e)], found = true, true
			}
		}
		if !found {
			list := strings.Join(have, ", ")
			if list == "" {
				list = "-"
			}
			return nil, fmt.Errorf(diagfmt.T(l, "--outra-conta %q: não há item de outra conta com esse nome neste volume (há: %s); nada foi apagado", "--outra-conta %q: no item from another account has that name on this volume (there are: %s); nothing was deleted", "--outra-conta %q: no hay un elemento de otra cuenta con ese nombre en este volumen (hay: %s); no se borró nada"), textsafe.Line(n), list)
		}
	}
	return chosen, nil
}

func leftOut(entries []lixeiras.Entry, chosen map[string]bool) []lixeiras.Entry {
	var out []lixeiras.Entry
	for _, e := range others(entries) {
		if !chosen[lixeiras.EntryKey(e)] {
			out = append(out, e)
		}
	}
	return out
}

// printLeftOut mostra o que ficou fora e o que digitar para incluir cada item.
func printLeftOut(w io.Writer, goos string, v lixeiras.Volume, items []lixeiras.Entry, l diagfmt.Lang) {
	if len(items) == 0 {
		return
	}
	// aspas simples: sh e PowerShell não expandem o $ de $RECYCLE.BIN; o cmd as entrega, e --outra-conta as tira
	arg := func(s string) string {
		s = textsafe.Line(s)
		if strings.ContainsAny(s, "$ ") {
			if goos == "windows" {
				return "'" + strings.ReplaceAll(s, "'", "''") + "'" // PowerShell
			}
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
		return s
	}
	_, _ = fmt.Fprintf(w, "\n%s\n", diagfmt.T(l, "Ficam fora (outra conta ou computador):", "Left out (another account or computer):", "Quedan fuera (otra cuenta u ordenador):"))
	for _, e := range items {
		_, _ = fmt.Fprintf(w, "   - %s · %d %s · %s\n     %s --volume %s --outra-conta %s\n", textsafe.Line(lixeiras.ItemName(e)), e.Items, diagfmt.T(l, "itens", "items", "elementos"),
			diagfmt.Bytes(uint64(max(e.Bytes, 0)), false, l), diagfmt.T(l, "para incluir:", "to include:", "para incluir:"), arg(v.Mount), arg(lixeiras.ItemName(e)))
	}
}

// limparVolume mostra, confirma e apaga UM volume.
func limparVolume(ctx context.Context, planOut, errOut io.Writer, in *bufio.Reader, deps Deps, f limparFlags, lang diagfmt.Lang, v lixeiras.Volume, cands []lixeiras.Volume, incl, chosen map[string]bool, shown []lixeiras.Entry, vo *limparVolumeOut) error {
	T := func(pt, en, es string) string { return diagfmt.T(lang, pt, en, es) }
	_, _ = fmt.Fprint(planOut, textsafe.Multiline(lixeiras.PlanText(v, shown, lang)))
	printLeftOut(planOut, deps.GOOS, v, vo.LeftOut, lang)
	if f.dryRun {
		_, _ = fmt.Fprintln(planOut, T("\n--dry-run: nada foi apagado.", "\n--dry-run: nothing was deleted.", "\n--dry-run: no se borró nada."))
		return nil
	}
	token, ok := lixeiras.ConfirmToken(v, cands)
	if !ok && !f.sim {
		return errors.New(T("não há nome imprimível para confirmar este volume: nada foi apagado", "no printable name to confirm this volume: nothing was deleted", "no hay un nombre imprimible para confirmar este volumen: no se borró nada"))
	}
	confirm := func() (bool, error) {
		if f.sim {
			return true, nil
		}
		_, _ = fmt.Fprintf(errOut, "\n%s "+T("Digite o nome do volume (%s) para apagar, ou Enter para cancelar: ", "Type the volume name (%s) to delete, or Enter to cancel: ", "Escriba el nombre del volumen (%s) para borrar, o Enter para cancelar: "), lixeiras.UndoWarning(lang), textsafe.Line(token))
		line, err := in.ReadString('\n')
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
	p, err := deps.lixPrepare(pctx, v, incl, chosen)
	cancel()
	// explain troca o erro cru por uma frase: Ctrl+C antes de apagar e consulta que falhou não são "o disco saiu"
	explain := func(err error) error {
		switch {
		case ctx.Err() != nil:
			return errors.New(T("interrompido antes de apagar: nada foi apagado", "interrupted before deleting: nothing was deleted", "interrumpido antes de borrar: no se borró nada"))
		case errors.Is(err, lixeiras.ErrGone) || errors.Is(err, fs.ErrNotExist):
			return errors.New(T("o disco saiu: nada foi apagado", "the disk is gone: nothing was deleted", "el disco salió: no se borró nada"))
		case errors.Is(err, lixeiras.ErrQuery) || errors.Is(err, context.DeadlineExceeded):
			return errors.New(T("não consegui conferir o disco agora. Nada foi apagado; tente de novo", "could not check the disk right now. Nothing was deleted; try again", "no pude comprobar el disco ahora. No se borró nada; inténtelo de nuevo"))
		case errors.Is(err, lixeiras.ErrIdentity):
			return errors.New(T("o disco naquele ponto não é o que foi lido (ou não deu para confirmar): nada foi apagado", "the disk at that mount point is not the one that was read (or it could not be confirmed): nothing was deleted", "el disco en ese punto no es el que se leyó (o no se pudo confirmar): no se borró nada"))
		}
		return err
	}
	if err != nil {
		return explain(err)
	}
	defer p.Close()
	if ctx.Err() != nil {
		return explain(ctx.Err())
	}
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
			return explain(err)
		}
		fresh = p.Items()
	}
	if len(fresh) == 0 {
		return nil
	}
	// Ctrl+C só vale durante o apagar: para entre itens e mostra o parcial (nos prompts, o Ctrl+C normal do terminal)
	// (o primeiro Ctrl+C, SIGTERM ou SIGHUP para entre itens; o segundo encerra na hora)
	ectx, stop := deps.lixSignals(ctx)
	defer stop()
	res := p.Execute(ectx)
	res.BySystem = res.Interrupted && errors.Is(context.Cause(ectx), errLixBySystem)
	vo.Result = res
	_, _ = fmt.Fprint(planOut, textsafe.Multiline(lixeiras.ResultText(res, lang)))
	return nil
}
