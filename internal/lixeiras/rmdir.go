package lixeiras

import (
	"errors"
	"strings"
)

// A pasta só sai por uma remoção que SÓ aceita pasta (unlinkat com AT_REMOVEDIR; no Windows, o handle do próprio item
// conferido como pasta). O Remove do *os.Root tenta arquivo e pasta: um arquivo posto no lugar da pasta depois da prova
// sairia como se fosse ela.

var (
	errNotDir = errors.New("não é mais uma pasta")
	// errReadOnlyDir: pasta somente leitura num sistema de arquivos sem a remoção que ignora o atributo (só Windows). Já
	// provada como pasta, ela sai pelo Remove do *os.Root (apagar.go), como antes.
	errReadOnlyDir = errors.New("pasta somente leitura")
	errName        = errors.New("nome inválido")
)

// oneName: um componente só, sem separador.
func oneName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}
