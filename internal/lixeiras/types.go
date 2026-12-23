// Package lixeiras acha, nas raízes de SSD externo e pendrive, as pastas ocultas que ficam depois de excluir arquivos
// ($RECYCLE.BIN, .Trashes, .Trash-<uid>...) e os restos de sistema, sem diferenciar quem criou a pasta (docs/lixeiras.md).
//
// Três camadas, cada uma testável sozinha:
//
//	(a) Classify: pura. Nome + tipo de sistema de arquivos -> categoria, origem, marcada, apagável.
//	(b) ScanRoot: sobre uma raiz JÁ aberta (fs.FS). Tamanho e nº de itens sem seguir link nem atravessar dispositivo.
//	(c) ListVolumes: por SO, só pelo exec.ReadOnlyRunner. Lista os volumes e recusa os que não são externos, com o motivo.
//
// A leitura nunca escreve. O ÚNICO arquivo que apaga é apagar.go (só o Remove do *os.Root, item a item, ver docs/lixeiras.md); nada
// aqui monta, ejeta, muda permissão ou eleva (contrato_test.go).
package lixeiras

import (
	"io/fs"
	"time"
)

// Refusal é o motivo (código estável) de um volume não ser candidato.
type Refusal string

// Motivos de recusa. Na dúvida o volume é recusado.
const (
	RefNone       Refusal = ""
	RefSystem     Refusal = "sistema"             // é o volume do sistema ou parte do sistema
	RefSameDisk   Refusal = "mesmo-disco"         // está no mesmo disco físico que o sistema
	RefInternal   Refusal = "interno"             // disco interno
	RefNetwork    Refusal = "rede"                // compartilhamento de rede ou sistema virtual
	RefImage      Refusal = "imagem"              // imagem de disco do sistema
	RefUnknown    Refusal = "duvida"              // não deu para provar que é externo
	RefNotMounted Refusal = "nao-montado"         // existe, mas não está montado (nada é lido nem montado)
	RefIdentity   Refusal = "identidade"          // o ponto de montagem não é o dispositivo anunciado
	RefLink       Refusal = "ponto-e-link"        // o ponto de montagem é um link
	RefOpen       Refusal = "nao-abre"            // não foi possível abrir a raiz
	RefUnsupport  Refusal = "so-nao-suporta"      // sistema operacional sem suporte
	RefPartition  Refusal = "particao-de-sistema" // EFI, Recovery, reservada: partição de serviço, nunca de dados
)

// Volume é um volume visto pelo sistema. Os campos de texto vêm do disco e do sistema: só saem na tela/JSON limpos (textsafe).
type Volume struct {
	Mount       string  `json:"mount,omitempty"`  // ponto de montagem (macOS /Volumes/X, Linux /media/..., Windows E:\)
	Label       string  `json:"label,omitempty"`  // nome do volume
	FS          string  `json:"fs,omitempty"`     // ntfs, exfat, vfat, apfs, ext4...
	Device      string  `json:"device,omitempty"` // /dev/disk5s1, /dev/sdb1, \\?\Volume{...}\
	UUID        string  `json:"uuid,omitempty"`   // UUID/GUID/serial do volume (identidade)
	Disk        string  `json:"disk,omitempty"`   // disco físico (disk5, sdb, Disk 2)
	Dev         uint64  `json:"dev,omitempty"`    // st_dev esperado da raiz montada (0 = não se aplica)
	Serial      string  `json:"serial,omitempty"` // Windows: número de série do volume, conferido no handle
	Bus         string  `json:"bus,omitempty"`    // USB, Disk Image, ...
	Mounted     bool    `json:"mounted"`
	ReadOnly    bool    `json:"read_only"`
	CaseFold    bool    `json:"case_fold"` // o sistema de arquivos NÃO distingue maiúsculas
	Eligible    bool    `json:"eligible"`  // externo e provado: pode ser lido (e, no PR 2, apagado)
	Refusal     Refusal `json:"refusal,omitempty"`
	Detail      string  `json:"detail,omitempty"` // frase curta do motivo (do toolkit, não do disco)
	queryFailed bool    // o sistema não respondeu sobre este volume (não é o mesmo que ter saído)
}

// QueryFailed diz se o volume está assim porque a consulta ao sistema falhou.
func (v Volume) QueryFailed() bool { return v.queryFailed }

// EntryState é o resultado de olhar uma entrada da lista fechada.
type EntryState string

// Estados de uma entrada.
const (
	StateOK         EntryState = "ok"
	StateIgnored    EntryState = "ignorado"      // o tipo não é o esperado (link no lugar da pasta...): nunca apagado
	StateNoPerm     EntryState = "sem-permissao" // o sistema negou a leitura (macOS: Acesso Total ao Disco; Unix: root)
	StateError      EntryState = "erro"
	StateShowOnly   EntryState = "so-mostrar"
	StateReadOnlyFS EntryState = "somente-leitura"
)

