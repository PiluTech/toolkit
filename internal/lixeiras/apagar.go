package lixeiras

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/PiluTech/toolkit/internal/textsafe"
)

// apagar.go é o ÚNICO arquivo do pacote que decide o que apagar (contrato_test.go): arquivo e link saem pelo Remove do
// *os.Root; pasta, só pelo rmdirOnly (rmdir_unix.go e rmdir_windows.go). Regras (docs/lixeiras.md):
//
//   - Nunca RemoveAll, nunca Remove com caminho composto, nunca por caminho absoluto (única exceção: no Windows a pasta sai
//     pelo caminho obtido do handle da raiz, rmdir_windows.go; trocada uma pasta do meio nessa janela, o máximo que sai é uma
//     pasta VAZIA de mesmo nome, que pode ser fora do disco se a pasta do meio virar junção). Cada pasta é aberta como uma raiz própria
//     (openVerified, que usa os.Root.OpenRoot), a identidade do descritor aberto é comparada com a que o Lstat viu (os.SameFile) e só então se
//     apagam os nomes de UM componente, cada um depois do seu Lstat. O os.Root impede sair do volume, mas SEGUE link que fica
//     dentro dele: por isso um link trocado no lugar de uma pasta é pego pelo SameFile, nunca seguido.
//   - Link simbólico, junção e ponto de reanálise: remove-se o próprio link. Outro dispositivo dentro: não desce, não apaga.
//   - Antes de CADA pasta de topo: a identidade do volume é conferida de novo (st_dev/serial da raiz aberta e a reconsulta ao
//     sistema com UUID) e o portão (volumeGate/entryGate) é refeito, sem confiar em Entry.Deletable.
//   - Nunca eleva. O toolkit não muda permissão nem atributo; o que o sistema recusar fica no relatório, com o motivo. Limite:
//     no Windows, o Remove do Go em FAT/exFAT tira o somente leitura antes de apagar (docs/lixeiras.md, "Como apaga", 5).

// Códigos de ItemResult.Status.
const (
	StatusDone        = "apagado"
	StatusPartial     = "parcial"
	StatusSkipped     = "nao-apagado"
	StatusInterrupted = "interrompido"
)

// Códigos de Left.Code e de ItemResult.Reason.
const (
	LeftOtherDevice = "outro-ponto"
	LeftDepth       = "profundidade"
	LeftChanged     = "mudou"
	LeftNotEmpty    = "nao-vazia"
	LeftPerm        = "permissao"
	LeftError       = "erro"
	LeftGate        = "recusado"
	LeftIdentity    = "identidade"
	LeftInterrupted = "interrompido"
	LeftQuery       = "consulta"
	LeftGone        = "saiu" // ausente em duas consultas, antes de apagar qualquer coisa
)

const maxLeft = 50 // itens que sobraram detalhados por pasta; o resto só entra na conta

// Left é algo que ficou para trás, com o motivo.
type Left struct {
	Path string `json:"path"` // relativo à pasta de topo, já escapado
	Code string `json:"code"`
	Err  string `json:"err,omitempty"`
}

// ItemResult é o resultado de UMA pasta de topo.
type ItemResult struct {
	Name         string `json:"name"`
	Pattern      string `json:"pattern"`
	Origin       Origin `json:"origin"`
	Sub          string `json:"sub,omitempty"`
	PlannedItems int    `json:"planned_items"`
	PlannedBytes int64  `json:"planned_bytes"`
	RemovedItems int    `json:"removed_items"`
	RemovedBytes int64  `json:"removed_bytes"`
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"` // código (LeftGate, LeftChanged, LeftIdentity...) quando nada ou só parte saiu
	Detail       string `json:"detail,omitempty"` // texto do erro ou do portão
	Left         []Left `json:"left,omitempty"`
	LeftMore     int    `json:"left_more,omitempty"` // quantos ficaram além dos detalhados
}

// Result é o relatório de um volume.
type Result struct {
	Volume      Volume       `json:"volume"`
	Items       []ItemResult `json:"items"`
	Interrupted bool         `json:"interrupted,omitempty"`
	// BySystem: a interrupção veio de um sinal do sistema (SIGTERM/SIGHUP, ou SIGINT sem tecla na TUI), não do Ctrl+C digitado.
	BySystem bool   `json:"by_system,omitempty"`
	Aborted  string `json:"aborted,omitempty"` // a identidade do volume falhou no meio: o resto não foi tocado
	// QueryFailed: o que abortou foi a consulta ao sistema falhar, não o disco ter mudado.
	QueryFailed bool `json:"query_failed,omitempty"`
	// Gone: o que abortou foi o disco não aparecer mais (duas consultas), antes de apagar qualquer coisa.
	Gone bool `json:"gone,omitempty"`
	// Untouched: nenhum Remove chegou a ser chamado.
	Untouched bool `json:"untouched,omitempty"`
	// AnyRemoved: algum Remove deu certo (vale também para pasta vazia, que não entra em RemovedItems).
	AnyRemoved   bool  `json:"any_removed,omitempty"`
	RemovedItems int   `json:"removed_items"`
	RemovedBytes int64 `json:"removed_bytes"` // soma dos tamanhos dos arquivos comuns que saíram (medida do toolkit)
	// Free* são o espaço livre do volume lido antes e depois (medido, não calculado). Measured=false: não deu para medir e
	// nada se promete sobre o espaço liberado. No APFS (snapshots, liberação adiada) o livre pode não subir no mesmo valor.
	FreeBefore uint64 `json:"free_before,omitempty"`
	FreeAfter  uint64 `json:"free_after,omitempty"`
	Measured   bool   `json:"measured"`
}

