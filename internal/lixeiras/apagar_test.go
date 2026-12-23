package lixeiras

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
)

// Os testes de apagar rodam numa pasta temporária que o PRÓPRIO teste cria e remove (t.TempDir) e que faz o papel de volume
// montado (realMount); a identidade vem do st_dev real dela. As imagens virtuais (exFAT, FAT32, APFS, HFS+) ficam em
// real_apagar_darwin_test.go. Nenhum teste toca em disco de verdade nem em volume que ele não criou.

type spy struct{ calls atomic.Int64 }

func (s *spy) remove(r *os.Root, name string, dir bool) error {
	s.calls.Add(1)
	return removeReal(r, name, dir)
}

// volFix monta um volume falso sobre uma pasta real, planta lixeiras e sentinelas e devolve tudo pronto para Prepare.
type volFix struct {
	dir  string
	dev  uint64
	v    Volume
	deps Deps
	spy  *spy
}

func newVolFixture(t *testing.T) *volFix {
	t.Helper()
	dir, dev := realMount(t)
	_, deps := macWith(t, dir, nil, dev)
	vols, skipped := ListVolumes(context.Background(), "darwin", deps)
	if len(skipped) != 0 || len(vols) != 1 || !vols[0].Eligible {
		t.Fatalf("volume de teste: %+v %v", vols, skipped)
	}
	sp := &spy{}
	deps.remove = sp.remove
	uid := os.Getuid()
	deps.UID = func() (int, bool) { return uid, true }
	return &volFix{dir: dir, dev: dev, v: vols[0], deps: deps, spy: sp}
}

func (f *volFix) path(rel string) string { return filepath.Join(f.dir, filepath.FromSlash(rel)) }

