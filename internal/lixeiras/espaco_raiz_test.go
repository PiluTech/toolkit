package lixeiras

import (
	"context"
	"os"
	"testing"
)

// O espaço livre é medido pelo DESCRITOR da raiz aberta, não pelo caminho do ponto de montagem: se o disco é arrancado e o
// ponto de montagem passa a ser outra coisa (ou some), a medida não pode vir de outro disco.
func TestEspacoLivreMedidoPelaRaizAberta(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	// o caminho do ponto de montagem NÃO existe: só a raiz aberta tem como responder
	p := &Prepared{Volume: Volume{Mount: dir + "/ponto-que-sumiu"}, goos: "linux", root: root}
	res := p.Execute(context.Background())
	if !res.Measured || res.FreeBefore == 0 {
		t.Fatalf("a medida deveria vir da raiz aberta: %+v", res)
	}
}

// Medida que falha (disco arrancado) = "não deu para medir", nunca o valor de outro volume.
func TestEspacoLivreFalhaNaRaizNaoMede(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	n := 0
	p := &Prepared{Volume: Volume{Mount: dir}, goos: "linux", root: root, deps: Deps{free: func(*os.Root) (uint64, error) {
		n++
		if n == 1 {
			return 100, nil
		}
		return 0, os.ErrInvalid // o disco saiu entre as duas medidas
	}}}
	if res := p.Execute(context.Background()); res.Measured {
		t.Fatalf("não deveria afirmar medida: %+v", res)
	}
}