// OK diz se tudo o que foi planejado saiu por inteiro.
func (r *Result) OK() bool {
	if r.Interrupted || r.Aborted != "" {
		return false
	}
	for _, it := range r.Items {
		if it.Status != StatusDone {
			return false
		}
	}
	return true
}

// Removed diz se algo saiu do disco. É o que decide a frase "nada foi apagado", nunca a contagem de itens.
func (r *Result) Removed() bool { return r.AnyRemoved || r.RemovedItems > 0 }

// Complete diz se tudo o que o plano tinha saiu (ou já não existia).
func (r *Result) Complete() bool {
	if r.Aborted != "" || len(r.Items) == 0 {
		return false
	}
	for _, it := range r.Items {
		if it.Status != StatusDone {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------------------------------------------------
// Portões: refeitos aqui, sem confiar na tela nem em Entry.Deletable.

// ErrGate é a recusa de um portão (o motivo vem no texto).
var ErrGate = errors.New("recusado")

func gate(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrGate, fmt.Sprintf(format, a...))
}

// volumeGate: só um volume externo PROVADO chega ao apagar. Sistema, interno, rede, imagem, partição de serviço (EFI...),
// não montado, sem UUID, somente leitura e NTFS no macOS nunca passam, seja qual for o estado da lista.
func volumeGate(goos string, v Volume) error {
	switch {
	case isSystemRootMount(goos, v.Mount):
		return gate("a raiz ou a unidade do sistema nunca é apagada")
	case v.Refusal != RefNone:
		return gate("volume recusado (%s)", v.Refusal)
	case !v.Eligible || !v.Mounted || v.Mount == "":
		return gate("volume não é um candidato montado")
	case !validUUID(v.UUID):
		return gate("volume sem UUID")
	case v.ReadOnly:
		return gate("volume somente leitura")
	case goos == "darwin" && (v.FS == "ntfs" || v.FS == "ntfs3"):
		return gate("NTFS no macOS é só leitura")
	case goos != "windows" && v.Dev == 0:
		return gate("dispositivo desconhecido")
	case goos == "windows" && v.Serial == "":
		return gate("sem número de série do volume")
	}
	return nil
}

// isSystemRootMount: "/" (qualquer forma: "//", "/.") e, no Windows, a unidade do sistema (%SystemDrive%, padrão C:). É verificado
// pelo ponto de montagem em si, além da recusa que a listagem já faz: o portão não confia em Refusal nem em Eligible.
func isSystemRootMount(goos, mount string) bool {
	m := strings.TrimSpace(mount)
	if goos == "windows" {
		drive := strings.ToUpper(strings.TrimSpace(os.Getenv("SystemDrive")))
		if drive == "" {
			drive = "C:"
		}
		return strings.EqualFold(strings.TrimRight(m, `\/`), strings.TrimRight(drive, `\/`))
	}
	return m != "" && path.Clean(m) == "/"
}

// entryGate: a entrada é da lista fechada e apagável, lida por inteiro, sem outro ponto de montagem dentro.
func entryGate(v Volume, e Entry) error {
	spec, ok := Classify(e.Raw, v.CaseFold)
	switch {
	case !ok || spec.Key != e.Pattern:
		return gate("nome fora da lista fechada")
	case !spec.Deletable || spec.Category == CatShowOnly:
		return gate("só mostrar: nunca é apagado")
	case ambiguous[spec.Key] && !e.Evidence:
		return gate("nome ambíguo sem prova no conteúdo")
	case !e.Deletable:
		return gate("a leitura não o marcou como apagável")
	case e.State != StateOK || e.Unreadable > 0 || e.Truncated || e.OtherDevice > 0:
		return gate("a pasta não foi lida por inteiro ou tem outro ponto de montagem dentro")
	case e.ident == nil:
		return gate("sem identidade lida")
	case (spec.WantDir && e.Kind != "pasta") || (!spec.WantDir && e.Kind != "arquivo"):
		return gate("o tipo não é o esperado")
	case e.OtherSubs && (spec.Key != ".Trashes" || !strings.HasPrefix(e.Sub, e.Raw+"/")):
		return gate("subpasta própria só vale para o .Trashes")
	case e.Sub != "" && (!sharedPattern(spec.Key) || !validOwner(spec.Key, e.Owner) || e.Sub != e.Raw+"/"+e.Owner):
		return gate("a subpasta não é a pasta de uma conta")
	}
	return nil
}

// choiceGate recalcula de quem é a lixeira com a conta que está rodando AGORA: a que não é dela só passa se a pessoa a
// escolheu (chosen). Vale mesmo para uma entrada que diga vir marcada.
func (p *Prepared) choiceGate(e Entry) error {
	spec, ok := Classify(e.Raw, p.Volume.CaseFold)
	if !ok || spec.Category != CatTrash || p.chosen[EntryKey(e)] {
		return nil
	}
	uid, known := p.deps.uid()
	a := account{goos: p.goos, uid: uid, uidKnown: known, sid: p.deps.sid()}
	if a.mine(e, spec) {
		return nil
	}
	return gate("não é da conta atual (ou não dá para provar) e não foi escolhida")
}

// ---------------------------------------------------------------------------------------------------------------------
// Seleção

// IncludeError é um nome de --incluir que não vale.
type IncludeError struct {
	Name   string
	Reason string // "desconhecido", "so-mostrar", "lixeira"
}

func (e *IncludeError) Error() string { return "--incluir " + textsafe.Line(e.Name) + ": " + e.Reason }

// IncludeNames são os restos de sistema que --incluir aceita (e só eles), na ordem da documentação.
func IncludeNames() []string {
	return []string{".Spotlight-V100", ".fseventsd", ".TemporaryItems", ".DS_Store", "._*"}
}

// ParseInclude valida os nomes de --incluir ANTES de qualquer leitura: só restos de sistema da lista, sem maiúsculas ASCII
// distintas. Lixeira, "só mostrar" e nome desconhecido são erro. Devolve os padrões canônicos (Entry.Pattern).
func ParseInclude(names []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, n := range names {
		found := ""
		for _, k := range IncludeNames() {
			if lowerASCII(n) == lowerASCII(k) {
				found = k
			}
		}
		if found != "" {
			out[found] = true
			continue
		}
		reason := "desconhecido"
		if spec, ok := Classify(n, true); ok && n != "._" {
			switch {
			case spec.Category == CatShowOnly || !spec.Deletable:
				reason = "so-mostrar"
			case spec.Category == CatTrash:
				reason = "lixeira"
			}
		}
		return nil, &IncludeError{Name: n, Reason: reason}
	}
	return out, nil
}

// Markable diz se a entrada pode ser marcada para apagar: apagável pela classificação e pela leitura, e ou vem marcada (lixeira
// com nome específico ou com prova no conteúdo) ou é resto de sistema (só entra se a pessoa pedir). Nome ambíguo sem prova, "só
// mostrar" e subpasta própria já vazia nunca são marcáveis. É o que a tela deixa marcar; o portão do apagar refaz a conta.
func Markable(e Entry) bool {
	if !e.Deletable || (e.OtherSubs && e.Items == 0) {
		return false
	}
	return e.DefaultMarked || e.Explicit || e.Category == CatLeftover
}

// EntryKey identifica uma entrada entre uma leitura e outra (o nome cru e a subpasta): é o que a tela guarda ao marcar.
func EntryKey(e Entry) string { return e.Raw + "\x00" + e.Sub }

// SelectBy escolhe, entre as entradas lidas, as marcáveis que want aceita. Select é o caso da CLI; a tela escolhe uma a uma.
func SelectBy(es []Entry, want func(Entry) bool) []Entry {
	var out []Entry
	for _, e := range es {
		if Markable(e) && want(e) {
			out = append(out, e)
		}
	}
	return out
}

// Select escolhe, entre as entradas lidas, o que o apagar leva: o que vem marcado E é apagável, mais os restos de sistema
// pedidos por --incluir (também só se apagáveis). Nome ambíguo sem prova nunca vem marcado, então nunca entra.
// chosen leva os itens de outra conta ou computador nomeados pela pessoa (EntryKey); sem ele, nenhum entra.
func Select(es []Entry, include, chosen map[string]bool) []Entry {
	return SelectBy(es, includeWant(include, chosen))
}

func includeWant(include, chosen map[string]bool) func(Entry) bool {
	return func(e Entry) bool {
		return e.DefaultMarked || (e.Category == CatLeftover && include[e.Pattern]) || (e.Explicit && chosen[EntryKey(e)])
	}
}

// SameSelection diz se o plano visto pelo usuário (shown) ainda vale diante da leitura nova (fresh): as mesmas pastas, as
// mesmas identidades e sem crescimento grande. Encolher não invalida. Qualquer diferença = mostrar de novo.
func SameSelection(shown, fresh []Entry) bool {
	if len(shown) != len(fresh) {
		return false
	}
	for i := range shown {
		a, b := shown[i], fresh[i]
		if a.Raw != b.Raw || a.Sub != b.Sub || a.Kind != b.Kind || a.Owner != b.Owner || a.Explicit != b.Explicit || a.peers != b.peers || statOwner(a.ident) != statOwner(b.ident) {
			return false
		}
		// SameFile sozinho não percebe uma pasta recriada que herdou o mesmo inode (ext4 reaproveita): o ModTime da pasta de topo
		// também tem de ser o mesmo. Qualquer mudança dentro dela também mexe nele, e então o plano é mostrado de novo (conservador).
		if a.ident != nil && b.ident != nil && (!os.SameFile(a.ident, b.ident) || !a.ident.ModTime().Equal(b.ident.ModTime())) {
			return false
		}
		if b.Items > a.Items+a.Items/10+100 || b.Bytes > a.Bytes+a.Bytes/10+1_000_000 {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------------------------------------------------
// Preparar

// Prepared é um volume aberto, com a identidade provada e o plano lido de novo, pronto para ser confirmado e executado. Mantém
// a raiz aberta: as pastas são apagadas por ela. Quem chama fecha com Close.
type Prepared struct {
	Volume Volume
	items  []Entry
	goos   string
	deps   Deps
	lim    Limits
	root   *os.Root
	ro     bool
	want   func(Entry) bool
	// chosen: EntryKey dos itens que só entram por escolha explícita e que a pessoa escolheu.
	chosen map[string]bool
	// emptied: lixeiras compartilhadas de onde esta execução já tirou algo (o ModTime delas deixou de valer).
	emptied map[string]bool
	// touched: algum Remove já foi chamado. A partir daí o volume ausente aborta sem nova consulta.
	touched bool
	// removed: algum Remove deu certo.
	removed bool
}

// Items é o plano atual (o que a leitura mais recente selecionou).
func (p *Prepared) Items() []Entry { return append([]Entry(nil), p.items...) }

// Close fecha a raiz do volume.
func (p *Prepared) Close() {
	if p.root != nil {
		_ = p.root.Close()
		p.root = nil
	}
}

// Prepare abre o volume (identidade no descritor e reconsulta ao sistema com UUID), lê a raiz de novo e seleciona o plano.
// Volume que não passa no portão, lista incompleta e leitura que falha são erro: nada fica apagável na dúvida.
func Prepare(ctx context.Context, goos string, d Deps, v Volume, lim Limits, include, chosen map[string]bool) (*Prepared, error) {
	return PrepareBy(ctx, goos, d, v, lim, includeWant(include, chosen), chosen)
}

// PrepareBy é o Prepare em que quem chama (a tela) diz, entrada por entrada, o que quer apagar. Só entram as marcáveis
// (Markable) que want aceita: want nunca afrouxa o portão, só restringe.
func PrepareBy(ctx context.Context, goos string, d Deps, v Volume, lim Limits, want func(Entry) bool, chosen map[string]bool) (*Prepared, error) {
	if err := volumeGate(goos, v); err != nil {
		return nil, err
	}
	root, err := OpenVolume(ctx, goos, d, v)
	if err != nil {
		return nil, err
	}
	p := &Prepared{Volume: v, goos: goos, deps: d, lim: lim, root: root, want: want, chosen: chosen,
		ro: v.ReadOnly || (goos == "darwin" && (v.FS == "ntfs" || v.FS == "ntfs3"))}
	if _, err := p.Rescan(ctx); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

// Rescan lê a raiz de novo e troca o plano. changed = o plano novo não é o que estava (mesmas pastas, mesmas identidades,
// sem crescimento grande: SameSelection).
func (p *Prepared) Rescan(ctx context.Context) (changed bool, err error) {
	if p.root == nil {
		return false, errors.New("volume fechado")
	}
	scan := ScanRoot
	if p.deps.scanRoot != nil {
		scan = p.deps.scanRoot
	}
	sctx, cancel := context.WithTimeout(ctx, p.lim.volumeTimeout())
	defer cancel()
	uid, uidKnown := p.deps.uid()
	rs, err := scan(sctx, NewRootTreeAt(p.root, p.Volume.Mount), Options{Fold: p.Volume.CaseFold, ReadOnly: p.ro, Limits: p.lim, GOOS: p.goos, UID: uid, UIDKnown: uidKnown, SID: p.deps.sid()})
	if err != nil {
		return false, err
	}
	if rs.Incomplete {
		return false, fmt.Errorf("%w: a leitura da raiz não terminou (%s)", ErrGate, rs.Err)
	}
	fresh := SelectBy(rs.Entries, func(e Entry) bool { return p.want(e) && (!e.Explicit || p.chosen[EntryKey(e)]) })
	changed = p.items != nil && !SameSelection(p.items, fresh)
	p.items = fresh
	return changed, nil
}

// ---------------------------------------------------------------------------------------------------------------------
// Abrir uma pasta com a identidade provada

// sameFn compara duas identidades de arquivo (os.SameFile; o teste troca por um dublê que SEMPRE diz "igual", para forçar o
// reaproveitamento de inode que o ext4 faz de verdade).
type sameFn func(a, b fs.FileInfo) bool

func (d Deps) same() sameFn {
	if d.sameFile != nil {
		return d.sameFile
	}
	return os.SameFile
}

var errChanged = errors.New("a pasta mudou entre a leitura e a abertura")

// verifyOpened é a conferência feita COM O DESCRITOR AINDA ABERTO (com ele aberto o inode não pode ser reaproveitado por outra
// pasta): before é o Lstat de antes de abrir, st o Stat(".") do descritor e after o Lstat do NOME de novo. O nome tem de ser
// pasta de verdade (nem link, nem junção/ponto de reanálise), os três têm de ser o mesmo arquivo e ter o MESMO ModTime. O
// ModTime pega a pasta apagada e recriada que herdou o mesmo inode (o ext4 faz isso logo em seguida): o SameFile sozinho dá "igual".
//
// O programa não muda o ModTime entre as leituras (só lê e, depois da conferência, apaga DENTRO da pasta). Limite que sobra:
// FAT/exFAT guardam o tempo com resolução de 2 s (e inode sintético): uma pasta recriada com o mesmo inode na mesma janela de 2 s
// não é percebida por este teste (docs/lixeiras.md).
func verifyOpened(same sameFn, before, st, after fs.FileInfo) error {
	if before == nil || st == nil || after == nil || !st.IsDir() || kindOf(after) != "pasta" {
		return errChanged
	}
	if !same(before, st) || !same(after, st) {
		return errChanged
	}
	if !st.ModTime().Equal(before.ModTime()) || !after.ModTime().Equal(before.ModTime()) {
		return errChanged
	}
	if bd, ok := deviceOf(before); ok {
		if ad, ok := deviceOf(after); !ok || ad != bd {
			return errChanged
		}
	}
	return nil
}

// openVerified abre parent/name como raiz própria e só a devolve se verifyOpened passar. É o ÚNICO jeito de descer numa pasta
// (usado pela pasta de topo, por cada subpasta e pelo .Trashes/<uid>). O OpenRoot SEGUE link que fica dentro da raiz: sem esta
// conferência, um link trocado no lugar da pasta faria o apagar entrar na pasta do alvo.
func openVerified(d Deps, parent *os.Root, name string, before fs.FileInfo) (*os.Root, error) {
	if d.beforeOpen != nil {
		d.beforeOpen(parent, name) // a janela em que um atacante trocaria a pasta (só teste)
	}
	sub, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	st, err := sub.Stat(".")
	if err != nil {
		_ = sub.Close()
		return nil, err
	}
	after, err := parent.Lstat(name)
	if err != nil {
		_ = sub.Close()
		return nil, fmt.Errorf("%w: %w", errChanged, err)
	}
	if err := verifyOpened(d.same(), before, st, after); err != nil {
		_ = sub.Close()
		return nil, err
	}
	return sub, nil
}

// ---------------------------------------------------------------------------------------------------------------------
// Executar

// rm é a ÚNICA saída para apagar: dir diz que o que se provou foi uma pasta, e então só uma pasta sai (rmdir.go).
func (d Deps) rm(r *os.Root, name string, dir bool) error {
	if d.remove != nil {
		return d.remove(r, name, dir)
	}
	return removeReal(r, name, dir)
}

func removeReal(r *os.Root, name string, dir bool) error {
	if !dir {
		return r.Remove(name)
	}
	err := rmdirOnly(r, name)
	if errors.Is(err, errReadOnlyDir) {
		return r.Remove(name)
	}
	return err
}

// recheck confere a identidade do volume DE NOVO: o descritor aberto (st_dev/serial) e a reconsulta ao sistema (nó, dev,
// serial e o mesmo UUID, não vazio).
func (p *Prepared) recheck(ctx context.Context) error {
	if err := checkIdentity(p.root, p.Volume); err != nil {
		return fmt.Errorf("%w: %w", ErrIdentity, err)
	}
	return p.deps.reconfirm(ctx, p.goos, p.Volume, !p.touched, func() error { return checkIdentity(p.root, p.Volume) })
}

// Execute apaga o plano, uma pasta de topo por vez. Ctrl+C (contexto cancelado) para ENTRE os itens e dentro da pasta, e o
// relatório diz o que saiu e o que ficou. Falha em uma pasta não impede as outras; falha de identidade do volume interrompe o
// volume inteiro (o resto não é tocado).
func (p *Prepared) Execute(ctx context.Context) *Result {
	res := &Result{Volume: p.Volume}
	free := p.deps.freeFn()
	before, errBefore := free(p.root)
	for _, e := range p.items {
		it := ItemResult{Name: e.Name, Pattern: e.Pattern, Origin: e.Origin, Sub: textsafe.Line(e.Sub), PlannedItems: e.Items, PlannedBytes: e.Bytes}
		switch {
		case res.Aborted != "":
			code := LeftIdentity
			switch {
			case res.QueryFailed:
				code = LeftQuery
			case res.Gone:
				code = LeftGone
			}
			it.Status, it.Reason, it.Detail = StatusSkipped, code, res.Aborted
		case ctx.Err() != nil:
			res.Interrupted = true
			it.Status, it.Reason = StatusInterrupted, LeftInterrupted
		default:
			p.removeTop(ctx, e, &it)
			if it.Reason == LeftIdentity || it.Reason == LeftQuery || it.Reason == LeftGone {
				res.Aborted, res.QueryFailed, res.Gone = it.Detail, it.Reason == LeftQuery, it.Reason == LeftGone
			}
			if ctx.Err() != nil {
				res.Interrupted = true
			}
		}
		res.Items = append(res.Items, it)
		res.RemovedItems += it.RemovedItems
		res.RemovedBytes += it.RemovedBytes
	}
	res.Untouched, res.AnyRemoved = !p.touched, p.removed
	// o livre é MEDIDO antes e depois (a medida final não usa o contexto: roda também depois do Ctrl+C)
	if after, err := free(p.root); err == nil && errBefore == nil {
		res.FreeBefore, res.FreeAfter, res.Measured = before, after, true
	}
	return res
}

// skip fecha o item sem apagar nada.
func skip(it *ItemResult, code string, err error) {
	it.Status, it.Reason = StatusSkipped, code
	if err != nil {
		it.Detail = textsafe.Line(err.Error())
	}
}

// removeTop apaga UMA pasta de topo (ou arquivo da lista), refazendo os portões e a identidade antes de tocar em qualquer coisa.
func (p *Prepared) removeTop(ctx context.Context, e Entry, it *ItemResult) {
	if err := volumeGate(p.goos, p.Volume); err != nil {
		skip(it, LeftGate, err)
		return
	}
	if err := entryGate(p.Volume, e); err != nil {
		skip(it, LeftGate, err)
		return
	}
	if err := p.choiceGate(e); err != nil {
		skip(it, LeftGate, err)
		return
	}
	if err := p.recheck(ctx); err != nil {
		if ctx.Err() != nil { // Ctrl+C durante a conferência não é falha de identidade
			it.Status, it.Reason = StatusInterrupted, LeftInterrupted
			return
		}
		code := LeftIdentity
		switch {
		case errors.Is(err, ErrQuery):
			code = LeftQuery
		case errors.Is(err, ErrGone) && !p.touched:
			code = LeftGone
		}
		skip(it, code, err)
		return
	}
	rfi, err := p.root.Lstat(".")
	if err != nil {
		skip(it, LeftError, err)
		return
	}
	rootDev, rootKnown := deviceOf(rfi)
	t := &tally{ctx: ctx, deps: p.deps, touched: &p.touched, anyRemoved: &p.removed, rootDev: rootDev, rootKnown: rootKnown, maxDepth: p.lim.depth()}

	switch {
	case e.OtherSubs:
		p.emptyOwnTrashes(e, it, t)
	case e.Sub != "":
		p.removeOwnerDir(e, it, t)
	case e.flat:
		p.removeFlat(e, it, t)
	case sharedPattern(e.Pattern):
		p.removeEmptyShared(e, it, t)
	case e.Kind == "arquivo":
		p.removeFileEntry(e, it, t)
	default:
		p.removeDirEntry(e, it, t)
	}
	t.finish(it)
}

func (p *Prepared) removeFileEntry(e Entry, it *ItemResult, t *tally) {
	fi, err := p.root.Lstat(e.Raw)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			it.Status = StatusDone // já não existe
			return
		}
		skip(it, LeftError, err)
		return
	}
	if kindOf(fi) != "arquivo" || !p.deps.same()(fi, e.ident) || fi.Size() != e.ident.Size() || !fi.ModTime().Equal(e.ident.ModTime()) {
		skip(it, LeftChanged, nil)
		return
	}
	t.remove(p.root, e.Raw, "", fi)
}

func (p *Prepared) removeDirEntry(e Entry, it *ItemResult, t *tally) {
	fi, err := p.root.Lstat(e.Raw)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			it.Status = StatusDone
			return
		}
		skip(it, LeftError, err)
		return
	}
	if kindOf(fi) != "pasta" || !p.deps.same()(fi, e.ident) || !fi.ModTime().Equal(e.ident.ModTime()) || (t.rootKnown && !sameDev(fi, t.rootDev)) {
		skip(it, LeftChanged, nil)
		return
	}
	sub, err := openVerified(p.deps, p.root, e.Raw, fi)
	if err != nil {
		if errors.Is(err, errChanged) {
			skip(it, LeftChanged, nil)
		} else {
			skip(it, leftCode(err), err)
		}
		return
	}
	t.empty(sub, "", 0)
	_ = sub.Close() // antes de remover a própria pasta (no Windows não se remove pasta aberta)
	if t.interrupted || len(t.left)+t.leftMore > 0 {
		return
	}
	// RemovedItems conta o que havia DENTRO da pasta (como Entry.Items do plano): a própria pasta de topo não entra na conta
	before := t.removed
	t.remove(p.root, e.Raw, "", fi)
	if t.removed > before {
		t.removed--
	}
}

// removeOwnerDir apaga a pasta de UMA conta dentro de uma lixeira compartilhada, e a de cima só se ela ficar vazia. A de
// cima é conferida pela identidade sem o ModTime (apagar a pasta de outra conta escolhida antes o muda); a da conta, por
// inteiro. O apagar só desce no nome provado (only): o que mais houver ou surgir ali fica.
func (p *Prepared) removeOwnerDir(e Entry, it *ItemResult, t *tally) {
	fi, err := p.root.Lstat(e.Raw)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			it.Status = StatusDone
			return
		}
		skip(it, LeftError, err)
		return
	}
	// antes de esta execução tirar algo de lá, o ModTime também tem de ser o do plano (pasta recriada no mesmo inode)
	if kindOf(fi) != "pasta" || e.top == nil || !p.deps.same()(fi, e.top) || (!p.emptied[e.Raw] && !fi.ModTime().Equal(e.top.ModTime())) || (t.rootKnown && !sameDev(fi, t.rootDev)) {
		skip(it, LeftChanged, nil)
		return
	}
	top, err := openVerified(p.deps, p.root, e.Raw, fi)
	if err != nil {
		if errors.Is(err, errChanged) {
			skip(it, LeftChanged, nil)
		} else {
			skip(it, leftCode(err), err)
		}
		return
	}
	defer func() { _ = top.Close() }()
	sfi, err := top.Lstat(e.Owner)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			it.Status = StatusDone
			return
		}
		skip(it, LeftError, err)
		return
	}
	if kindOf(sfi) != "pasta" || !p.deps.same()(sfi, e.ident) || !sfi.ModTime().Equal(e.ident.ModTime()) || statOwner(sfi) != statOwner(e.ident) || (t.rootKnown && !sameDev(sfi, t.rootDev)) {
		skip(it, LeftChanged, nil)
		return
	}
	if p.deps.afterProof != nil {
		p.deps.afterProof()
	}
	t.only, t.onlyDirs = map[string]bool{e.Owner: true}, true
	if p.emptied == nil {
		p.emptied = map[string]bool{}
	}
	p.emptied[e.Raw] = true
	t.empty(top, "", 0)
	if t.interrupted || len(t.left)+t.leftMore > 0 {
		return
	}
	if _, err := top.Lstat(e.Owner); errors.Is(err, fs.ErrNotExist) && t.removed > 0 {
		t.removed-- // como nas outras: Items conta o que havia DENTRO da pasta
	}
	_ = top.Close() // no Windows não se remove pasta aberta
	// a de cima só sai se ficar vazia: com algo dentro o Remove falha, e isso não é falha do apagar
	if now, err := p.root.Lstat(e.Raw); err == nil && kindOf(now) == "pasta" && p.deps.same()(now, e.top) {
		*t.touched = true
		if p.deps.rm(p.root, e.Raw, true) == nil {
			*t.anyRemoved = true
		}
	}
}

