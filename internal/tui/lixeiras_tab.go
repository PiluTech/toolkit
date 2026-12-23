package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/textsafe"
)

// Aba "Lixeiras de discos externos" (docs/lixeiras.md, PR 3). A aba só MOSTRA e PEDE: ela não toca em disco nenhum. Ler, abrir o
// volume, provar a identidade, conferir se o plano mudou e apagar são as funções do pacote lixeiras (Prepare/Rescan/Execute),
// chamadas pelo backend (cli/tui_lixeiras.go). Nenhuma tecla única apaga: apagar exige o plano na tela, `r` e DIGITAR o nome do
// disco + Enter. Todo texto da aba sai em pt, en ou es (diagfmt.Lang).

// Erros que o backend devolve para a aba dizer a coisa certa.
var (
	// ErrLixSignal é a causa (context.Cause) do cancelamento do apagar quando ele veio de um sinal do sistema, não da tecla Ctrl+C:
	// o backend a lê para dizer "interrompido pelo sistema" na faixa e no relatório.
	ErrLixSignal = errors.New("interrompido por sinal do sistema")
	// ErrLixSwapped: há algo naquele ponto, mas não é o disco que foi lido (ou não deu para confirmar que é). Não é "o disco saiu".
	ErrLixSwapped = errors.New("o disco naquele ponto não é o que foi lido")
	// ErrLixGone: o disco não está mais lá (tirado no meio, desmontado ou trocado): nada foi apagado depois disso.
	ErrLixGone = errors.New("lixeiras: o disco saiu")
	// ErrLixQuery: não deu para conferir o disco (a consulta ao sistema falhou). Nada foi apagado.
	ErrLixQuery = errors.New("lixeiras: não deu para conferir o disco")
	// ErrLixInterrupted: o contexto foi cancelado (Ctrl+C ou sinal) antes de o apagar começar. Nada foi apagado.
	ErrLixInterrupted = errors.New("lixeiras: interrompido antes de apagar")
	// ErrLixNoPlan: não há plano preparado com esse ID (nada foi apagado).
	ErrLixNoPlan = errors.New("lixeiras: sem plano")
	// ErrLixStale: há uma leitura mais nova do que a da tela (uma cancelada com Esc chegou ao backend): nada se planeja sobre ela.
	ErrLixStale = errors.New("lixeiras: a leitura mudou")
)

// LixEntry é uma pasta (ou arquivo) da lista fechada, achada na raiz de um disco. Os textos já vêm limpos e na língua da aba.
type LixEntry struct {
	ID        string // opaco: o backend o traduz de volta para a entrada lida
	Name      string
	Category  string // "lixeira", "resto de sistema" ou "só mostrar"
	Origin    string // Windows, macOS, Linux
	Items     int
	Bytes     uint64
	Truncated bool   // "pelo menos"
	Marked    bool   // vem marcada por padrão (lixeira)
	Markable  bool   // dá para marcar
	Explicit  bool   // de outra conta ou computador: só marcada uma a uma, e a marca não sobrevive a uma nova leitura
	Tag       string // etiqueta curta das Explicit, mostrada logo depois do nome
	Note      string // por que não dá para marcar (ou a ressalva), vazio = nenhuma
}

// LixVolume é um volume visto pelo sistema.
type LixVolume struct {
	ID         string // opaco
	Name       string // "rótulo (ponto de montagem)"
	Detail     string // "EXFAT · USB · disk5"
	Eligible   bool
	Refusal    string // frase, quando não é candidato
	Incomplete bool
	Token      string // o que se digita para confirmar (o nome do disco como exibido)
	TokenOK    bool
	Entries    []LixEntry
	Notes      []string // limites e permissão, na língua da aba
	Err        string
	// QueryFailed: não legível porque a consulta ao sistema falhou.
	QueryFailed bool
}

// LixInfo é o que a aba carrega.
type LixInfo struct {
	// Read identifica a leitura: o Plan só vale sobre a mesma que a tela aceitou e mostra.
	Read    int
	OS      string
	Volumes []LixVolume
	// Skipped: leituras que não deram (comando ausente, permissão). Com volumes vazios, "nenhum disco" seria mentira.
	Skipped []string
}

// LixPlan é o plano pronto para mostrar e confirmar (texto já formatado).
type LixPlan struct {
	ID      string // a confirmação executa SÓ o plano com esse ID
	Text    string
	Entries int
	Items   int
	Bytes   uint64
	Volume  string // nome do disco, para o título
	Token   string
	TokenOK bool
	Others  string // quantas são de outra conta ou computador e de que id (vazio = nenhuma)
}

// LixResult é o que o apagar fez, já resumido.
type LixResult struct {
	Kind  ResultKind
	Title string
	Lines []string // faixa de resultado (até 4 linhas)
	Text  string   // relatório inteiro (o que saiu, o que ficou e por quê, o espaço livre medido)
	// Untouched: nenhum Remove foi chamado. Complete: tudo o que o plano tinha saiu. Vão para a frase da saída por sinal.
	Untouched, Complete bool
}

// LixExec é a resposta de Execute: ou o plano mudou desde o que foi mostrado (Changed: mostra de novo, nada foi apagado), ou
// o resultado.
type LixExec struct {
	Changed *LixPlan
	Result  *LixResult
}

// LixBackend liga a aba ao pacote lixeiras. Load e Plan só leem (Plan nem toca em disco: formata o que o Load leu); Execute
// abre o volume, prova a identidade, lê o plano de novo e só então apaga, e é chamado depois da confirmação digitada.
type LixBackend interface {
	Load(ctx context.Context) (LixInfo, error)
	// chosenIDs são os itens Explicit que a PESSOA marcou; ErrLixStale se read não é a última leitura.
	Plan(read int, volID string, entryIDs, chosenIDs []string) (LixPlan, error)
	Execute(ctx context.Context, planID string) (LixExec, error)
}

type lixScreen int

const (
	lixDisks lixScreen = iota
	lixEntries
)

type lixBusy int

const (
	lixIdle lixBusy = iota
	lixReading
	lixRunning
)

type lixLoadedMsg struct {
	seq  int
	info LixInfo
	err  error
}

type lixDoneMsg struct {
	exec LixExec
	err  error
}

