package lixeiras

import (
	"io/fs"
	"os"
)

// Tree é o que a leitura precisa de uma raiz de volume: Lstat (nunca segue link) e listagem em lotes. A implementação real é
// o *os.Root (rootTree); os testes usam um fs.FS (fsTree). NÃO se usa `os.Root.FS()` na vida real: ele passa tudo por
// fs.ValidPath, que recusa nome com UTF-8 inválido (normal em ext4), e a pasta viraria "erro". O *os.Root aceita qualquer
// nome; o apagar do PR 2 também passa por ele, então leitura e apagar veem os mesmos nomes.
type Tree interface {
	Lstat(name string) (fs.FileInfo, error)
	// ReadDir lista name em lotes; fn devolve false para parar. Não segue nada.
	ReadDir(name string, fn func(fs.DirEntry) bool) error
}

// NewRootTree embrulha uma raiz aberta.
func NewRootTree(r *os.Root) Tree { return rootTree{r} }

type rootTree struct{ r *os.Root }

func (t rootTree) Lstat(name string) (fs.FileInfo, error) { return t.r.Lstat(name) }

func (t rootTree) ReadDir(name string, fn func(fs.DirEntry) bool) error {
	f, err := t.r.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return readBatches(f, fn)
}

// FromFS adapta um fs.FS (testes, fstest.MapFS).
func FromFS(f fs.FS) Tree { return fsTree{f} }

type fsTree struct{ f fs.FS }

func (t fsTree) Lstat(name string) (fs.FileInfo, error) { return fs.Lstat(t.f, name) }

func (t fsTree) ReadDir(name string, fn func(fs.DirEntry) bool) error {
	f, err := t.f.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return readBatches(f, fn)
}