// removeEmptyShared tira uma lixeira compartilhada que não tinha nada dentro. Nunca desce nela: se algo surgiu, o Remove
// falha e tudo fica.
func (p *Prepared) removeEmptyShared(e Entry, it *ItemResult, t *tally) {
	fi, err := p.root.Lstat(e.Raw)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			it.Status = StatusDone
			return
		}
		skip(it, LeftError, err)
		return
	}
	if !e.emptyShared || kindOf(fi) != "pasta" || !p.deps.same()(fi, e.ident) || !fi.ModTime().Equal(e.ident.ModTime()) {
		skip(it, LeftChanged, nil)
		return
	}
	before := t.removed
	t.remove(p.root, e.Raw, "", fi)
	if t.removed > before {
		t.removed--
	}
}

// removeFlat apaga os $I/$R soltos de uma $RECYCLE.BIN sem pasta de conta: refaz a prova no descritor aberto, apaga só os nomes
// provados e tira a pasta só se ficar vazia.
func (p *Prepared) removeFlat(e Entry, it *ItemResult, t *tally) {
	fi, err := p.root.Lstat(e.Raw)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			it.Status = StatusDone
			return
		}
		skip(it, LeftError, err)
		return
	}
	if kindOf(fi) != "pasta" || !p.deps.same()(fi, e.ident) || !fi.ModTime().Equal(e.ident.ModTime()) || (t.rootKnown && !sameDev(fi, t.rootDev)) {
		skip(it, LeftChanged, nil)
		return
	}
	sub, err := openVerified(p.deps, p.root, e.Raw, fi)
	if err != nil {
		if errors.Is(err, errChanged) {
			skip(it, LeftChanged, nil)
		} else {
			skip(it, leftCode(err), err)
		}
		return
	}
	defer func() { _ = sub.Close() }()
	l, err := listShared(FromFS(sub.FS()), ".", e.Pattern)
	if err != nil || !l.flat() {
		skip(it, LeftChanged, err)
		return
	}
	if p.deps.afterProof != nil {
		p.deps.afterProof()
	}
	t.only = map[string]bool{}
	for _, n := range l.items {
		t.only[n] = true
	}
	t.empty(sub, "", 0)
	_ = sub.Close() // antes de remover a própria pasta (no Windows não se remove pasta aberta)
	if t.interrupted || len(t.left)+t.leftMore > 0 {
		return
	}
	// com algo dentro (desktop.ini, o que surgiu) ela fica; se o nome já não é pasta, o relatório diz
	if errors.Is(p.deps.rm(p.root, e.Raw, true), errNotDir) {
		t.addLeft(".", LeftChanged, nil)
	}
}