// LixTab é a aba.
type LixTab struct {
	be    LixBackend
	ctx   context.Context
	theme Theme
	lang  diagfmt.Lang

	loaded  bool
	loadErr error
	changed bool // um apagar já mudou o disco nesta sessão: erro de releitura não pode dizer "nada foi alterado"
	info    LixInfo

	screen lixScreen
	dcur   int    // cursor da lista de discos
	disk   string // ID do disco aberto
	ecur   int    // cursor da lista de pastas
	marked map[string]bool
	seen   map[string]bool

	lastW, lastH int
	scroll       int
	frame        int

	busy           lixBusy
	seq            int
	cancel         context.CancelFunc
	interrupting   bool
	cancelBySignal func() // cancela o apagar com a causa ErrLixSignal (nil fora do apagar)
	signaled       bool   // SIGTERM/SIGHUP chegou durante o apagar: o relatório parcial vai para FinalReport
	final          string // o relatório parcial guardado para depois que a tela fechar
	nothing        bool   // depois de um sinal: o Execute voltou sem ter apagado nada
	keepNotice     bool   // a releitura automática depois desta execução não troca o aviso
	completed      bool   // depois de um sinal: o apagar tinha terminado por inteiro

	view     bool // texto rolável na tela: o plano (p) ou o relatório do apagar
	viewHead string
	viewText string

	asking bool
	plan   LixPlan
	conf   *Confirm
	typed  string

	notice string
	warn   bool
	res    *Result
}

// NewLixTab cria a aba. lang é a língua dos textos (pt, en ou es).
func NewLixTab(ctx context.Context, be LixBackend, th Theme, lang diagfmt.Lang) *LixTab {
	return &LixTab{be: be, ctx: ctx, theme: th, lang: lang, marked: map[string]bool{}, seen: map[string]bool{}}
}

// SetContext troca o contexto das chamadas ao backend.
func (t *LixTab) SetContext(ctx context.Context) { t.ctx = ctx }

func (t *LixTab) tr(pt, en, es string) string { return diagfmt.T(t.lang, pt, en, es) }

// Title implementa Tab. O nome da seção é o da barra (como as demais seções, em pt); o corpo é que muda de língua.
func (t *LixTab) Title() string { return "Lixeiras de discos externos" }

// Short implementa Tab.
func (t *LixTab) Short() string { return "Lixeiras" }

// Init lê os discos (assíncrono: nunca bloqueia o Update).
func (t *LixTab) Init() tea.Cmd { return tea.Batch(t.loadCmd(), t.theme.Tick()) }

// Reload relê os discos.
func (t *LixTab) Reload() tea.Cmd { return t.loadCmd() }

func (t *LixTab) loadCmd() tea.Cmd {
	t.seq++
	t.busy = lixReading
	lctx, cancel := context.WithCancel(t.ctx)
	if t.cancel != nil {
		t.cancel()
	}
	t.cancel, t.cancelBySignal = cancel, nil
	seq, be := t.seq, t.be
	return tea.Batch(func() tea.Msg {
		info, err := be.Load(lctx)
		if lctx.Err() != nil && err == nil {
			err = lctx.Err()
		}
		return lixLoadedMsg{seq: seq, info: info, err: err}
	}, t.theme.Tick())
}

// Capturing implementa Tab: na confirmação digitada e durante o apagar todas as teclas são da aba.
func (t *LixTab) Capturing() bool { return t.asking || t.busy == lixRunning }

// Selected implementa Tab.
func (t *LixTab) Selected() int { return 0 }

// Claims implementa KeyClaimer: o Enter abre o disco e fecha o plano, então é da aba (a raiz o usaria para abrir a Revisão, que
// esta seção não tem). A confirmação digitada e o apagar já capturam todas as teclas.
func (t *LixTab) Claims(key string) bool {
	return key == "enter" && t.usable() && !t.asking && t.busy == lixIdle
}

// Interrupt implementa Interrupter: durante o apagar o PRIMEIRO Ctrl+C só pede para parar (para entre os itens e mostra o
// parcial); o segundo é do Ctrl+C da raiz, que encerra na hora.
func (t *LixTab) Interrupt() bool {
	if t.busy != lixRunning || t.interrupting {
		return false
	}
	t.interrupting = true
	if t.cancel != nil {
		t.cancel()
	}
	t.setNotice(t.tr("Interrompendo: termina o item atual e mostra o que já saiu. Ctrl+C de novo encerra na hora.",
		"Interrupting: finishes the current item and shows what already went. Ctrl+C again quits at once.",
		"Interrumpiendo: termina el elemento actual y muestra lo que ya se borró. Ctrl+C otra vez sale de inmediato."), true)
	return true
}

// OnSignal implementa SignalHandler: SIGTERM/SIGHUP durante o apagar valem como o 1º Ctrl+C (para entre os itens) e a raiz espera o
// Execute terminar para imprimir o parcial depois de fechar a tela.
func (t *LixTab) OnSignal() bool {
	if t.busy != lixRunning {
		return false
	}
	t.signaled, t.interrupting = true, true
	t.setNotice(t.tr("Encerrando: termina o item atual e fecha a tela.", "Closing: finishes the current item and closes the screen.",
		"Cerrando: termina el elemento actual y cierra la pantalla."), true)
	if t.cancelBySignal != nil {
		t.cancelBySignal()
	}
	if t.cancel != nil {
		t.cancel()
	}
	return true
}

// Running implementa SignalHandler.
func (t *LixTab) Running() bool { return t.busy == lixRunning }

// SignalDetail diz se o apagar terminou sem nem começar, e em que idioma falar disso.
func (t *LixTab) SignalDetail() (nothingDeleted, completed bool, lang diagfmt.Lang) {
	return t.nothing, t.completed, t.lang
}

// FinalReport implementa SignalHandler.
func (t *LixTab) FinalReport() string { return t.final }

func (t *LixTab) usable() bool { return t.loaded && t.loadErr == nil }

func (t *LixTab) volume(id string) (LixVolume, bool) {
	for _, v := range t.info.Volumes {
		if v.ID == id {
			return v, true
		}
	}
	return LixVolume{}, false
}

func (t *LixTab) mkey(vol, entry string) string { return vol + "\x00" + entry }

func (t *LixTab) setNotice(s string, warn bool) { t.notice, t.warn = textsafe.Line(s), warn }

// Update trata dados carregados, resultados, o spinner e as teclas.
func (t *LixTab) Update(msg tea.Msg) (Tab, tea.Cmd) {
	switch msg := msg.(type) {
	case lixLoadedMsg:
		if msg.seq != t.seq || t.busy != lixReading {
			return t, nil // leitura cancelada (Esc) ou de uma tecla anterior
		}
		t.busy = lixIdle
		if t.cancel != nil {
			t.cancel()
			t.cancel = nil
		}
		t.onLoaded(msg)
	case lixDoneMsg:
		t.onDone(msg)
		if t.signaled {
			return t, nil // a raiz vai sair: nada de reler os discos
		}
		return t, t.loadCmd()
	case tickMsg:
		t.frame++
		if t.busy != lixIdle {
			return t, t.theme.Tick()
		}
	case tea.KeyPressMsg:
		return t, t.key(msg)
	}
	return t, nil
}