func (f *volFix) put(t *testing.T, rel string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.path(rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path(rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// sentinels planta arquivos FORA das lixeiras e devolve uma função que confere, byte a byte, que seguem iguais.
func (f *volFix) sentinels(t *testing.T) func() {
	t.Helper()
	want := map[string]string{"Fotos/a.jpg": "foto-a", "Fotos/sub/b.jpg": "foto-b", "leia-me.txt": "oi", "keep/x": "x"}
	for rel, c := range want {
		f.put(t, rel, c)
	}
	return func() {
		t.Helper()
		for rel, c := range want {
			got, err := os.ReadFile(f.path(rel))
			if err != nil || !bytes.Equal(got, []byte(c)) {
				t.Errorf("sentinela %s mudou: %q %v", rel, got, err)
			}
		}
	}
}

func (f *volFix) prepare(t *testing.T, include ...string) *Prepared {
	t.Helper()
	inc, err := ParseInclude(include)
	if err != nil {
		t.Fatal(err)
	}
	// os testes de mecânica do apagar escolhem também o que só sai por escolha; o dono é coberto em dono_test.go
	p, err := Prepare(context.Background(), "darwin", f.deps, f.v, Limits{}, inc, f.allChosen())
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	t.Cleanup(p.Close)
	return p
}

// allChosen escolhe tudo o que a leitura de agora dá como "só por escolha".
func (f *volFix) allChosen() map[string]bool {
	m := map[string]bool{}
	for _, vr := range Collect(context.Background(), "darwin", f.deps, "", Limits{}).Volumes {
		for _, e := range vr.Entries {
			if e.Explicit {
				m[EntryKey(e)] = true
			}
		}
	}
	return m
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestApagarRemoveASelecaoEPreservaTudoFora(t *testing.T) {
	f := newVolFixture(t)
	check := f.sentinels(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/$I0001", "i")
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/$R0001", "rrrr")
	f.put(t, ".Trash-1000/files/b", "bb")
	f.put(t, ".DS_Store", "ds") // resto: só com --incluir
	p := f.prepare(t)
	if len(p.Items()) != 2 {
		t.Fatalf("plano = %+v", p.Items())
	}
	res := p.Execute(context.Background())
	if !res.OK() || res.RemovedItems != 4 || res.RemovedBytes != 7 {
		t.Fatalf("res = %+v", res)
	}
	if exists(f.path("$RECYCLE.BIN")) || exists(f.path(".Trash-1000")) {
		t.Error("a lixeira não saiu")
	}
	if !exists(f.path(".DS_Store")) {
		t.Error(".DS_Store sem --incluir não pode sair")
	}
	check()
	if !res.Measured {
		t.Errorf("o espaço livre devia ter sido medido: %+v", res)
	}
}

func TestApagarIncluirRestoDeSistema(t *testing.T) {
	f := newVolFixture(t)
	check := f.sentinels(t)
	f.put(t, ".DS_Store", "ds")
	f.put(t, "._foto.jpg", "ad")
	f.put(t, ".fseventsd/log", "lg")
	f.put(t, "System Volume Information/WPSettings.dat", "n") // só mostrar: nunca
	p := f.prepare(t, ".ds_store", "._*")
	res := p.Execute(context.Background())
	if !res.OK() || res.RemovedItems != 2 {
		t.Fatalf("res = %+v", res)
	}
	if exists(f.path(".DS_Store")) || exists(f.path("._foto.jpg")) {
		t.Error("o incluído não saiu")
	}
	if !exists(f.path(".fseventsd/log")) || !exists(f.path("System Volume Information/WPSettings.dat")) {
		t.Error("o que não foi pedido (ou é só mostrar) foi apagado")
	}
	check()
}

func TestParseIncluir(t *testing.T) {
	for _, n := range []string{".Spotlight-V100", ".fseventsd", ".TemporaryItems", ".DS_Store", "._*", ".ds_store"} {
		if _, err := ParseInclude([]string{n}); err != nil {
			t.Errorf("%q deveria valer: %v", n, err)
		}
	}
	for n, why := range map[string]string{
		"System Volume Information": "so-mostrar", "lost+found": "so-mostrar", ".DocumentRevisions-V100": "so-mostrar", "FOUND.001": "so-mostrar",
		"$RECYCLE.BIN": "lixeira", "RECYCLER": "lixeira", ".Trash": "lixeira", ".Trashes": "lixeira", ".Trash-1000": "lixeira",
		"Fotos": "desconhecido", "": "desconhecido", "../x": "desconhecido", "._foto": "desconhecido",
	} {
		_, err := ParseInclude([]string{n})
		var ie *IncludeError
		if !errors.As(err, &ie) || ie.Reason != why {
			t.Errorf("%q: err = %v, quer %s", n, err, why)
		}
	}
}

// O furo principal: o os.Root SEGUE link que fica dentro do volume. Se a pasta de topo for trocada por um link para outra pasta
// do mesmo volume entre o plano e o apagar (janela entre o Lstat e o OpenRoot), nada do alvo pode ser tocado.
func TestApagarPastaDeTopoTrocadaPorLinkNaoSegue(t *testing.T) {
	f := newVolFixture(t)
	check := f.sentinels(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/$I1", "i")
	p := f.prepare(t)
	f.deps.beforeOpen = func(_ *os.Root, name string) {
		if name != "$RECYCLE.BIN" {
			return
		}
		if err := os.RemoveAll(f.path("$RECYCLE.BIN")); err != nil {
			t.Error(err)
		}
		if err := os.Symlink("Fotos", f.path("$RECYCLE.BIN")); err != nil {
			t.Error(err)
		}
	}
	p.deps = f.deps
	res := p.Execute(context.Background())
	check()
	if res.OK() || res.Items[0].Status != StatusSkipped || res.Items[0].Reason != LeftChanged {
		t.Fatalf("res = %+v", res.Items)
	}
	if n := f.spy.calls.Load(); n != 0 {
		t.Errorf("Remove chamado %d vez(es) com a pasta trocada", n)
	}
}

// A troca acontece ANTES do Lstat (a pasta de topo já é um link quando o apagar começa): SameFile com a identidade do plano pega.
func TestApagarPastaDeTopoTrocadaDepoisDoPlano(t *testing.T) {
	f := newVolFixture(t)
	check := f.sentinels(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/$I1", "i")
	p := f.prepare(t)
	_ = os.RemoveAll(f.path("$RECYCLE.BIN"))
	if err := os.Symlink("Fotos", f.path("$RECYCLE.BIN")); err != nil {
		t.Fatal(err)
	}
	res := p.Execute(context.Background())
	check()
	if res.OK() || f.spy.calls.Load() != 0 {
		t.Fatalf("res = %+v calls=%d", res.Items, f.spy.calls.Load())
	}
}

// A pasta recriada (outra com o mesmo nome) não é a do plano: a identidade muda e ela não é apagada.
func TestApagarPastaRecriadaNaoEhADoPlano(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/$I1", "i")
	p := f.prepare(t)
	// a pasta antiga vai para o lado (o inode dela continua ocupado: em ext4 um RemoveAll deixaria o novo reaproveitá-lo)
	if err := os.Rename(f.path("$RECYCLE.BIN"), f.path("lado")); err != nil {
		t.Fatal(err)
	}
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/novo-do-usuario.txt", "importante")
	res := p.Execute(context.Background())
	if res.OK() || res.Items[0].Reason != LeftChanged || !exists(f.path("$RECYCLE.BIN/S-1-5-21-1/novo-do-usuario.txt")) {
		t.Fatalf("res = %+v", res.Items)
	}
}

// Link simbólico DENTRO da lixeira: sai o próprio link, nunca o alvo (dentro do volume, fora do volume, pendurado).
func TestApagarLinkDentroRemoveSoOLink(t *testing.T) {
	f := newVolFixture(t)
	check := f.sentinels(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "fora.txt"), []byte("fora"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	for name, target := range map[string]string{"l-dentro": "../../Fotos", "l-fora": outside, "l-abs": f.path("Fotos"), "l-pendurado": "nao-existe", "l-arq": "../../leia-me.txt"} {
		if err := os.Symlink(target, f.path("$RECYCLE.BIN/S-1-5-21-1/"+name)); err != nil {
			t.Fatal(err)
		}
	}
	p := f.prepare(t)
	if it := p.Items(); len(it) != 1 || !it[0].Deletable || it[0].NotFollowed != 5 {
		t.Fatalf("link dentro não pode impedir mais: %+v", it)
	}
	res := p.Execute(context.Background())
	if !res.OK() || exists(f.path("$RECYCLE.BIN")) {
		t.Fatalf("res = %+v", res)
	}
	check()
	if b, err := os.ReadFile(filepath.Join(outside, "fora.txt")); err != nil || string(b) != "fora" {
		t.Errorf("alvo fora do volume tocado: %q %v", b, err)
	}
}

// No meio da árvore: a subpasta "a" é trocada entre o Lstat e o OpenRoot. O descritor aberto tem de ser o que o Lstat viu.
func TestApagarSubpastaTrocadaPorLinkInternoNaoSegue(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a/x", "x")
	p := f.prepare(t)
	f.deps.beforeOpen = func(_ *os.Root, name string) {
		if name != "a" {
			return
		}
		_ = os.RemoveAll(f.path("$RECYCLE.BIN/S-1-5-21-1/a"))
		// o alvo nasce AGORA (não está na lista de nomes lida): o link para ele fica DENTRO da mesma raiz, e o os.Root o seguiria
		f.put(t, "$RECYCLE.BIN/S-1-5-21-1/alvo/protegido", "p")
		_ = os.Symlink("alvo", f.path("$RECYCLE.BIN/S-1-5-21-1/a"))
	}
	p.deps = f.deps
	res := p.Execute(context.Background())
	found := false
	for _, l := range res.Items[0].Left {
		found = found || (l.Code == LeftChanged && strings.HasSuffix(l.Path, "a"))
	}
	if !found {
		t.Fatalf("o link para keep não foi pego pelo SameFile: %+v", res.Items[0])
	}
	if res.OK() {
		t.Error("troca no meio tem de dar não-OK")
	}
	if b, err := os.ReadFile(f.path("$RECYCLE.BIN/S-1-5-21-1/alvo/protegido")); err != nil || string(b) != "p" {
		t.Errorf("o alvo do link foi tocado: %q %v", b, err)
	}
}

// A subpasta é trocada por OUTRA pasta real com o mesmo nome (conteúdo novo do usuário): não é a do plano, e o que há nela fica.
func TestApagarSubpastaRecriadaNoMeioNaoApagaOConteudoNovo(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a/x", "x")
	p := f.prepare(t)
	f.deps.beforeOpen = func(_ *os.Root, name string) {
		if name != "a" {
			return
		}
		_ = os.Rename(f.path("$RECYCLE.BIN/S-1-5-21-1/a"), f.path("lado-a"))
		f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a/novo", "do-usuario")
	}
	p.deps = f.deps
	res := p.Execute(context.Background())
	found := false
	for _, l := range res.Items[0].Left {
		found = found || l.Code == LeftChanged
	}
	if !found || !exists(f.path("$RECYCLE.BIN/S-1-5-21-1/a/novo")) {
		t.Fatalf("a pasta nova tinha de ficar intacta: %+v", res.Items[0])
	}
}

func TestApagarFalhaNoMeioSegueNosOutros(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/b", "b")
	f.put(t, ".Trash-1000/files/c", "c")
	f.deps.remove = func(r *os.Root, name string, dir bool) error {
		if name == "a" {
			return &fs.PathError{Op: "removeat", Path: name, Err: syscall.EACCES}
		}
		return removeReal(r, name, dir)
	}
	p := f.prepare(t)
	res := p.Execute(context.Background())
	if res.OK() {
		t.Fatal("falha no meio tem de dar não-OK (código de saída ≠ 0)")
	}
	var rec, tr *ItemResult
	for i := range res.Items {
		switch res.Items[i].Pattern {
		case "$RECYCLE.BIN":
			rec = &res.Items[i]
		case ".Trash-<uid>":
			tr = &res.Items[i]
		}
	}
	if rec == nil || tr == nil || rec.Status != StatusPartial || len(rec.Left) == 0 || rec.Left[0].Code != LeftPerm || tr.Status != StatusDone {
		t.Fatalf("items = %+v", res.Items)
	}
	if !exists(f.path("$RECYCLE.BIN/S-1-5-21-1/a")) || exists(f.path("$RECYCLE.BIN/S-1-5-21-1/b")) || exists(f.path(".Trash-1000")) {
		t.Error("o que ficou/saiu não bate com o relatório")
	}
	if !exists(f.path("$RECYCLE.BIN")) {
		t.Error("a pasta com sobra não pode ser removida")
	}
}

func TestApagarCtrlCParaEntreItens(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	f.put(t, ".Trash-1000/files/c", "c")
	p := f.prepare(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := p.Execute(ctx)
	if !res.Interrupted || res.OK() || f.spy.calls.Load() != 0 {
		t.Fatalf("res = %+v calls=%d", res, f.spy.calls.Load())
	}
	for _, it := range res.Items {
		if it.Status != StatusInterrupted {
			t.Errorf("item %+v", it)
		}
	}
	if !exists(f.path("$RECYCLE.BIN/S-1-5-21-1/a")) || !res.Measured {
		t.Errorf("nada devia ter saído; a medida final roda mesmo cancelado: %+v", res)
	}
}

func TestApagarCtrlCDentroDaPasta(t *testing.T) {
	f := newVolFixture(t)
	for i := 0; i < 300; i++ {
		f.put(t, "$RECYCLE.BIN/S-1-5-21-1/f"+strconv.Itoa(i), "x")
	}
	p := f.prepare(t)
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	f.deps.remove = func(r *os.Root, name string, dir bool) error {
		if n++; n == 10 {
			cancel()
		}
		return removeReal(r, name, dir)
	}
	p.deps = f.deps
	res := p.Execute(ctx)
	if !res.Interrupted || res.Items[0].Status != StatusInterrupted || res.Items[0].RemovedItems == 0 || res.Items[0].RemovedItems >= 300 {
		t.Fatalf("res = %+v", res.Items[0])
	}
	if !exists(f.path("$RECYCLE.BIN")) {
		t.Error("pasta interrompida não pode ser removida")
	}
	if got := res.Items[0].RemovedItems + len(res.Items[0].Left) + res.Items[0].LeftMore; got != 300 {
		t.Errorf("saiu+sobrou = %d, quer 300 (os arquivos)", got)
	}
}

// Já saiu antes de o Remove chegar (FAT/exFAT remove o ._x junto com o x): não é falha.
func TestApagarJaSaiuNaoEhFalha(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/x", "x")
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/._x", "ad")
	f.deps.remove = func(r *os.Root, name string, dir bool) error {
		if name == "x" {
			_ = r.Remove("._x")
		}
		return removeReal(r, name, dir)
	}
	p := f.prepare(t)
	res := p.Execute(context.Background())
	if !res.OK() || exists(f.path("$RECYCLE.BIN")) {
		t.Fatalf("res = %+v", res)
	}
}

// .Trashes do Finder (modo 1333): só o CONTEÚDO de .Trashes/<uid> sai. A pasta .Trashes, a subpasta e a dos outros ficam.
func TestApagarTrashes1333SoOConteudoDoProprioUID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modo Unix")
	}
	f := newVolFixture(t)
	check := f.sentinels(t)
	uid := strconv.Itoa(os.Getuid())
	other := strconv.Itoa(os.Getuid() + 7)
	f.put(t, ".Trashes/"+uid+"/a.txt", "aaaa")
	f.put(t, ".Trashes/"+uid+"/dir/b.txt", "bb")
	f.put(t, ".Trashes/"+other+"/dele.txt", "de-outro")
	if err := os.Chmod(f.path(".Trashes/"+other), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.path(".Trashes"), 0o1333); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.path(".Trashes"), 0o700) })
	p := f.prepare(t)
	it := p.Items()
	if len(it) != 1 || it[0].Sub != ".Trashes/"+uid || !it[0].OtherSubs || it[0].Items != 3 || it[0].Bytes != 6 || !it[0].Deletable || !it[0].DefaultMarked {
		t.Fatalf("plano = %+v", it)
	}
	res := p.Execute(context.Background())
	if !res.OK() || res.RemovedItems != 3 || res.RemovedBytes != 6 {
		t.Fatalf("res = %+v", res)
	}
	if !exists(f.path(".Trashes")) || !exists(f.path(".Trashes/"+uid)) {
		t.Error(".Trashes e a subpasta do usuário não podem sair")
	}
	if exists(f.path(".Trashes/"+uid+"/a.txt")) || exists(f.path(".Trashes/"+uid+"/dir")) {
		t.Error("o conteúdo não saiu")
	}
	_ = os.Chmod(f.path(".Trashes"), 0o700)
	if b, err := os.ReadFile(f.path(".Trashes/" + other + "/dele.txt")); err != nil || string(b) != "de-outro" {
		t.Errorf("a subpasta de outro usuário foi tocada: %q %v", b, err)
	}
	check()
}

// A subpasta .Trashes/<uid> trocada por um link entre o plano e o apagar: não abre.
func TestApagarTrashesSubTrocadaPorLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modo Unix")
	}
	f := newVolFixture(t)
	check := f.sentinels(t)
	uid := strconv.Itoa(os.Getuid())
	f.put(t, ".Trashes/"+uid+"/a.txt", "aaaa")
	_ = os.Chmod(f.path(".Trashes"), 0o1333)
	t.Cleanup(func() { _ = os.Chmod(f.path(".Trashes"), 0o700) })
	p := f.prepare(t)
	_ = os.Chmod(f.path(".Trashes"), 0o700)
	_ = os.RemoveAll(f.path(".Trashes/" + uid))
	if err := os.Symlink(f.path("Fotos"), f.path(".Trashes/"+uid)); err != nil {
		t.Fatal(err)
	}
	res := p.Execute(context.Background())
	check()
	if res.OK() || res.Items[0].Reason != LeftChanged || f.spy.calls.Load() != 0 {
		t.Fatalf("res = %+v calls=%d", res.Items, f.spy.calls.Load())
	}
}

// Sem poder abrir a subpasta própria, o .Trashes 1333 continua "não lido": nada apagável.
func TestScanTrashes1333SemUIDConhecidoNaoApaga(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modo Unix")
	}
	f := newVolFixture(t)
	f.put(t, ".Trashes/"+strconv.Itoa(os.Getuid())+"/a", "a")
	_ = os.Chmod(f.path(".Trashes"), 0o1333)
	t.Cleanup(func() { _ = os.Chmod(f.path(".Trashes"), 0o700) })
	f.deps.UID = func() (int, bool) { return 0, false }
	r := Collect(context.Background(), "darwin", f.deps, "", Limits{})
	e := r.Volumes[0].Entries[0]
	if e.Deletable || e.DefaultMarked || e.Sub != "" {
		t.Errorf("sem uid conhecido não há subpasta própria: %+v", e)
	}
}

func TestLinuxTrashDeOutroUIDNaoVemMarcada(t *testing.T) {
	m := mapFS(".Trash-1000/files/a", ".Trash-1001/files/b", ".Trash-01000/files/c")
	es := scan(t, m, Options{Fold: false, GOOS: "linux", UID: 1000, UIDKnown: true})
	own := byName(es, ".Trash-1000")
	if own == nil || !own.Deletable || !own.DefaultMarked {
		t.Errorf("a do próprio uid vem marcada: %+v", own)
	}
	for _, n := range []string{".Trash-1001", ".Trash-01000"} {
		if e := byName(es, n); e == nil || !e.Explicit || e.DefaultMarked || e.Why != WhyForeign {
			t.Errorf("%s: %+v", n, e)
		}
	}
	// no macOS e no Windows não há como provar o dono: nenhuma vem marcada
	for _, goos := range []string{"darwin", "windows"} {
		es = scan(t, m, Options{Fold: true, GOOS: goos})
		if e := byName(es, ".Trash-1001"); e == nil || e.DefaultMarked || !e.Explicit {
			t.Errorf("%s: .Trash-1001 só por escolha: %+v", goos, e)
		}
	}
	// Linux sem uid conhecido: nenhuma é "do próprio usuário"
	es = scan(t, m, Options{GOOS: "linux"})
	if e := byName(es, ".Trash-1000"); e == nil || e.DefaultMarked {
		t.Errorf("sem uid: %+v", e)
	}
}

func TestSameSelection(t *testing.T) {
	a := Entry{Raw: "$RECYCLE.BIN", Kind: "pasta", Items: 100, Bytes: 5_000_000}
	same := a
	if !SameSelection([]Entry{a}, []Entry{same}) {
		t.Error("igual")
	}
	small := a
	small.Items, small.Bytes = 10, 10
	if !SameSelection([]Entry{a}, []Entry{small}) {
		t.Error("encolher não invalida")
	}
	big := a
	big.Items = 500
	if SameSelection([]Entry{a}, []Entry{big}) {
		t.Error("cresceu muito (itens)")
	}
	big = a
	big.Bytes = 50_000_000
	if SameSelection([]Entry{a}, []Entry{big}) {
		t.Error("cresceu muito (bytes)")
	}
	if SameSelection([]Entry{a}, nil) || SameSelection(nil, []Entry{a}) {
		t.Error("conjuntos diferentes")
	}
	other := a
	other.Raw = ".Trashes"
	if SameSelection([]Entry{a}, []Entry{other}) {
		t.Error("outra pasta")
	}
}

func TestRescanDetectaCrescimento(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	p := f.prepare(t)
	if ch, err := p.Rescan(context.Background()); err != nil || ch {
		t.Fatalf("sem mudança: %v %v", ch, err)
	}
	for i := 0; i < 400; i++ {
		f.put(t, "$RECYCLE.BIN/S-1-5-21-1/n"+strconv.Itoa(i), "x")
	}
	if ch, err := p.Rescan(context.Background()); err != nil || !ch {
		t.Fatalf("cresceu muito: changed=%v err=%v", ch, err)
	}
}

func TestRescanPastaTrocadaMudou(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	p := f.prepare(t)
	if err := os.Rename(f.path("$RECYCLE.BIN"), f.path("lado")); err != nil {
		t.Fatal(err)
	}
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/a", "a")
	if ch, err := p.Rescan(context.Background()); err != nil || !ch {
		t.Fatalf("pasta recriada tem de mudar a identidade: changed=%v err=%v", ch, err)
	}
}

func mapFS(files ...string) fstest.MapFS {
	m := fstest.MapFS{}
	for _, p := range files {
		m[p] = file(1)
	}
	return m
}

func TestSameSelectionPercebePastaRecriadaComOMesmoInode(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	fi1, _ := os.Lstat(filepath.Join(dir, "a"))
	// mesmo arquivo (SameFile verdadeiro), mas a pasta mudou por dentro: o ModTime muda e o plano é mostrado de novo
	if err := os.WriteFile(filepath.Join(dir, "a", "x"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := fi1.ModTime().Add(1e9 * 5)
	if err := os.Chtimes(filepath.Join(dir, "a"), future, future); err != nil {
		t.Fatal(err)
	}
	fi2, _ := os.Lstat(filepath.Join(dir, "a"))
	if !os.SameFile(fi1, fi2) {
		t.Fatal("o teste precisa de SameFile verdadeiro")
	}
	a := Entry{Raw: "a", Kind: "pasta", ident: fi1}
	b := Entry{Raw: "a", Kind: "pasta", ident: fi2}
	if SameSelection([]Entry{a}, []Entry{b}) {
		t.Error("ModTime diferente tem de invalidar o plano")
	}
}

func TestSubpastaVaziaNaoEntraNoPlano(t *testing.T) {
	es := []Entry{{Raw: ".Trashes", Sub: ".Trashes/501", OtherSubs: true, Deletable: true, DefaultMarked: true, Items: 0}, {Raw: ".Trashes", Sub: ".Trashes/501", OtherSubs: true, Deletable: true, DefaultMarked: true, Items: 2}}
	if got := Select(es, nil, nil); len(got) != 1 || got[0].Items != 2 {
		t.Errorf("Select = %+v", got)
	}
}