// emptyOwnTrashes esvazia o CONTEÚDO de .Trashes/<uid> (do próprio usuário). Nunca remove o .Trashes nem a subpasta, e não toca
// nas subpastas dos outros usuários.
func (p *Prepared) emptyOwnTrashes(e Entry, it *ItemResult, t *tally) {
	uid, ok := p.deps.uid()
	parent, name, cut := strings.Cut(e.Sub, "/")
	if !ok || !cut || p.goos != "darwin" || parent != e.Raw || name != strconv.Itoa(uid) {
		skip(it, LeftGate, errors.New("subpasta própria inválida"))
		return
	}
	sub, sfi, err := openOwnSubRoot(p.deps, p.root, p.Volume.Mount, parent, name, uid)
	if err != nil {
		skip(it, LeftChanged, err)
		return
	}
	defer func() { _ = sub.Close() }()
	if !p.deps.same()(sfi, e.ident) || !sfi.ModTime().Equal(e.ident.ModTime()) {
		skip(it, LeftChanged, nil)
		return
	}
	t.empty(sub, "", 0)
}

// ---------------------------------------------------------------------------------------------------------------------

// tally junta o que saiu e o que ficou de UMA pasta de topo.
type tally struct {
	ctx         context.Context
	deps        Deps
	rootDev     uint64
	rootKnown   bool
	maxDepth    int
	removed     int
	bytes       int64
	left        []Left
	leftMore    int
	interrupted bool
	// lixeira compartilhada: no primeiro nível só estes nomes, já provados, são apagados (nil = tudo); onlyDirs: têm de ser pasta
	only       map[string]bool
	onlyDirs   bool
	touched    *bool
	anyRemoved *bool
}