func (t *LixTab) onLoaded(m lixLoadedMsg) {
	t.loaded = true
	keep := t.keepNotice
	t.keepNotice = false
	if m.err != nil {
		if errors.Is(m.err, context.Canceled) && t.ctx.Err() == nil {
			t.loadErr = nil
			t.setNotice(t.tr("Leitura cancelada: nada foi alterado. Tecle c para ler de novo.", "Reading cancelled: nothing was changed. Press c to read again.", "Lectura cancelada: no se cambió nada. Pulse c para leer de nuevo."), false)
			return
		}
		t.loadErr = m.err
		return
	}
	t.loadErr = nil
	t.info = cleanLixInfo(m.info)
	cur := map[string]bool{}
	for _, v := range t.info.Volumes {
		for _, e := range v.Entries {
			k := t.mkey(v.ID, e.ID)
			cur[k] = true
			if !t.seen[k] {
				t.seen[k] = true
				if e.Marked && e.Markable && !e.Explicit {
					t.marked[k] = true
				}
			}
			// escolha de outra conta não passa de uma leitura para a outra: o disco no mesmo ponto pode ser outro
			if !e.Markable || e.Explicit {
				delete(t.marked, k)
			}
		}
	}
	for k := range t.marked {
		if !cur[k] {
			delete(t.marked, k)
		}
	}
	for k := range t.seen {
		if !cur[k] {
			delete(t.seen, k)
		}
	}
	t.dcur = max(min(t.dcur, len(t.info.Volumes)-1), 0)
	if t.screen == lixEntries {
		v, ok := t.volume(t.disk)
		// sumir ou vir recusado porque a CONSULTA falhou não é o mesmo que ter saído
		unchecked := v.QueryFailed || !ok && len(t.info.Skipped) > 0
		for _, o := range t.info.Volumes {
			unchecked = unchecked || !ok && o.QueryFailed
		}
		switch {
		case !ok || !v.Eligible:
			if t.view { // o relatório do apagar (o que saiu e o que ficou) continua na tela; a lista de discos vem ao fechá-lo
				t.screen, t.asking = lixDisks, false
				return
			}
			t.screen, t.view, t.asking, t.scroll = lixDisks, false, false, 0
			if keep {
				return
			}
			if ok && !unchecked { // continua ligado, só recusado agora: não "saiu"
				t.setNotice(t.tr("Este disco agora está recusado: ", "This disk is now refused: ", "Este disco ahora está rechazado: ")+v.Refusal, true)
				return
			}
			t.setNotice(t.tr("O disco saiu da lista (foi tirado ou desmontado): nada foi apagado depois disso.", "The disk left the list (removed or unmounted): nothing was deleted after that.", "El disco salió de la lista (lo quitaron o lo desmontaron): no se borró nada después de eso."), true)
			if unchecked {
				t.setNotice(t.tr("Não consegui conferir o disco agora: nada foi apagado depois disso. Tente de novo (c).", "Could not check the disk right now: nothing was deleted after that. Try again (c).", "No pude comprobar el disco ahora: no se borró nada después de eso. Inténtelo de nuevo (c)."), true)
			}
		default:
			t.ecur = max(min(t.ecur, len(v.Entries)-1), 0)
		}
	}
}

func cleanLixInfo(i LixInfo) LixInfo {
	i.OS = textsafe.Line(i.OS)
	for k, s := range i.Skipped {
		i.Skipped[k] = textsafe.Line(s)
	}
	vols := make([]LixVolume, len(i.Volumes))
	for k, v := range i.Volumes {
		v.Name, v.Detail, v.Refusal, v.Err = textsafe.Line(v.Name), textsafe.Line(v.Detail), textsafe.Line(v.Refusal), textsafe.Line(v.Err)
		v.Token = textsafe.Line(v.Token)
		notes := make([]string, len(v.Notes))
		for n, s := range v.Notes {
			notes[n] = textsafe.Line(s)
		}
		v.Notes = notes
		es := make([]LixEntry, len(v.Entries))
		for n, e := range v.Entries {
			e.Name, e.Category, e.Origin, e.Note = textsafe.Line(e.Name), textsafe.Line(e.Category), textsafe.Line(e.Origin), textsafe.Line(e.Note)
			e.Tag = textsafe.Line(e.Tag)
			es[n] = e
		}
		v.Entries = es
		vols[k] = v
	}
	i.Volumes = vols
	return i
}

// onDone fecha o apagar: o relatório inteiro na tela, a faixa de resultado e, se o plano mudou, a confirmação de novo.
func (t *LixTab) onDone(m lixDoneMsg) {
	t.busy, t.interrupting = lixIdle, false
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.asking, t.conf, t.typed, t.scroll = false, nil, "", 0
	if t.signaled { // o que sai no terminal depois que a tela fechar; só há relatório quando o apagar rodou
		if m.exec.Result != nil {
			t.final = textsafe.Multiline(m.exec.Result.Text)
			t.nothing, t.completed = m.exec.Result.Untouched, m.exec.Result.Complete
		} else {
			t.nothing = true // com erro ou plano mudado o Execute volta antes de apagar
		}
	}
	switch {
	case errors.Is(m.err, ErrLixInterrupted):
		t.view = false
		t.keepNotice = true
		msg := t.tr("Interrompido antes de apagar: nada foi apagado", "Interrupted before deleting: nothing was deleted", "Interrumpido antes de borrar: no se borró nada")
		t.setNotice(msg+".", false)
		t.res = &Result{Kind: ResultInfo, Title: msg}
	case errors.Is(m.err, ErrLixQuery):
		t.view, t.keepNotice = false, true
		again := t.tr("Nada foi apagado; tente de novo (c).", "Nothing was deleted; try again (c).", "No se borró nada; inténtelo de nuevo (c).")
		title := t.tr("Não consegui conferir o disco agora", "Could not check the disk right now", "No pude comprobar el disco ahora")
		t.setNotice(title+". "+again, true)
		t.res = &Result{Kind: ResultError, Title: title, Lines: []string{again, textsafe.Line(m.err.Error())}}
	case errors.Is(m.err, ErrLixSwapped):
		t.view, t.keepNotice = false, true
		title := t.tr("O disco naquele ponto não é o que foi lido (ou não deu para confirmar)", "The disk at that mount point is not the one that was read (or it could not be confirmed)", "El disco en ese punto no es el que se leyó (o no se pudo confirmar)")
		again := t.tr("Nada foi apagado. Leia os discos de novo (c).", "Nothing was deleted. Read the disks again (c).", "No se borró nada. Lea los discos de nuevo (c).")
		t.setNotice(title+". "+again, true)
		t.res = &Result{Kind: ResultError, Title: title, Lines: []string{again, textsafe.Line(m.err.Error())}}
	case m.err != nil && errors.Is(m.err, ErrLixGone):
		t.view = false
		t.setNotice(t.tr("O disco saiu: nada foi apagado.", "The disk is gone: nothing was deleted.", "El disco salió: no se borró nada."), true)
		t.res = &Result{Kind: ResultError, Title: t.tr("O disco não está mais lá", "The disk is not there anymore", "El disco ya no está"), Lines: []string{m.err.Error(), t.tr("Confira o que ficou lendo os discos de novo (c).", "Check what is left by reading the disks again (c).", "Compruebe lo que quedó leyendo los discos de nuevo (c).")}}
	case m.err != nil:
		t.view = false
		t.setNotice(t.tr("erro: ", "error: ", "error: ")+m.err.Error(), true)
		t.res = &Result{Kind: ResultError, Title: t.tr("Não foi possível apagar", "Could not delete", "No se pudo borrar"), Lines: []string{m.err.Error(), t.tr("Nada foi apagado por esta tentativa.", "Nothing was deleted by this attempt.", "Esta tentativa no borró nada.")}}
	case m.exec.Changed != nil:
		t.plan = *m.exec.Changed
		t.askPlan()
		t.setNotice(t.tr("O plano mudou desde o que foi mostrado (pasta trocada ou conteúdo que cresceu): confira de novo. Nada foi apagado.",
			"The plan changed since what was shown (swapped folder or content that grew): check again. Nothing was deleted.",
			"El plan cambió desde lo mostrado (carpeta cambiada o contenido que creció): compruebe de nuevo. No se borró nada."), true)
	case m.exec.Result != nil:
		r := m.exec.Result
		t.changed = true
		t.view, t.viewHead, t.viewText = true, t.tr("Resultado do apagar", "Delete result", "Resultado del borrado"), textsafe.Multiline(r.Text)
		t.res = cleanResult(&Result{Kind: r.Kind, Title: r.Title, Lines: r.Lines})
		t.notice = ""
	}
}

