package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/textsafe"
	"github.com/PiluTech/toolkit/internal/tui"
)

// NewLixeirasTab monta a aba "Lixeiras de discos externos" da TUI sobre as MESMAS funções do `toolkit lixeiras limpar`
// (lixeiras.Collect, Prepare, Rescan e Execute): a aba não apaga nada por conta própria nem afrouxa portão nenhum. Exportada
// só para os testes de ponta a ponta (a montagem real é a do tuiAreas).
func NewLixeirasTab(ctx context.Context, deps Deps, th tui.Theme) tui.Tab {
	return newLixeirasTab(ctx, deps, th)
}

func newLixeirasTab(ctx context.Context, deps Deps, th tui.Theme) tui.Tab {
	return tui.NewLixTab(ctx, &lixBackend{deps: deps, lang: deps.diagLang()}, th, deps.diagLang())
}

// lixBackend implementa tui.LixBackend. Guarda a última leitura (para o Plan formatar sem tocar em disco) e os planos
// mostrados, por ID opaco: só o plano EXIBIDO é executável, uma vez (a confirmação chama Execute(ID) e os demais são
// descartados).
type lixBackend struct {
	deps Deps
	lang diagfmt.Lang

	mu       sync.Mutex
	rep      *lixeiras.Report
	read     int // número da leitura em rep
	prepared map[string]*lixPlanned
	nextID   int
}

type lixPlanned struct {
	vol    lixeiras.Volume
	keys   map[string]bool // EntryKey das entradas escolhidas
	chosen map[string]bool // dentre elas, as de outra conta ou computador que a pessoa marcou
	shown  []lixeiras.Entry
	rounds int
}

// maxLixPlanned limita os planos guardados (preparações abandonadas).
const maxLixPlanned = 16

func (b *lixBackend) T(pt, en, es string) string { return diagfmt.T(b.lang, pt, en, es) }

func lixVolID(v lixeiras.Volume) string {
	if v.Mount != "" {
		return v.Mount
	}
	return "dev:" + v.Device + "|" + v.UUID
}

func (b *lixBackend) Load(ctx context.Context) (tui.LixInfo, error) {
	rctx, cancel := context.WithTimeout(ctx, lixeirasTimeout)
	defer cancel()
	rep := b.deps.lixeirasCollect(rctx, "")
	if err := ctx.Err(); err != nil {
		return tui.LixInfo{}, err // cancelada (Esc): a leitura parcial é descartada
	}
	if err := rctx.Err(); err != nil {
		return tui.LixInfo{}, errors.New(b.T("tempo esgotado", "timed out", "tiempo agotado"))
	}
	b.mu.Lock()
	b.rep = rep
	b.read++
	read := b.read
	b.mu.Unlock()

	var cands []lixeiras.Volume
	for _, vr := range rep.Volumes {
		if vr.Volume.Eligible {
			cands = append(cands, vr.Volume)
		}
	}
	info := tui.LixInfo{Read: read, OS: printable(rep.OS)}
	for _, s := range rep.Skipped {
		info.Skipped = append(info.Skipped, textsafe.Line(s))
	}
	for _, vr := range rep.Volumes {
		info.Volumes = append(info.Volumes, b.volume(vr, cands))
	}
	return info, nil
}