func (t *tally) addLeft(rel, code string, err error) {
	if len(t.left) >= maxLeft {
		t.leftMore++
		return
	}
	l := Left{Path: textsafe.Line(rel), Code: code}
	if err != nil {
		l.Err = textsafe.Line(err.Error())
	}
	t.left = append(t.left, l)
}

// remove apaga UM nome (um componente) da raiz dir. Link, junção e ponto de reanálise saem como eles mesmos (nunca seguidos:
// o Remove do os.Root não segue o último componente). Arquivo que já sumiu não é falha.
func (t *tally) remove(dir *os.Root, name, rel string, fi fs.FileInfo) {
	*t.touched = true
	err := t.deps.rm(dir, name, fi != nil && kindOf(fi) == "pasta")
	switch {
	case errors.Is(err, errNotDir):
		t.addLeft(rel+name, LeftChanged, nil)
	case err == nil:
		*t.anyRemoved = true
		t.removed++
		if fi != nil && fi.Mode().IsRegular() {
			t.bytes += fi.Size()
		}
	case errors.Is(err, fs.ErrNotExist):
		// já saiu (no FAT/exFAT o sistema remove o ._x junto com o x)
	case errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, fs.ErrExist):
		t.addLeft(rel+name, LeftNotEmpty, nil)
	case errors.Is(err, fs.ErrPermission):
		t.addLeft(rel+name, LeftPerm, err)
	default:
		t.addLeft(rel+name, LeftError, err)
	}
}