// askPlan abre a confirmação digitada do plano atual.
func (t *LixTab) askPlan() {
	t.asking, t.view, t.typed, t.scroll = true, false, "", 0
	t.conf = t.buildConfirm()
}

// buildConfirm monta o corpo da confirmação (o plano inteiro, rolável) com os mesmos botões das outras abas; o botão de apagar
// só vale depois de o nome digitado conferir, e Enter é a única tecla que confirma (nunca "s").
func (t *LixTab) buildConfirm() *Confirm {
	p := t.plan
	reason := t.tr("digite o nome", "type the name", "escriba el nombre")
	if !p.TokenOK {
		reason = t.tr("sem nome imprimível", "no printable name", "sin nombre imprimible")
	}
	c := NewConfirm(t.tr("Apagar de vez", "Delete for good", "Borrar definitivamente"), reason)
	c.Buttons[0].Label = t.tr("Cancelar", "Cancel", "Cancelar")
	c.Title = t.tr("Apagar de vez as pastas marcadas?", "Delete the marked folders for good?", "¿Borrar definitivamente las carpetas marcadas?")
	c.Summary = fmt.Sprintf(t.tr("%s: %d pasta(s), %d itens, %s. Não há como desfazer.", "%s: %d folder(s), %d items, %s. There is no undo.", "%s: %d carpeta(s), %d elementos, %s. No hay forma de deshacer."),
		textsafe.Line(p.Volume), p.Entries, p.Items, diagfmt.Bytes(p.Bytes, false, t.lang))
	c.Text = p.Text
	c.Warn = p.Others
	return c
}

func (t *LixTab) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if t.busy == lixReading && (k == "esc" || k == "escape") {
		// Esc cancela a LEITURA (que pode demorar num disco lento): invalida a resposta e o contexto. Nada foi alterado.
		t.seq++
		if t.cancel != nil {
			t.cancel()
			t.cancel = nil
		}
		t.busy, t.keepNotice = lixIdle, false
		t.loaded = true
		t.setNotice(t.tr("Leitura cancelada: nada foi alterado. Tecle c para ler de novo.", "Reading cancelled: nothing was changed. Press c to read again.", "Lectura cancelada: no se cambió nada. Pulse c para leer de nuevo."), false)
		return nil
	}
	if t.busy == lixRunning {
		return nil // durante o apagar só o Ctrl+C age (Interrupt); nenhuma outra tecla
	}
	if t.asking {
		return t.askKey(msg)
	}
	if t.busy == lixReading {
		return nil
	}
	if t.view {
		switch k {
		case "up", "down", "pgup", "pgdown":
			t.scrollKey(k)
		case "esc", "enter", "left", "backspace":
			t.view, t.scroll, t.notice = false, 0, ""
		}
		return nil
	}
	if !t.usable() {
		if k == "c" {
			return t.loadCmd()
		}
		return nil
	}
	t.notice = ""
	if t.screen == lixDisks {
		return t.disksKey(k)
	}
	return t.entriesKey(k)
}

func (t *LixTab) disksKey(k string) tea.Cmd {
	n := len(t.info.Volumes)
	switch k {
	case "up", "k":
		t.dcur = max(t.dcur-1, 0)
	case "down", "j":
		t.dcur = max(min(t.dcur+1, n-1), 0)
	case "pgup":
		t.dcur = max(t.dcur-max(t.lastH-4, 1), 0)
	case "pgdown":
		t.dcur = max(min(t.dcur+max(t.lastH-4, 1), n-1), 0)
	case "c":
		return t.loadCmd()
	case "enter", "right", "l":
		if t.dcur >= n {
			return nil
		}
		v := t.info.Volumes[t.dcur]
		if !v.Eligible {
			t.setNotice(t.tr("Este disco o toolkit não lê: ", "The toolkit does not read this disk: ", "El toolkit no lee este disco: ")+v.Refusal, true)
			return nil
		}
		t.screen, t.disk, t.ecur, t.scroll = lixEntries, v.ID, 0, 0
	}
	return nil
}

