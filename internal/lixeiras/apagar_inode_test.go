package lixeiras

import (
	"context"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// Reaproveitamento de inode, FORÇADO e determinístico: o ext4 entrega o inode de uma pasta recém-apagada à pasta criada em seguida,
// e então o os.SameFile entre o Lstat de antes e o descritor aberto diz "igual" para uma pasta que NÃO é a do plano. O dublê
// `sameFile` abaixo diz "igual" para tudo (o pior caso), então só o que o código confere COM O DESCRITOR ABERTO (o nome ainda é
// pasta de verdade, o ModTime é o mesmo) segura. Falha no Mac sem a correção, nos três lugares que abrem pasta.

func alwaysSame(_, _ fs.FileInfo) bool { return true }

func (f *volFix) touchFuture(t *testing.T, rel string) {
	t.Helper()
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(f.path(rel), future, future); err != nil {
		t.Fatal(err)
	}
}

// swapDir apaga (move para o lado) a pasta rel e põe no lugar uma pasta NOVA com conteúdo do usuário e outro ModTime.
func (f *volFix) swapDir(t *testing.T, rel string) {
	t.Helper()
	if err := os.Rename(f.path(rel), f.path(rel)+".lado"); err != nil {
		t.Fatal(err)
	}
	f.put(t, rel+"/novo", "do-usuario")
	f.touchFuture(t, rel)
}

func (f *volFix) swapLink(t *testing.T, rel, target string) {
	t.Helper()
	if err := os.Rename(f.path(rel), f.path(rel)+".lado"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.path(rel)); err != nil {
		t.Fatal(err)
	}
}

func hasLeft(it ItemResult, code string) bool {
	for _, l := range it.Left {
		if l.Code == code {
			return true
		}
	}
	return false
}

func TestInodeReaproveitadoPastaDeTopoLink(t *testing.T) {
	f := newVolFixture(t)
	check := f.sentinels(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	p := f.prepare(t)
	f.deps.sameFile = alwaysSame
	f.deps.beforeOpen = func(_ *os.Root, name string) {
		if name == "$RECYCLE.BIN" {
			f.swapLink(t, "$RECYCLE.BIN", "Fotos")
		}
	}
	p.deps = f.deps
	res := p.Execute(context.Background())
	check()
	if res.OK() || res.Items[0].Reason != LeftChanged || f.spy.calls.Load() != 0 {
		t.Fatalf("res = %+v calls=%d", res.Items, f.spy.calls.Load())
	}
}

func TestInodeReaproveitadoPastaDeTopoRecriada(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	p := f.prepare(t)
	f.deps.sameFile = alwaysSame
	f.deps.beforeOpen = func(_ *os.Root, name string) {
		if name == "$RECYCLE.BIN" {
			f.swapDir(t, "$RECYCLE.BIN")
		}
	}
	p.deps = f.deps
	res := p.Execute(context.Background())
	if res.OK() || res.Items[0].Reason != LeftChanged || !exists(f.path("$RECYCLE.BIN/novo")) || f.spy.calls.Load() != 0 {
		t.Fatalf("res = %+v calls=%d", res.Items, f.spy.calls.Load())
	}
}

// Pasta de topo trocada DEPOIS do plano e ANTES da abertura, com o inode "reaproveitado": o ModTime do plano não bate.
func TestInodeReaproveitadoPastaDeTopoRecriadaAntesDeAbrir(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	p := f.prepare(t)
	f.deps.sameFile = alwaysSame
	p.deps = f.deps
	f.swapDir(t, "$RECYCLE.BIN")
	res := p.Execute(context.Background())
	if res.OK() || res.Items[0].Reason != LeftChanged || !exists(f.path("$RECYCLE.BIN/novo")) || f.spy.calls.Load() != 0 {
		t.Fatalf("res = %+v calls=%d", res.Items, f.spy.calls.Load())
	}
}

func TestInodeReaproveitadoSubpastaLink(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a/x", "x")
	p := f.prepare(t)
	f.deps.sameFile = alwaysSame
	f.deps.beforeOpen = func(_ *os.Root, name string) {
		if name == "a" {
			_ = os.RemoveAll(f.path("$RECYCLE.BIN/S-1-5-21-1/a"))
			f.put(t, "$RECYCLE.BIN/S-1-5-21-1/alvo/protegido", "p")
			_ = os.Symlink("alvo", f.path("$RECYCLE.BIN/S-1-5-21-1/a"))
		}
	}
	p.deps = f.deps
	res := p.Execute(context.Background())
	if !hasLeft(res.Items[0], LeftChanged) || !exists(f.path("$RECYCLE.BIN/S-1-5-21-1/alvo/protegido")) {
		t.Fatalf("res = %+v", res.Items[0])
	}
}

func TestInodeReaproveitadoSubpastaRecriada(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a/x", "x")
	p := f.prepare(t)
	f.deps.sameFile = alwaysSame
	f.deps.beforeOpen = func(_ *os.Root, name string) {
		if name == "a" {
			f.swapDir(t, "$RECYCLE.BIN/S-1-5-21-1/a")
		}
	}
	p.deps = f.deps
	res := p.Execute(context.Background())
	if !hasLeft(res.Items[0], LeftChanged) || !exists(f.path("$RECYCLE.BIN/S-1-5-21-1/a/novo")) {
		t.Fatalf("res = %+v", res.Items[0])
	}
}

func TestInodeReaproveitadoTrashesUID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modo Unix")
	}
	for name, swap := range map[string]func(f *volFix, t *testing.T, rel string){
		"link":     func(f *volFix, t *testing.T, rel string) { f.swapLink(t, rel, f.path("Fotos")) },
		"recriada": func(f *volFix, t *testing.T, rel string) { f.swapDir(t, rel) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newVolFixture(t)
			check := f.sentinels(t)
			uid := strconv.Itoa(os.Getuid())
			f.put(t, ".Trashes/"+uid+"/a.txt", "aaaa")
			_ = os.Chmod(f.path(".Trashes"), 0o1333)
			t.Cleanup(func() { _ = os.Chmod(f.path(".Trashes"), 0o700) })
			p := f.prepare(t)
			f.deps.sameFile = alwaysSame
			f.deps.beforeOpen = func(_ *os.Root, n string) {
				if n == uid {
					swap(f, t, ".Trashes/"+uid)
				}
			}
			p.deps = f.deps
			res := p.Execute(context.Background())
			check()
			_ = os.Chmod(f.path(".Trashes"), 0o700)
			if res.OK() || res.Items[0].Reason != LeftChanged || f.spy.calls.Load() != 0 {
				t.Fatalf("res = %+v calls=%d", res.Items, f.spy.calls.Load())
			}
			if name == "recriada" && !exists(f.path(".Trashes/"+uid+"/novo")) {
				t.Error("o conteúdo novo foi tocado")
			}
		})
	}
}