// empty apaga o que há dentro de dir (uma raiz própria, já com a identidade conferida), item a item. Lê TODOS os nomes antes de
// apagar o primeiro (apagar durante a leitura em lotes pode pular entradas). Não segue nada, não atravessa dispositivo.
func (t *tally) empty(dir *os.Root, rel string, depth int) {
	names, err := readNames(dir)
	if err != nil {
		t.addLeft(rel+".", leftCode(err), err)
	}
	for _, n := range names {
		if depth == 0 && t.only != nil && !t.only[n] {
			continue // o resto da lixeira compartilhada não é deste item
		}
		if t.ctx.Err() != nil { // Ctrl+C é conferido a cada item
			t.interrupted = true
		}
		if t.interrupted {
			t.addLeft(rel+n, LeftInterrupted, nil)
			continue
		}
		fi, err := dir.Lstat(n)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				t.addLeft(rel+n, LeftError, err)
			}
			continue
		}
		if depth == 0 && t.onlyDirs && kindOf(fi) != "pasta" {
			t.addLeft(rel+n, LeftChanged, nil)
			continue
		}
		if kindOf(fi) != "pasta" {
			t.remove(dir, n, rel, fi) // arquivo, link, ponto de reanálise, pipe, socket, dispositivo: o próprio item
			continue
		}
		if t.rootKnown && !sameDev(fi, t.rootDev) {
			t.addLeft(rel+n, LeftOtherDevice, nil)
			continue
		}
		if depth+1 >= t.maxDepth {
			t.addLeft(rel+n, LeftDepth, nil)
			continue
		}
		child, err := openVerified(t.deps, dir, n, fi)
		if err != nil {
			if errors.Is(err, errChanged) {
				t.addLeft(rel+n, LeftChanged, nil)
			} else {
				t.addLeft(rel+n, leftCode(err), err)
			}
			continue
		}
		before := t.leftMore + len(t.left)
		t.empty(child, rel+n+"/", depth+1)
		_ = child.Close()
		if t.leftMore+len(t.left) > before || t.interrupted {
			continue // sobrou algo dentro: a pasta não sai (e não se insiste)
		}
		t.remove(dir, n, rel, fi)
	}
}

func leftCode(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return LeftPerm
	}
	return LeftError
}

func readNames(dir *os.Root) ([]string, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.Readdirnames(-1)
}

// finish fecha o ItemResult com o que o tally contou.
func (t *tally) finish(it *ItemResult) {
	if it.Status == StatusSkipped {
		return
	}
	it.RemovedItems, it.RemovedBytes, it.Left, it.LeftMore = t.removed, t.bytes, t.left, t.leftMore
	switch {
	case t.interrupted:
		it.Status, it.Reason = StatusInterrupted, LeftInterrupted
	case len(t.left)+t.leftMore > 0:
		it.Status, it.Reason = StatusPartial, t.left[0].Code
		if t.removed == 0 {
			it.Status = StatusSkipped
		}
	default:
		it.Status = StatusDone
	}
}