func (t *LixTab) entriesKey(k string) tea.Cmd {
	v, ok := t.volume(t.disk)
	if !ok {
		t.screen = lixDisks
		return nil
	}
	n := len(v.Entries)
	switch k {
	case "up", "k":
		t.ecur = max(t.ecur-1, 0)
	case "down", "j":
		t.ecur = max(min(t.ecur+1, n-1), 0)
	case "pgup":
		t.ecur = max(t.ecur-max(t.lastH-6, 1), 0)
	case "pgdown":
		t.ecur = max(min(t.ecur+max(t.lastH-6, 1), n-1), 0)
	case "esc", "left", "h", "backspace":
		t.screen, t.scroll = lixDisks, 0
	case "c":
		return t.loadCmd()
	case "space", " ":
		if t.ecur < n {
			e := v.Entries[t.ecur]
			kk := t.mkey(v.ID, e.ID)
			switch {
			case !e.Markable:
				t.setNotice(t.tr("Só para mostrar, não dá para marcar: ", "Show only, cannot be marked: ", "Solo para mostrar, no se puede marcar: ")+e.Note, false)
			case t.marked[kk]:
				delete(t.marked, kk)
			default:
				t.marked[kk] = true
			}
		}
	case "b":
		t.markWhere(v, func(e LixEntry) bool { return e.Marked })
	case "t":
		t.markWhere(v, func(LixEntry) bool { return true })
	case "p":
		return t.planKey(v, false)
	case "r":
		return t.planKey(v, true)
	}
	return nil
}

func (t *LixTab) markWhere(v LixVolume, f func(LixEntry) bool) {
	for _, e := range v.Entries {
		kk := t.mkey(v.ID, e.ID)
		delete(t.marked, kk)
		if e.Markable && !e.Explicit && f(e) {
			t.marked[kk] = true
		}
	}
}

