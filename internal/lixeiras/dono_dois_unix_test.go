//go:build !windows

package lixeiras

import (
	"context"
	"io/fs"
	"os"
	"syscall"
	"testing"
	"time"
)

type otherUID struct {
	fs.FileInfo
	sys *syscall.Stat_t
}

func (o otherUID) Sys() any { return o.sys }

// Dois donos escolhidos: depois que o primeiro sai, a data da pasta de cima já não vale, e é a conferência da pasta da 2ª conta
// (arquivo, data e dono) que segura o que foi trocado no meio. Cada caso deixa só uma das três pegar.
func TestSegundaContaTrocadaNoMeioFica(t *testing.T) {
	for _, name := range []string{"outro arquivo, mesma data", "mesmo arquivo, outra data", "outro dono"} {
		t.Run(name, func(t *testing.T) {
			f, _, other := ownFix(t)
			var second Entry
			done := false
			f.deps.remove = func(root *os.Root, n string, dir bool) error {
				if !done {
					done = true
					rel := second.Sub
					before, err := os.Lstat(f.path(rel))
					must(t, err)
					switch name {
					case "outro arquivo, mesma data":
						must(t, os.MkdirAll(f.path("keep"), 0o755))
						must(t, os.Rename(f.path(rel), f.path("keep/antiga")))
						f.put(t, rel+"/novo", "n")
						must(t, os.Chtimes(f.path(rel), before.ModTime(), before.ModTime()))
					case "mesmo arquivo, outra data":
						f.put(t, rel+"/novo", "n")
						later := before.ModTime().Add(time.Hour)
						must(t, os.Chtimes(f.path(rel), later, later))
					}
				}
				return f.spy.remove(root, n, dir)
			}
			if name != "outro arquivo, mesma data" {
				f.deps.sameFile = func(_, _ fs.FileInfo) bool { return true }
			}
			p := f.prepareChosen(t, keysOf(t, f, ".Trashes/"+other))
			if len(p.items) != 2 {
				t.Fatalf("plano = %+v", p.items)
			}
			second = p.items[1]
			if name == "outro dono" {
				st := *(second.ident.Sys().(*syscall.Stat_t))
				st.Uid++
				p.items[1].ident = otherUID{second.ident, &st}
			}
			res := p.Execute(context.Background())
			if res.Items[1].Reason != LeftChanged || res.Items[1].RemovedItems != 0 || !exists(f.path(second.Sub)) {
				t.Errorf("res = %+v", res.Items[1])
			}
			if name != "outro dono" && !exists(f.path(second.Sub+"/novo")) {
				t.Error("o conteúdo novo saiu")
			}
		})
	}
}