func (b *lixBackend) volume(vr lixeiras.VolumeReport, cands []lixeiras.Volume) tui.LixVolume {
	v := vr.Volume
	var parts []string
	for _, p := range []string{strings.ToUpper(textsafe.Line(v.FS)), textsafe.Line(v.Bus), textsafe.Line(v.Disk)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if v.ReadOnly {
		parts = append(parts, b.T("somente leitura", "read-only", "solo lectura"))
	}
	out := tui.LixVolume{ID: lixVolID(v), Name: lixeiras.VolumeName(v), Detail: strings.Join(parts, " · "), Eligible: v.Eligible, QueryFailed: v.QueryFailed(), Incomplete: vr.Incomplete, Err: textsafe.Line(vr.Err)}
	if !v.Eligible {
		out.Refusal = lixeiras.RefusalText(v.Refusal, b.lang)
		return out
	}
	out.Token, out.TokenOK = lixeiras.ConfirmToken(v, cands)
	for _, n := range vr.Notes {
		if n.Code == lixeiras.NoteNone {
			continue
		}
		out.Notes = append(out.Notes, lixeiras.NoteText(n.Code, b.lang))
	}
	for _, e := range vr.Entries {
		le := tui.LixEntry{ID: lixeiras.EntryKey(e), Name: lixeiras.ItemName(e), Explicit: e.Explicit, Category: lixeiras.CategoryText(e.Category, b.lang), Origin: lixeiras.OriginText(e.Origin),
			Items: e.Items, Bytes: uint64(max(e.Bytes, 0)), Truncated: e.Truncated, Markable: lixeiras.Markable(e)}
		le.Marked = le.Markable && e.DefaultMarked
		if e.Explicit {
			le.Tag = b.T("outra conta", "other account", "otra cuenta")
			if e.Owner == "" {
				le.Tag = b.T("dono não provado", "owner not proven", "dueño no probado")
			}
		}
		switch {
		case !le.Markable || e.Explicit:
			le.Note = lixeiras.EntryNote(e, b.lang)
		case e.NotFollowed > 0:
			le.Note = fmt.Sprintf(b.T("%d link(s)/itens especiais: só o próprio link sai", "%d link(s)/special item(s): only the link itself goes", "%d enlace(s)/elementos especiales: solo sale el propio enlace"), e.NotFollowed)
		}
		out.Entries = append(out.Entries, le)
	}
	return out
}

func (b *lixBackend) find(volID string) (lixeiras.VolumeReport, bool) {
	if b.rep == nil {
		return lixeiras.VolumeReport{}, false
	}
	for _, vr := range b.rep.Volumes {
		if lixVolID(vr.Volume) == volID {
			return vr, true
		}
	}
	return lixeiras.VolumeReport{}, false
}

func (b *lixBackend) store(p *lixPlanned) string {
	if b.prepared == nil || len(b.prepared) >= maxLixPlanned {
		b.prepared = map[string]*lixPlanned{}
	}
	b.nextID++
	id := fmt.Sprintf("plano-lix-%d", b.nextID)
	b.prepared[id] = p
	return id
}

func (b *lixBackend) take(id string) *lixPlanned {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.prepared[id]
	b.prepared = nil
	return p
}

func (b *lixBackend) plan(p *lixPlanned, cands []lixeiras.Volume) tui.LixPlan {
	var items int
	var bytes int64
	for _, e := range p.shown {
		items += e.Items
		bytes += e.Bytes
	}
	token, ok := lixeiras.ConfirmToken(p.vol, cands)
	out := tui.LixPlan{Text: textsafe.Multiline(lixeiras.PlanText(p.vol, p.shown, b.lang)), Entries: len(p.shown), Items: items, Bytes: uint64(max(bytes, 0)),
		Volume: lixeiras.VolumeName(p.vol), Token: token, TokenOK: ok, Others: lixeiras.OthersText(p.shown, b.lang)}
	out.ID = b.store(p)
	return out
}

func (b *lixBackend) candidates() []lixeiras.Volume {
	var cands []lixeiras.Volume
	if b.rep != nil {
		for _, vr := range b.rep.Volumes {
			if vr.Volume.Eligible {
				cands = append(cands, vr.Volume)
			}
		}
	}
	return cands
}

// Plan formata o plano do que foi marcado a partir da última leitura (nenhum disco é tocado aqui).
// chosenIDs são os itens de outra conta ou computador que a pessoa marcou na tela: só eles contam como escolhidos.
func (b *lixBackend) Plan(read int, volID string, entryIDs, chosenIDs []string) (tui.LixPlan, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if read != b.read {
		return tui.LixPlan{}, tui.ErrLixStale
	}
	vr, ok := b.find(volID)
	if !ok || !vr.Volume.Eligible || vr.Incomplete {
		return tui.LixPlan{}, tui.ErrLixGone
	}
	keys := map[string]bool{}
	for _, id := range entryIDs {
		keys[id] = true
	}
	shown := lixeiras.SelectBy(vr.Entries, func(e lixeiras.Entry) bool { return keys[lixeiras.EntryKey(e)] })
	if len(shown) == 0 {
		return tui.LixPlan{}, errors.New(b.T("nada marcado que dê para apagar", "nothing marked that can be deleted", "nada marcado que se pueda borrar"))
	}
	person := map[string]bool{}
	for _, id := range chosenIDs {
		person[id] = true
	}
	chosen := map[string]bool{}
	for _, e := range shown {
		if k := lixeiras.EntryKey(e); e.Explicit {
			if !person[k] {
				return tui.LixPlan{}, tui.ErrLixStale
			}
			chosen[k] = true
		}
	}
	return b.plan(&lixPlanned{vol: vr.Volume, keys: keys, chosen: chosen, shown: shown}, b.candidates()), nil
}

func (d Deps) lixPrepareBy(ctx context.Context, v lixeiras.Volume, want func(lixeiras.Entry) bool, chosen map[string]bool) (LixPrepared, error) {
	ld := d.Lixeiras.Deps
	if ld.Runner == nil {
		ld.Runner = d.runner()
	}
	if d.Lixeiras.PrepareBy != nil {
		return d.Lixeiras.PrepareBy(ctx, d.GOOS, ld, v, d.Lixeiras.Limits, want, chosen)
	}
	return lixeiras.PrepareBy(ctx, d.GOOS, ld, v, d.Lixeiras.Limits, want, chosen)
}

// Execute faz o que a CLI faz depois da confirmação: abre o volume (identidade no descritor e reconsulta ao sistema), lê o
// plano de novo e o compara com o que foi mostrado. Se mudou, devolve o plano novo (nada foi apagado) para a tela mostrar de
// novo. Se não, apaga com Execute do pacote, que refaz o portão e a identidade antes de cada pasta.
func (b *lixBackend) Execute(ctx context.Context, planID string) (tui.LixExec, error) {
	pl := b.take(planID)
	if pl == nil {
		return tui.LixExec{}, tui.ErrLixNoPlan
	}
	pctx, cancel := context.WithTimeout(ctx, lixeirasTimeout)
	p, err := b.deps.lixPrepareBy(pctx, pl.vol, func(e lixeiras.Entry) bool { return pl.keys[lixeiras.EntryKey(e)] }, pl.chosen)
	cancel()
	// Ctrl+C ou sinal durante a preparação: seja o que for que ela devolveu, o apagar não começou (p só vale sem erro)
	if ctx.Err() != nil {
		if err == nil {
			p.Close()
		}
		return tui.LixExec{}, tui.ErrLixInterrupted
	}
	if err != nil {
		return tui.LixExec{}, b.openErr(err)
	}
	defer p.Close()
	fresh := p.Items()
	if !lixeiras.SameSelection(pl.shown, fresh) {
		if pl.rounds+1 >= maxPlanRounds {
			return tui.LixExec{}, errors.New(b.T("o plano mudou várias vezes entre mostrar e apagar: nada foi apagado", "the plan changed several times between showing and deleting: nothing was deleted", "el plan cambió varias veces entre mostrar y borrar: no se borró nada"))
		}
		if len(fresh) == 0 {
			return tui.LixExec{}, errors.New(b.T("o plano mudou e não há mais nada marcado para apagar: nada foi apagado", "the plan changed and nothing is left marked for deletion: nothing was deleted", "el plan cambió y ya no queda nada marcado para borrar: no se borró nada"))
		}
		np := &lixPlanned{vol: pl.vol, keys: pl.keys, chosen: pl.chosen, shown: fresh, rounds: pl.rounds + 1}
		b.mu.Lock()
		plan := b.plan(np, b.candidates())
		b.mu.Unlock()
		return tui.LixExec{Changed: &plan}, nil
	}
	if len(fresh) == 0 {
		return tui.LixExec{}, errors.New(b.T("nada marcado que dê para apagar", "nothing marked that can be deleted", "nada marcado que se pueda borrar"))
	}
	// Sem tratador de sinais próprio: o tui.Run cuida deles (cancela o ctx da aba, com a causa tui.ErrLixSignal) e engole os seguintes
	// até o prazo; encerrar daqui com a tela aberta deixaria o terminal em alt-screen/raw.
	res := p.Execute(ctx)
	res.BySystem = res.Interrupted && errors.Is(context.Cause(ctx), tui.ErrLixSignal)
	return tui.LixExec{Result: b.result(res)}, nil
}

// openErr traduz a falha de abrir o volume: disco que saiu vira ErrLixGone; outro disco no lugar, ErrLixSwapped; consulta que
// falhou ou estourou o prazo, ErrLixQuery (nada foi apagado em nenhum dos três).
func (b *lixBackend) openErr(err error) error {
	msg := textsafe.Line(err.Error())
	if errors.Is(err, lixeiras.ErrQuery) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %s", tui.ErrLixQuery, msg)
	}
	// ErrGone também é ErrIdentity: a ausência é decidida primeiro
	if errors.Is(err, lixeiras.ErrGone) || errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", tui.ErrLixGone, msg)
	}
	if errors.Is(err, lixeiras.ErrIdentity) || errors.Is(err, lixeiras.ErrNotCandidate) || errors.Is(err, lixeiras.ErrMountLink) {
		return fmt.Errorf("%w: %s", tui.ErrLixSwapped, msg)
	}
	return errors.New(msg)
}