func (t *LixTab) markedIDs(v LixVolume) []string {
	var ids []string
	for _, e := range v.Entries {
		if e.Markable && t.marked[t.mkey(v.ID, e.ID)] {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

// planKey pede o plano do que está marcado: p só mostra; r abre a confirmação digitada. O plano é formatado pelo backend a
// partir do que foi lido (nenhum disco é tocado aqui).
func (t *LixTab) planKey(v LixVolume, confirm bool) tea.Cmd {
	ids := t.markedIDs(v)
	if len(ids) == 0 {
		t.setNotice(t.tr("Marque ao menos uma pasta (espaço, b ou t).", "Mark at least one folder (space, b or t).", "Marque al menos una carpeta (espacio, b o t)."), false)
		return nil
	}
	var chosen []string
	for _, e := range v.Entries {
		if e.Explicit && e.Markable && t.marked[t.mkey(v.ID, e.ID)] {
			chosen = append(chosen, e.ID)
		}
	}
	p, err := t.be.Plan(t.info.Read, v.ID, ids, chosen)
	if err != nil {
		switch {
		case errors.Is(err, ErrLixStale):
			t.setNotice(t.tr("A leitura mudou: nada foi apagado. Tecle c para ler de novo.", "The reading changed: nothing was deleted. Press c to read again.", "La lectura cambió: no se borró nada. Pulse c para leer de nuevo."), true)
		case errors.Is(err, ErrLixGone):
			t.setNotice(t.tr("O disco saiu: nada foi apagado. Tecle c para ler de novo.", "The disk is gone: nothing was deleted. Press c to read again.", "El disco salió: no se borró nada. Pulse c para leer de nuevo."), true)
		default:
			t.setNotice(t.tr("erro: ", "error: ", "error: ")+err.Error(), true)
		}
		return nil
	}
	p.Text = textsafe.Multiline(p.Text)
	t.plan, t.scroll = p, 0
	if confirm {
		t.askPlan()
		return nil
	}
	t.view, t.viewHead, t.viewText = true, t.tr("Plano (só leitura)", "Plan (read only)", "Plan (solo lectura)"), p.Text
	t.setNotice(t.tr("Só leitura: nada foi apagado. Esc volta.", "Read only: nothing was deleted. Esc goes back.", "Solo lectura: no se borró nada. Esc vuelve."), false)
	return nil
}

// askKey trata a confirmação digitada: todo texto vai para o campo; Enter só apaga se o texto for IGUAL ao nome do disco;
// Esc cancela. Nenhuma tecla única (nem "s" nem "y") confirma.
func (t *LixTab) askKey(msg tea.KeyPressMsg) tea.Cmd {
	switch k := msg.String(); k {
	case "esc", "escape":
		t.asking, t.conf, t.typed, t.scroll, t.view = false, nil, "", 0, false
		t.setNotice(t.tr("Cancelado: nada foi apagado.", "Cancelled: nothing was deleted.", "Cancelado: no se borró nada."), false)
	case "enter":
		if !t.plan.TokenOK || t.typed != t.plan.Token {
			t.setNotice(t.tr("O texto não confere com o nome do disco: nada foi apagado.", "The text does not match the disk name: nothing was deleted.", "El texto no coincide con el nombre del disco: no se borró nada."), true)
			return nil
		}
		return t.run()
	case "backspace":
		if r := []rune(t.typed); len(r) > 0 {
			t.typed = string(r[:len(r)-1])
		}
		t.notice = ""
	case "ctrl+u":
		t.typed, t.notice = "", ""
	case "up", "down", "pgup", "pgdown":
		t.conf.Update(k)
	default:
		if msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && len([]rune(t.typed)) < 400 {
			t.typed += textsafe.Line(msg.Text)
			t.notice = ""
		}
	}
	return nil
}

func (t *LixTab) scrollKey(k string) {
	page := max(t.lastH/2, 1)
	switch k {
	case "up":
		t.scroll = max(t.scroll-1, 0)
	case "down":
		t.scroll++
	case "pgup":
		t.scroll = max(t.scroll-page, 0)
	case "pgdown":
		t.scroll += page
	}
}

// run executa o plano confirmado. O backend refaz tudo (abrir, identidade, leitura, comparação com o plano mostrado).
func (t *LixTab) run() tea.Cmd {
	t.asking, t.conf, t.typed, t.busy, t.notice, t.res, t.interrupting = false, nil, "", lixRunning, "", nil, false
	rctx, cancel := context.WithCancelCause(t.ctx)
	t.cancel = func() { cancel(nil) }
	t.cancelBySignal = func() { cancel(ErrLixSignal) } // a causa é a do PRIMEIRO cancelamento: tecla (nil) ou sinal
	be, id := t.be, t.plan.ID
	return tea.Batch(func() tea.Msg {
		ex, err := be.Execute(rctx, id)
		return lixDoneMsg{exec: ex, err: err}
	}, t.theme.Tick())
}

// Result implementa Resulter.
func (t *LixTab) Result() *Result { return t.res }

// Dismiss implementa Resulter.
func (t *LixTab) Dismiss() { t.res = nil }

// Keys implementa Tab.
func (t *LixTab) Keys() []KeyHint {
	switch {
	case t.busy == lixReading:
		return []KeyHint{{"Esc", t.tr("cancela a leitura", "cancels reading", "cancela la lectura")}}
	case t.busy == lixRunning:
		return []KeyHint{{"Ctrl+C", t.tr("para (2x sai)", "stops (2x quits)", "para (2x sale)")}}
	case t.asking:
		return []KeyHint{{t.tr("digite", "type", "escriba"), t.tr("o nome do disco", "the disk name", "el nombre del disco")}, {"Enter", t.tr("apaga (só se igual)", "deletes (only if equal)", "borra (solo si es igual)")}, {"Esc", t.tr("cancela", "cancels", "cancela")}, {"↑↓", t.tr("rolar", "scroll", "desplazar")}}
	case t.view:
		return []KeyHint{{"↑↓", t.tr("rolar", "scroll", "desplazar")}, {"Esc", t.tr("voltar", "back", "volver")}}
	case !t.usable():
		return []KeyHint{act("c").Hint()}
	case t.screen == lixDisks:
		return []KeyHint{{"↑↓", t.tr("mover", "move", "mover")}, {"Enter", t.tr("abrir", "open", "abrir")}, act("c").Hint()}
	}
	return []KeyHint{{"↑↓", t.tr("mover", "move", "mover")}, {"espaço", t.tr("marcar", "mark", "marcar")}, act("p").Hint(), act("r").Hint(), act("b").Hint(), act("t").Hint(), act("c").Hint(), {"Esc", t.tr("discos", "disks", "discos")}}
}

// Tail implementa KeyTailer: com o campo de texto aberto "?" e "q" são letras do nome, então a barra não os oferece.
func (t *LixTab) Tail() ([]KeyHint, bool) {
	switch {
	case t.asking:
		return []KeyHint{{"Ctrl+C", t.tr("sair", "quit", "salir")}}, true
	case t.busy == lixRunning:
		return nil, true
	}
	return nil, false
}

// HelpKeys implementa SectionHelper.
func (t *LixTab) HelpKeys() []KeyDef {
	if !t.usable() {
		return []KeyDef{act("c").says(t.tr("lê os discos de novo.", "reads the disks again.", "lee los discos de nuevo."))}
	}
	return []KeyDef{
		navDef("↑↓", "", t.tr("move o cursor pela lista.", "moves the cursor through the list.", "mueve el cursor por la lista.")),
		navDef("Enter", "", t.tr("abre o disco sob o cursor (os apagados são recusados, com o motivo).", "opens the disk under the cursor (dimmed ones are refused, with the reason).", "abre el disco bajo el cursor (los atenuados se rechazan, con el motivo).")),
		act("espaço").says(t.tr("marca ou desmarca a pasta (o que só é mostrado não marca).", "marks or unmarks the folder (show-only items cannot be marked).", "marca o desmarca la carpeta (lo que solo se muestra no se marca).")),
		act("b").says(t.tr("marca só as lixeiras (o que vem marcado por padrão).", "marks only the trash folders (what comes marked by default).", "marca solo las papeleras (lo que viene marcado por defecto).")),
		act("t").says(t.tr("marca tudo o que dá para marcar, restos de sistema inclusive; o que é de outra conta ou computador só se marca um a um.", "marks everything that can be marked, system leftovers included; what belongs to another account or computer is only marked one by one.", "marca todo lo que se puede marcar, restos del sistema incluidos; lo de otra cuenta u ordenador solo se marca uno a uno.")),
		act("p").says(t.tr("mostra o plano do que está marcado, sem apagar nada.", "shows the plan of what is marked, deleting nothing.", "muestra el plan de lo marcado, sin borrar nada.")),
		act("r").says(t.tr("abre a confirmação: apagar de vez exige digitar o nome do disco e Enter. Não há como desfazer.", "opens the confirmation: deleting for good requires typing the disk name and Enter. There is no undo.", "abre la confirmación: borrar definitivamente exige escribir el nombre del disco y Enter. No hay forma de deshacer.")),
		act("c").says(t.tr("lê os discos de novo.", "reads the disks again.", "lee los discos de nuevo.")),
		navDef("Esc", "", t.tr("volta aos discos; durante a leitura, cancela.", "goes back to the disks; during reading, cancels.", "vuelve a los discos; durante la lectura, cancela.")),
		navDef("Ctrl+C", "", t.tr("durante o apagar, para entre os itens e mostra o parcial; o segundo encerra na hora.", "while deleting, stops between items and shows the partial result; the second quits at once.", "durante el borrado, para entre elementos y muestra el parcial; el segundo sale de inmediato.")),
	}
}

// Status implementa Tab.
func (t *LixTab) Status() string {
	switch {
	case t.asking && t.conf != nil && t.notice != "":
		return t.notice
	case t.asking && t.conf != nil:
		return t.tr("Nada é apagado até digitar o nome do disco.", "Nothing is deleted until you type the disk name.", "No se borra nada hasta escribir el nombre del disco.")
	case t.busy == lixRunning && t.notice == "":
		return t.theme.Spin(t.frame) + " " + t.tr("Apagando… Ctrl+C para parar.", "Deleting… Ctrl+C to stop.", "Borrando… Ctrl+C para parar.")
	case t.busy == lixReading:
		return t.theme.Spin(t.frame) + " " + t.tr("Lendo os discos (só leitura)…", "Reading the disks (read only)…", "Leyendo los discos (solo lectura)…")
	case t.notice != "" && t.warn:
		return SymWarn + " " + t.notice
	}
	return t.notice
}

// More implementa Tab.
func (t *LixTab) More() int {
	switch {
	case !t.usable() || t.asking:
		return 0
	case t.view:
		return max(len(t.textLines(t.viewText, t.lastW))-(t.scroll+t.lastH-1), 0)
	}
	return 0
}

func (t *LixTab) textLines(s string, w int) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		out = append(out, wrapLine(" "+l, w)...)
	}
	return out
}

// View desenha o corpo.
func (t *LixTab) View(w, h int) string {
	t.lastW, t.lastH = w, h
	if t.asking && t.conf != nil {
		return strings.Join(t.askLines(w, h), "\n")
	}
	var lines []string
	switch {
	case !t.loaded || (t.busy == lixReading && !t.usable()):
		lines = t.stateBlock(w, h, "load")
	case t.loadErr != nil:
		lines = t.stateBlock(w, h, "error")
	case t.view:
		lines = t.fitText(w, h)
	case t.screen == lixDisks:
		lines = t.disksLines(w, h)
	default:
		lines = t.entriesLines(w, h)
	}
	for i := range lines {
		lines[i] = clip(lines[i], w)
	}
	return strings.Join(fitLines(lines, h), "\n")
}

func (t *LixTab) stateBlock(w, h int, kind string) []string {
	if kind == "load" {
		sym := SymLoad
		if !t.theme.NoMotion {
			sym = spinnerFrames[((t.frame%len(spinnerFrames))+len(spinnerFrames))%len(spinnerFrames)]
		}
		b := stateBlock{title: t.theme.Accent().Render(sym + " " + t.tr("Lendo", "Reading", "Leyendo")),
			lead:  []string{t.tr("Lendo os discos externos (só leitura)…", "Reading the external disks (read only)…", "Leyendo los discos externos (solo lectura)…")},
			hints: []string{t.tr("Esc cancela a leitura.", "Esc cancels reading.", "Esc cancela la lectura.")}}
		return b.render(w, h)
	}
	b := stateBlock{title: t.theme.Err().Render(SymFail + " " + t.tr("Erro", "Error", "Error")),
		lead:   []string{t.tr("Não deu para ler os discos.", "Could not read the disks.", "No se pudieron leer los discos.")},
		detail: errorLines(t.loadErr),
		steps:  []string{t.tr("Tecle c para tentar de novo.", "Press c to try again.", "Pulse c para intentarlo de nuevo.")},
		tail:   t.tr("Nada foi alterado.", "Nothing was changed.", "No se cambió nada.")}
	if t.changed {
		b.tail = t.tr("As remoções já feitas continuam valendo.", "The deletions already made still stand.", "Los borrados ya hechos siguen vigentes.")
	}
	return b.render(w, h)
}

func (t *LixTab) askLines(w, h int) []string {
	prompt := wrapLine(" "+t.tr("Digite o nome do disco para apagar de vez, ou Esc para cancelar:", "Type the disk name to delete for good, or Esc to cancel:", "Escriba el nombre del disco para borrar definitivamente, o Esc para cancelar:"), w)
	var fl []string
	if t.plan.TokenOK {
		// texto digitado: só o fim cabe se for longo (nunca quebra um campo com estilo); o nome esperado vai na linha de baixo
		typed := textsafe.Line(t.typed)
		if r := []rune(typed); len(r) > max(w-6, 4) {
			typed = "…" + string(r[len(r)-max(w-7, 3):])
		}
		fl = append(fl, " "+t.theme.Accent().Render(">")+" "+typed+t.theme.Bold().Render("▏"))
		name := t.tr("nome do disco: ", "disk name: ", "nombre del disco: ") + textsafe.Line(t.plan.Token) + t.tr(" (maiúsculas e minúsculas contam)", " (case matters)", " (mayúsculas y minúsculas cuentan)")
		for _, l := range wrapLine("   "+name, w) {
			fl = append(fl, t.theme.Muted().Render(l))
		}
	} else {
		fl = wrapLine(" "+t.theme.Warn().Render(SymWarn)+" "+t.tr("este disco não tem nome imprimível para confirmar: nada será apagado.", "this disk has no printable name to confirm: nothing will be deleted.", "este disco no tiene un nombre imprimible para confirmar: no se borrará nada."), w)
	}
	if t.notice != "" { // o aviso (nome errado, plano mudou) fica junto do campo (a barra de estado é curta)
		fl = append(fl, wrapLine(" "+t.theme.Warn().Render(SymWarn)+" "+t.notice, w)...)
	}
	tail := append(append([]string{""}, prompt...), fl...)
	// o campo tem prioridade sobre o corpo da confirmação: em altura mínima o corpo perde linhas, nunca o campo
	room := max(h-len(tail), 1)
	body := t.conf.View(t.theme, w, room)
	for len(body) > 0 && strings.TrimSpace(body[len(body)-1]) == "" {
		body = body[:len(body)-1]
	}
	return fitLines(append(append([]string{}, body...), tail...), h)
}

func (t *LixTab) fitText(w, h int) []string {
	all := t.textLines(t.viewText, w)
	room := max(h-1, 1)
	t.scroll = max(min(t.scroll, max(len(all)-room, 0)), 0)
	head := " " + t.theme.Title().Render(titleCase(t.theme, t.viewHead))
	return append([]string{head}, all[min(t.scroll, len(all)):min(t.scroll+room, len(all))]...)
}

// size é "N itens · tamanho" na língua da aba.
func (t *LixTab) size(items int, bytes uint64, trunc bool) string {
	if items == 0 {
		return ""
	}
	pre := ""
	if trunc {
		pre = t.tr("pelo menos ", "at least ", "al menos ")
	}
	n := fmt.Sprintf(t.tr("%s%d itens", "%s%d items", "%s%d elementos"), pre, items)
	if items == 1 {
		n = fmt.Sprintf(t.tr("%s1 item", "%s1 item", "%s1 elemento"), pre)
	}
	return n + " · " + diagfmt.Bytes(bytes, false, t.lang)
}

func (t *LixTab) disksLines(w, h int) []string {
	var out []string
	out = append(out, " "+t.theme.Title().Render(titleCase(t.theme, t.tr("Lixeiras de discos externos", "External-disk trash folders", "Papeleras de discos externos")))+" · "+
		fmt.Sprintf(t.tr("%d disco(s)", "%d disk(s)", "%d disco(s)"), len(t.info.Volumes)))
	for _, s := range t.info.Skipped {
		out = append(out, wrapLine(" "+t.theme.Warn().Render(SymWarn)+" "+t.tr("não deu para ler: ", "could not read: ", "no se pudo leer: ")+s, w)...)
	}
	if len(t.info.Volumes) == 0 {
		if len(t.info.Skipped) > 0 {
			// a listagem falhou: dizer "nenhum disco" seria mentira
			return append(out, wrapLine(" "+t.tr("Não deu para listar os discos (motivo acima): nada foi lido, e isso NÃO quer dizer que não há SSD ou pendrive. Tecle c para tentar de novo.",
				"Could not list the disks (reason above): nothing was read, and that does NOT mean there is no SSD or USB stick. Press c to try again.",
				"No se pudieron listar los discos (motivo arriba): no se leyó nada, y eso NO significa que no haya SSD ni memoria USB. Pulse c para intentarlo de nuevo."), w)...)
		}
		return append(out, wrapLine(" "+t.tr("Nenhum SSD externo, pendrive ou cartão encontrado. Ligue o disco e tecle c para ler de novo.",
			"No external SSD, USB stick or card found. Plug the disk in and press c to read again.",
			"No se encontró ningún SSD externo, memoria USB ni tarjeta. Conecte el disco y pulse c para leer de nuevo."), w)...)
	}
	hdr := len(out)
	for i, v := range t.info.Volumes {
		cursor := " "
		if i == t.dcur {
			cursor = ">"
		}
		name := v.Name
		if i == t.dcur {
			name = t.theme.Bold().Render(name)
		}
		switch {
		case !v.Eligible:
			out = append(out, clip(" "+cursor+" "+t.theme.Muted().Render(SymSkipped+" "+v.Name+" · "+t.tr("recusado: ", "refused: ", "rechazado: ")+v.Refusal), w))
		default:
			n, items, bytes := 0, 0, uint64(0)
			for _, e := range v.Entries {
				if e.Markable {
					n++
					items += e.Items
					bytes += e.Bytes
				}
			}
			flag := ""
			if v.Incomplete || v.Err != "" {
				flag = " " + SymWarn + " " + t.tr("leitura incompleta", "incomplete read", "lectura incompleta")
			}
			out = append(out, clip(" "+cursor+" "+t.theme.OK().Render(SymOK)+" "+name+" · "+v.Detail+" · "+fmt.Sprintf(t.tr("%d pasta(s) apagável(is)", "%d deletable folder(s)", "%d carpeta(s) borrable(s)"), n)+flag, w))
		}
	}
	return t.follow(out, hdr, t.dcur, h)
}

// follow mantém o cursor à vista: as linhas depois de hdr são as da lista.
func (t *LixTab) follow(all []string, hdr, cur, h int) []string {
	if row := hdr + cur; row < t.scroll {
		t.scroll = row
	} else if row >= t.scroll+h {
		t.scroll = row - h + 1
	}
	t.scroll = max(min(t.scroll, max(len(all)-h, 0)), 0)
	return all[min(t.scroll, len(all)):min(t.scroll+h, len(all))]
}

func (t *LixTab) entriesLines(w, h int) []string {
	v, ok := t.volume(t.disk)
	if !ok {
		return nil
	}
	var out []string
	marked, bytes := 0, uint64(0)
	for _, e := range v.Entries {
		if e.Markable && t.marked[t.mkey(v.ID, e.ID)] {
			marked++
			bytes += e.Bytes
		}
	}
	out = append(out, " "+t.theme.Title().Render(titleCase(t.theme, v.Name))+" · "+v.Detail)
	out = append(out, " "+fmt.Sprintf(t.tr("marcados: %d · %s", "marked: %d · %s", "marcados: %d · %s"), marked, diagfmt.Bytes(bytes, false, t.lang)))
	for _, n := range v.Notes {
		out = append(out, wrapLine(" "+t.theme.Warn().Render("»")+" "+n, w)...)
	}
	if v.Err != "" {
		out = append(out, wrapLine(" "+t.theme.Warn().Render(SymWarn)+" "+v.Err, w)...)
	}
	if len(v.Entries) == 0 {
		msg := t.tr("Nenhuma lixeira nem resto da lista fechada na raiz deste disco.", "No trash folder or leftover from the closed list at the root of this disk.", "Ninguna papelera ni resto de la lista cerrada en la raíz de este disco.")
		if v.Incomplete {
			msg = t.tr("A leitura NÃO terminou: isto não quer dizer que não há lixeiras. Tecle c para ler de novo.", "Reading did NOT finish: this does not mean there are no trash folders. Press c to read again.", "La lectura NO terminó: esto no significa que no haya papeleras. Pulse c para leer de nuevo.")
		}
		return append(out, wrapLine(" "+msg, w)...)
	}
	hdr := len(out)
	narrow := w < 64
	for i, e := range v.Entries {
		cursor, box := " ", "[ ]"
		if i == t.ecur {
			cursor = ">"
		}
		switch {
		case !e.Markable:
			box = "[-]"
		case t.marked[t.mkey(v.ID, e.ID)]:
			box = "[x]"
		}
		name := e.Name
		if i == t.ecur {
			name = t.theme.Bold().Render(name)
		}
		line := " " + cursor + " " + box + " " + name
		if e.Explicit && e.Tag != "" {
			line += " · " + e.Tag
		}
		what := e.Category + " · " + e.Origin
		if !narrow {
			line += "  " + t.theme.Muted().Render("["+what+"]")
		}
		if s := t.size(e.Items, e.Bytes, e.Truncated); s != "" {
			line += " · " + s
		}
		if !e.Markable && e.Note != "" && !narrow {
			line += " · " + e.Note
		}
		out = append(out, clip(line, w))
	}
	return t.follow(out, hdr, t.ecur, h)
}

// Detail implementa Detailer: o disco ou a pasta sob o cursor, só com o que a aba já tem em memória.
func (t *LixTab) Detail(w, h int) string {
	if !t.usable() || t.asking || t.view || t.busy != lixIdle {
		return ""
	}
	d := newDetail(t.theme, w)
	if t.screen == lixDisks {
		if t.dcur < 0 || t.dcur >= len(t.info.Volumes) {
			return ""
		}
		v := t.info.Volumes[t.dcur]
		d.name(v.Name)
		d.para(v.Detail)
		if !v.Eligible {
			d.section(t.tr("Recusado", "Refused", "Rechazado"))
			d.para(v.Refusal)
			return d.render(h)
		}
		d.section(t.tr("Pode apagar", "Can delete", "Se puede borrar"))
		d.para(t.tr("Só as pastas da lista fechada, na raiz do disco, depois do plano e da confirmação digitada.", "Only the folders of the closed list, at the root of the disk, after the plan and the typed confirmation.", "Solo las carpetas de la lista cerrada, en la raíz del disco, tras el plan y la confirmación escrita."))
		for _, n := range v.Notes {
			d.section(t.tr("Nota", "Note", "Nota"))
			d.para(n)
		}
		return d.render(h)
	}
	v, ok := t.volume(t.disk)
	if !ok || t.ecur < 0 || t.ecur >= len(v.Entries) {
		return ""
	}
	e := v.Entries[t.ecur]
	d.name(e.Name)
	d.para(e.Category + " · " + e.Origin)
	if s := t.size(e.Items, e.Bytes, e.Truncated); s != "" {
		d.para(s)
	}
	d.section(t.tr("Estado", "State", "Estado"))
	switch {
	case !e.Markable:
		d.status(t.theme.Muted(), SymSkipped+" "+t.tr("só mostrar: não marca", "show only: cannot be marked", "solo mostrar: no se marca"))
		if e.Note != "" {
			d.para(e.Note)
		}
	case t.marked[t.mkey(v.ID, e.ID)]:
		d.status(t.theme.OK(), SymOK+" "+t.tr("marcada para apagar", "marked for deletion", "marcada para borrar"))
	default:
		d.status(t.theme.Muted(), SymPending+" "+t.tr("desmarcada", "unmarked", "desmarcada"))
	}
	if e.Markable && e.Note != "" {
		d.para(e.Note)
	}
	d.section(t.tr("Definitivo", "Final", "Definitivo"))
	d.para(t.tr("Apagar não manda para outra lixeira. Não há como desfazer.", "Deleting does not move to another trash. There is no undo.", "Borrar no manda a otra papelera. No hay forma de deshacer."))
	return d.render(h)
}
