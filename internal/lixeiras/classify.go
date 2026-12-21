package lixeiras

import "strings"

// Category separa o que vem marcado por padrão (lixeira), o que o sistema recria sozinho (resto) e o que só se mostra.
type Category string

// Categorias da lista fechada.
const (
	CatTrash    Category = "lixeira"
	CatLeftover Category = "resto"
	CatShowOnly Category = "so-mostrar"
)

// Origin é o sistema que criou a pasta (não o que está lendo o disco).
type Origin string

// Origens conhecidas.
const (
	OriginWindows Origin = "windows"
	OriginMac     Origin = "macos"
	OriginLinux   Origin = "linux"
)

// Spec é a classificação de um nome da raiz do volume. Deletable=false é propriedade DA CLASSIFICAÇÃO: o apagar (PR 2) recusa
// por ela, nunca só a tela.
type Spec struct {
	Category      Category
	Origin        Origin
	DefaultMarked bool // só lixeira vem marcada
	Deletable     bool // false = só mostrar, nunca apagar
	WantDir       bool // true = tem de ser pasta; false = arquivo
	Key           string
}

// exact é a tabela fechada dos nomes literais (em minúsculas ASCII; a comparação é por foldASCII quando o sistema de
// arquivos não distingue maiúsculas).
var exact = map[string]Spec{
	"$recycle.bin": {CatTrash, OriginWindows, true, true, true, "$RECYCLE.BIN"},
	"recycler":     {CatTrash, OriginWindows, true, true, true, "RECYCLER"},
	"recycled":     {CatTrash, OriginWindows, true, true, true, "RECYCLED"},
	".trashes":     {CatTrash, OriginMac, true, true, true, ".Trashes"},
	".trash":       {CatTrash, OriginLinux, true, true, true, ".Trash"},

	".spotlight-v100": {CatLeftover, OriginMac, false, true, true, ".Spotlight-V100"},
	".fseventsd":      {CatLeftover, OriginMac, false, true, true, ".fseventsd"},
	".temporaryitems": {CatLeftover, OriginMac, false, true, true, ".TemporaryItems"},
	".ds_store":       {CatLeftover, OriginMac, false, true, false, ".DS_Store"},

	".documentrevisions-v100":   {CatShowOnly, OriginMac, false, false, true, ".DocumentRevisions-V100"},
	"system volume information": {CatShowOnly, OriginWindows, false, false, true, "System Volume Information"},
	"lost+found":                {CatShowOnly, OriginLinux, false, false, true, "lost+found"},
}

// Classify diz se name (um nome da RAIZ do volume, nunca um caminho) está na lista fechada. fold = o sistema de arquivos
// não distingue maiúsculas (FAT, exFAT, NTFS, APFS/HFS+ padrão): então a comparação ignora maiúsculas, SÓ ASCII (o Unicode
// dobra ſ para s e o K de Kelvin para k, e isso jamais pode casar). Sem fold, só o nome exato casa. Padrões: `.Trash-` + só
// dígitos ASCII, `FOUND.` + 3 dígitos, `._` + qualquer coisa (arquivo AppleDouble).
func Classify(name string, fold bool) (Spec, bool) {
	if name == "" || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
		return Spec{}, false
	}
	key := name
	if fold {
		key = lowerASCII(name)
	}
	if !fold {
		// nome exato: compara com a forma canônica
		for _, s := range exact {
			if s.Key == name {
				return s, true
			}
		}
	} else if s, ok := exact[key]; ok {
		return s, true
	}
	// .Trash-<uid>
	if p := ".trash-"; len(key) > len(p) && hasPrefixFold(name, p, fold) {
		if digits(name[len(p):]) {
			return Spec{CatTrash, OriginLinux, true, true, true, ".Trash-<uid>"}, true
		}
		return Spec{}, false
	}
	// FOUND.nnn (chkdsk)
	if p := "found."; len(name) == len(p)+3 && hasPrefixFold(name, p, fold) && digits(name[len(p):]) {
		return Spec{CatShowOnly, OriginWindows, false, false, true, "FOUND.nnn"}, true
	}
	// ._* (AppleDouble): arquivo, só na raiz
	if strings.HasPrefix(name, "._") && len(name) > 2 {
		return Spec{CatLeftover, OriginMac, false, true, false, "._*"}, true
	}
	return Spec{}, false
}

// hasPrefixFold: prefixo ASCII (p em minúsculas); com fold ignora maiúsculas ASCII, senão exige o texto exato do padrão
// canônico (".Trash-" e "FOUND.").
func hasPrefixFold(name, p string, fold bool) bool {
	if len(name) < len(p) {
		return false
	}
	head := name[:len(p)]
	if fold {
		return lowerASCII(head) == p
	}
	switch p {
	case ".trash-":
		return head == ".Trash-"
	case "found.":
		return head == "FOUND."
	}
	return false
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// lowerASCII passa só A-Z para minúsculas e deixa todo o resto (inclusive bytes >= 0x80) como está.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// FoldFS diz se o sistema de arquivos (nome do `mount`/`lsblk`/`diskutil`, qualquer caixa) NÃO distingue maiúsculas. Na
// dúvida (desconhecido, vazio) = false: só o nome exato casa, e se acha menos, não mais.
func FoldFS(fs string) bool {
	switch lowerASCII(strings.TrimSpace(fs)) {
	case "ntfs", "ntfs3", "fuseblk-ntfs", "exfat", "vfat", "msdos", "fat", "fat12", "fat16", "fat32", "hfs", "hfsplus", "hfs+", "apfs", "refs", "udf":
		return true
	}
	return false
}