func TestInodeReaproveitadoArquivoDaLista(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, ".DS_Store", "antigo")
	p := f.prepare(t, ".DS_Store")
	f.deps.sameFile = alwaysSame
	p.deps = f.deps
	if err := os.Rename(f.path(".DS_Store"), f.path("lado")); err != nil {
		t.Fatal(err)
	}
	f.put(t, ".DS_Store", "do-usuar") // mesmo tamanho que "antigo"+2: o ModTime é o que diferencia
	f.touchFuture(t, ".DS_Store")
	res := p.Execute(context.Background())
	if res.OK() || !exists(f.path(".DS_Store")) || f.spy.calls.Load() != 0 {
		t.Fatalf("res = %+v calls=%d", res.Items, f.spy.calls.Load())
	}
}

// Sem o dublê, na vida real, o programa não muda o ModTime que ele mesmo confere: um apagar normal passa por todas as conferências.
func TestModTimeNaoMudaPeloProprioPrograma(t *testing.T) {
	f := newVolFixture(t)
	for i := 0; i < 20; i++ {
		f.put(t, "$RECYCLE.BIN/S-1-5-21-1/d"+strconv.Itoa(i)+"/e/x", "x")
	}
	p := f.prepare(t)
	res := p.Execute(context.Background())
	if !res.OK() || exists(f.path("$RECYCLE.BIN")) {
		t.Fatalf("res = %+v", res.Items)
	}
}