// result resume o relatório do pacote para a faixa de resultado e guarda o texto inteiro.
func (b *lixBackend) result(r *lixeiras.Result) *tui.LixResult {
	l := b.lang
	T := b.T
	out := &tui.LixResult{Text: lixeiras.ResultText(r, l), Untouched: r.Untouched, Complete: r.Complete()}
	size := diagfmt.Bytes(uint64(max(r.RemovedBytes, 0)), false, l)
	// as frases saem do que ACONTECEU (algo saiu? algo ficou? algum Remove foi chamado?), nunca só da contagem de itens
	switch {
	case r.Complete() && !r.Removed():
		out.Kind = tui.ResultInfo
		out.Title = T("Nada foi apagado: já não havia o que apagar", "Nothing was deleted: there was nothing left to delete", "No se borró nada: ya no había qué borrar")
	case r.OK() || r.Complete():
		out.Kind = tui.ResultOK
		out.Title = fmt.Sprintf(T("Apagado: %d itens · %s", "Deleted: %d items · %s", "Borrado: %d elementos · %s"), r.RemovedItems, size)
	case r.RemovedItems > 0:
		out.Kind = tui.ResultPartial
		out.Title = fmt.Sprintf(T("Apagado em parte: %d itens · %s; algo ficou", "Partly deleted: %d items · %s; something was left", "Borrado en parte: %d elementos · %s; algo quedó"), r.RemovedItems, size)
	case r.Removed():
		out.Kind = tui.ResultPartial
		out.Title = T("Apagado em parte: algo ficou", "Partly deleted: something was left", "Borrado en parte: algo quedó")
	default:
		out.Kind = tui.ResultError
		out.Title = T("Nada foi apagado", "Nothing was deleted", "No se borró nada")
	}
	if r.Interrupted && r.Untouched && !r.Complete() {
		out.Kind = tui.ResultInfo
		out.Title = T("Interrompido antes de apagar: nada foi apagado", "Interrupted before deleting: nothing was deleted", "Interrumpido antes de borrar: no se borró nada")
		out.Lines = []string{T("Relatório inteiro na tela (Esc volta).", "Full report on screen (Esc goes back).", "Informe completo en pantalla (Esc vuelve).")}
		return out
	}
	switch {
	case r.Interrupted && r.Complete():
		out.Lines = append(out.Lines, T("A interrupção chegou com o apagar já terminado: nada ficou.", "The interruption came after the deletion had finished: nothing was left.", "La interrupción llegó con el borrado ya terminado: no quedó nada."))
	case r.Interrupted:
		out.Kind = tui.ResultPartial
		if r.BySystem {
			out.Lines = append(out.Lines, T("Interrompido pelo sistema: o relatório mostra o parcial.", "Interrupted by the system: the report shows the partial result.", "Interrumpido por el sistema: el informe muestra el parcial."))
		} else {
			out.Lines = append(out.Lines, T("Interrompido (Ctrl+C): o relatório mostra o parcial.", "Interrupted (Ctrl+C): the report shows the partial result.", "Interrumpido (Ctrl+C): el informe muestra el parcial."))
		}
	}
	if r.Measured {
		out.Lines = append(out.Lines, fmt.Sprintf(T("Espaço livre medido: %s → %s (no APFS o livre pode subir menos ou depois)", "Measured free space: %s → %s (on APFS it may rise less or later)", "Espacio libre medido: %s → %s (en APFS puede subir menos o después)"),
			diagfmt.Bytes(r.FreeBefore, false, l), diagfmt.Bytes(r.FreeAfter, false, l)))
	} else {
		out.Lines = append(out.Lines, T("Não deu para medir o espaço livre: nada se afirma sobre o espaço liberado.", "Could not measure free space: nothing is claimed about the space freed.", "No se pudo medir el espacio libre: no se afirma nada sobre el espacio liberado."))
	}
	if r.Gone {
		out.Kind = tui.ResultError
		out.Title = T("O disco saiu", "The disk is gone", "El disco salió")
		out.Lines = []string{T("Nada foi apagado. Confira o disco e leia de novo (c).", "Nothing was deleted. Check the disk and read again (c).", "No se borró nada. Compruebe el disco y lea de nuevo (c).")}
		return out
	}
	if r.Aborted != "" {
		out.Kind = tui.ResultError
		switch {
		case !r.QueryFailed && r.Untouched:
			out.Lines = append(out.Lines, T("Não deu para confirmar o volume: nada foi apagado.", "Could not confirm the volume: nothing was deleted.", "No se pudo confirmar el volumen: no se borró nada."))
		case !r.QueryFailed:
			out.Lines = append(out.Lines, T("A identidade do volume falhou no meio: o resto não foi tocado.", "The volume identity failed midway: the rest was not touched.", "La identidad del volumen falló a mitad: el resto no se tocó."))
		case !r.Untouched:
			out.Lines = append(out.Lines, T("Não consegui conferir o disco no meio: o resto não foi tocado.", "Could not check the disk midway: the rest was not touched.", "No pude comprobar el disco a mitad: el resto no se tocó."))
		default: // nada saiu: só a frase, sem "identidade" nem medida de espaço
			out.Title = T("Não consegui conferir o disco agora", "Could not check the disk right now", "No pude comprobar el disco ahora")
			out.Lines = []string{T("Nada foi apagado; tente de novo (c).", "Nothing was deleted; try again (c).", "No se borró nada; inténtelo de nuevo (c).")}
			return out
		}
	}
	for _, it := range r.Items {
		if it.Status == lixeiras.StatusDone || len(out.Lines) >= 4 {
			continue
		}
		name := it.Name
		if it.Sub != "" {
			name = it.Sub
		}
		out.Lines = append(out.Lines, fmt.Sprintf(T("%s: ficou, motivo: %s", "%s: left, reason: %s", "%s: quedó, motivo: %s"), textsafe.Line(name), textsafe.Line(it.Reason)))
	}
	out.Lines = append(out.Lines, T("Relatório inteiro na tela (Esc volta).", "Full report on screen (Esc goes back).", "Informe completo en pantalla (Esc vuelve)."))
	if len(out.Lines) > 4 {
		out.Lines = append(out.Lines[:3], out.Lines[len(out.Lines)-1])
	}
	return out
}
