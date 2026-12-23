package lixeiras

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Roda nos três sistemas (inclusive no CI do Windows), só em pasta temporária.
func TestRmdirSoTiraPastaVazia(t *testing.T) {
	dir := t.TempDir()
	p := func(n string) string { return filepath.Join(dir, n) }
	must(t, os.WriteFile(p("arquivo"), []byte("x"), 0o644))
	must(t, os.MkdirAll(p("cheia/dentro"), 0o755))
	must(t, os.Mkdir(p("vazia"), 0o755))
	must(t, os.Mkdir(p("leitura"), 0o755))
	must(t, os.Chmod(p("leitura"), 0o555))
	must(t, os.Mkdir(p("alvo"), 0o755))
	linked := os.Symlink(p("alvo"), p("link")) == nil
	r, err := os.OpenRoot(dir)
	must(t, err)
	defer func() { _ = r.Close() }()
	d := Deps{}

	if err := d.rm(r, "arquivo", true); !errors.Is(err, errNotDir) || !exists(p("arquivo")) {
		t.Errorf("arquivo: %v", err)
	}
	if err := d.rm(r, "cheia", true); !errors.Is(err, fs.ErrExist) || !exists(p("cheia/dentro")) {
		t.Errorf("cheia: %v", err)
	}
	for _, n := range []string{"vazia", "leitura"} {
		if err := d.rm(r, n, true); err != nil || exists(p(n)) {
			t.Errorf("%s: %v", n, err)
		}
	}
	if linked {
		_ = d.rm(r, "link", true) // no Windows o link para pasta é uma pasta: sai o link, nunca o alvo
		if !exists(p("alvo")) {
			t.Error("o alvo do link saiu")
		}
	}
	for _, n := range []string{"", ".", "..", "cheia/dentro", `cheia\dentro`} {
		if err := d.rm(r, n, true); err == nil {
			t.Errorf("%q aceito", n)
		}
	}
	if !exists(p("cheia/dentro")) {
		t.Error("removeu por caminho composto")
	}
}