// Entry é uma pasta (ou arquivo) da lista fechada achada na RAIZ do volume.
type Entry struct {
	Raw           string     `json:"-"`    // nome cru lido do diretório (o PR 2 reabre por ele, nunca pelo texto de tela)
	Name          string     `json:"name"` // Raw já escapado (textsafe)
	Pattern       string     `json:"pattern"`
	Category      Category   `json:"category"`
	Origin        Origin     `json:"origin"`
	DefaultMarked bool       `json:"default_marked"`
	Deletable     bool       `json:"deletable"` // da classificação E do estado: só true quando o PR 2 pode apagar
	Kind          string     `json:"kind"`      // pasta | arquivo | link | outro
	State         EntryState `json:"state"`
	Bytes         int64      `json:"bytes"`
	Items         int        `json:"items"`
	Truncated     bool       `json:"truncated"`    // o limite de leitura foi atingido: "pelo menos"
	NotFollowed   int        `json:"not_followed"` // links, pontos de reanálise e especiais dentro: contados, nunca seguidos
	OtherDevice   int        `json:"other_device"` // pastas em outro ponto de montagem dentro: ignoradas
	Unreadable    int        `json:"unreadable"`   // pastas internas que o sistema não deixou ler
	Err           string     `json:"err,omitempty"`
	// Why é o código do motivo de não vir marcada ou de não ser apagável por inteiro (WhyOtherDevice, WhyLinks,
	// WhyIncomplete, WhyNoEvidence, WhyReadOnly...). Vazio = sem ressalva.
	Why string `json:"why,omitempty"`
	// Evidence: o conteúdo provou que é uma lixeira (S-1-5-*, desktop.ini/INFO2, $I/$R, uid). Só importa para os nomes
	// ambíguos (RECYCLER, Recycled, .Trash).
	Evidence bool `json:"evidence"`
	// PermKind separa o porquê da negação: PermPrivacy (EPERM: a proteção de privacidade do macOS) ou PermMode (EACCES: dono
	// ou modo da pasta).
	PermKind string `json:"perm_kind,omitempty"`
	// NoRead: a própria pasta não tem bit de leitura (o .Trashes do Finder, modo 1333): o tamanho não dá para ler.
	NoRead bool `json:"no_read,omitempty"`
	// Owner: o id (uid ou SID) da pasta dentro de uma lixeira compartilhada, ou de um .Trash-<uid>.
	Owner string `json:"owner,omitempty"`
	// Explicit: não é da conta atual (ou não dá para provar): só sai se a pessoa escolher o item.
	Explicit bool `json:"explicit,omitempty"`
	// Stays: há mais coisas soltas na pasta compartilhada que não dá para provar de quem são; elas ficam.
	Stays bool `json:"stays,omitempty"`
	// Sub: só o CONTEÚDO desta subpasta é a entrada (macOS: ".Trashes/<uid>" do próprio usuário, quando o .Trashes não deixa
	// listar). Apagar esvazia a subpasta e nunca remove o .Trashes nem a subpasta. OtherSubs: existem outras subpastas (de outros
	// usuários) que o toolkit não vê nem apaga.
	Sub       string `json:"sub,omitempty"`
	OtherSubs bool   `json:"other_subs,omitempty"`

	// ident é a identidade (Lstat) da pasta de topo, ou da Sub, vista na leitura. O apagar a compara com os.SameFile logo antes
	// de tocar na pasta: pasta trocada depois da leitura = não é apagada.
	ident fs.FileInfo
	// top é a identidade da pasta compartilhada de cima (só quando Sub é a pasta de uma conta).
	top fs.FileInfo
	// peers são as contas vistas na mesma pasta compartilhada: se mudarem, o plano é mostrado de novo.
	peers string
	// foreign: lixeira que não é da conta atual (ou sem prova de dono).
	foreign bool
	// emptyShared: pasta compartilhada sem nada dentro (só ela sai, e só se continuar vazia).
	emptyShared bool
	flat        bool // $RECYCLE.BIN com $I/$R soltos, sem pasta de conta
}

// Códigos de Entry.Why e de Entry.PermKind.
const (
	WhyOtherDevice = "outro-ponto"      // há outro ponto de montagem dentro: não dá para apagar a pasta por inteiro
	WhyIncomplete  = "lista-incompleta" // a leitura da raiz não terminou: nada é apagável
	WhyNoEvidence  = "sem-prova"        // nome igual ao de uma lixeira, sem prova no conteúdo
	WhyReadOnly    = "somente-leitura"
	WhyTruncated   = "leitura-cortada" // a leitura bateu em MaxItems ou MaxDepth: o que há dentro não foi visto por inteiro
	WhyState       = "nao-lida"        // a pasta não foi lida por inteiro (permissão, erro, ignorada)
	WhyForeign     = "outra-conta"     // de outra conta ou computador, ou sem prova de dono: só por escolha explícita
	WhyUnproven    = "nao-provado"     // pasta compartilhada sem nenhuma pasta de conta e com algo que não dá para provar

	PermPrivacy = "privacidade" // EPERM
	PermMode    = "modo"        // EACCES
)

// Note é uma observação do toolkit sobre um volume (limite honesto).
type Note struct {
	Code string `json:"code"`
}

// VolumeReport junta o volume e o que se achou na raiz dele.
type VolumeReport struct {
	Volume  Volume  `json:"volume"`
	Entries []Entry `json:"entries"`
	Notes   []Note  `json:"notes,omitempty"`
	Err     string  `json:"err,omitempty"`
	// Incomplete: a leitura da raiz não terminou (erro no meio, corte em MaxRoot ou tempo). Nunca vira "nenhuma lixeira" e
	// nada na lista é apagável.
	Incomplete bool `json:"incomplete,omitempty"`
}

// Report é o resultado de `toolkit lixeiras`.
type Report struct {
	OS        string         `json:"os"`
	Generated time.Time      `json:"generated"`
	Volumes   []VolumeReport `json:"volumes"`
	// Skipped: leituras que não deram (comando ausente, permissão), com o motivo; nunca vira "nenhum volume" em silêncio.
	Skipped []string `json:"skipped,omitempty"`
}
