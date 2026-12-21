package lixeiras

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// fakeSys é o Sys() dos arquivos falsos: o dispositivo e o ponto de reanálise que o teste quer simular.
type fakeSys struct {
	dev     uint64
	reparse bool
}

func (f fakeSys) Device() uint64       { return f.dev }
func (f fakeSys) IsReparsePoint() bool { return f.reparse }

func scan(t *testing.T, src any, o Options) []Entry {
	t.Helper()
	tr, ok := src.(Tree)
	if !ok {
		tr = FromFS(src.(fs.FS))
	}
	got, err := ScanRoot(context.Background(), tr, o)
	if err != nil {
		t.Fatalf("ScanRoot: %v", err)
	}
	if got.Incomplete {
		t.Fatalf("ScanRoot incompleto: %s", got.Err)
	}
	return got.Entries
}

func byName(es []Entry, n string) *Entry {
	for i := range es {
		if es[i].Raw == n {
			return &es[i]
		}
	}
	return nil
}

func file(n int) *fstest.MapFile { return &fstest.MapFile{Data: make([]byte, n), Mode: 0o644} }

func TestScanContaItensEBytes(t *testing.T) {
	m := fstest.MapFS{
		"$RECYCLE.BIN/S-1-5-21-1/$I0001": file(10),
		"$RECYCLE.BIN/S-1-5-21-1/$R0001": file(1000),
		"$RECYCLE.BIN/desktop.ini":       file(129),
		".Trashes/501/a.txt":             file(5),
		"Fotos/a.jpg":                    file(99999), // fora da lista: nem aparece
		".DS_Store":                      file(6148),
		"._a.jpg":                        file(4096),
	}
	es := scan(t, m, Options{Fold: true})
	if len(es) != 4 {
		t.Fatalf("achou %d entradas, quer 4 (lixeira Windows, .Trashes, .DS_Store, ._a.jpg): %+v", len(es), es)
	}
	r := byName(es, "$RECYCLE.BIN")
	// itens = tudo que some junto: S-1-5-21-1 (pasta) + $I + $R + desktop.ini
	if r == nil || r.Items != 4 || r.Bytes != 1139 || r.Kind != "pasta" || r.State != StateOK || !r.Deletable || !r.DefaultMarked || r.Origin != OriginWindows {
		t.Errorf("$RECYCLE.BIN = %+v", r)
	}
	if tr := byName(es, ".Trashes"); tr == nil || tr.Items != 2 || tr.Bytes != 5 || tr.Origin != OriginMac {
		t.Errorf(".Trashes = %+v", tr)
	}
	if ds := byName(es, ".DS_Store"); ds == nil || ds.Kind != "arquivo" || ds.Items != 1 || ds.Bytes != 6148 || ds.DefaultMarked || !ds.Deletable {
		t.Errorf(".DS_Store = %+v", ds)
	}
	if byName(es, "Fotos") != nil {
		t.Error("pasta fora da lista fechada não entra")
	}
}

func TestScanSemFoldNaoCasaOutraCaixa(t *testing.T) {
	m := fstest.MapFS{"$recycle.bin/x": file(1), "lost+found/f": file(2)}
	es := scan(t, m, Options{Fold: false})
	if byName(es, "$recycle.bin") != nil {
		t.Error("ext4: $recycle.bin é outra pasta")
	}
	if lf := byName(es, "lost+found"); lf == nil || lf.Deletable || lf.Category != CatShowOnly {
		t.Errorf("lost+found = %+v", lf)
	}
}

// Link no lugar da pasta da lista NUNCA é seguido nem apagável (o link pode apontar para fora do volume).
func TestScanLinkNoLugarDaPasta(t *testing.T) {
	m := fstest.MapFS{
		"$RECYCLE.BIN":   &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("/Users/alguem")},
		"fora/segredo":   file(777),
		".Trashes/ok.db": file(3),
	}
	es := scan(t, m, Options{Fold: true})
	l := byName(es, "$RECYCLE.BIN")
	if l == nil || l.Kind != "link" || l.State != StateIgnored || l.Deletable || l.Items != 0 || l.Bytes != 0 {
		t.Fatalf("link = %+v", l)
	}
	if o := byName(es, ".Trashes"); o == nil || o.Items != 1 {
		t.Errorf(".Trashes = %+v", o)
	}
}

func TestScanTipoErrado(t *testing.T) {
	m := fstest.MapFS{
		".Trashes":  file(1),                    // arquivo onde se espera pasta
		".DS_Store": {Mode: fs.ModeDir | 0o755}, // pasta onde se espera arquivo
	}
	m[".DS_Store/x"] = file(1)
	es := scan(t, m, Options{Fold: true})
	for _, n := range []string{".Trashes", ".DS_Store"} {
		e := byName(es, n)
		if e == nil || e.State != StateIgnored || e.Deletable || e.Items != 0 {
			t.Errorf("%s = %+v", n, e)
		}
	}
}

// Dentro da lixeira, link/pipe/socket/ponto de reanálise são contados e NÃO seguidos; pasta em outro dispositivo é ignorada.
func TestScanNaoSegueNemAtravessa(t *testing.T) {
	m := fstest.MapFS{
		".Trashes":             {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		".Trashes/501":         {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		".Trashes/501/a":       {Data: make([]byte, 10), Sys: fakeSys{dev: 7}},
		".Trashes/501/lnk":     {Mode: fs.ModeSymlink, Data: []byte("/"), Sys: fakeSys{dev: 7}},
		".Trashes/501/junc":    {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7, reparse: true}},
		".Trashes/501/junc/zz": {Data: make([]byte, 5000), Sys: fakeSys{dev: 7}},
		".Trashes/501/mnt":     {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 9}},
		".Trashes/501/mnt/big": {Data: make([]byte, 99999), Sys: fakeSys{dev: 9}},
		".Trashes/501/fifo":    {Mode: fs.ModeNamedPipe, Sys: fakeSys{dev: 7}},
		".":                    {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
	}
	e := byName(scan(t, m, Options{Fold: true}), ".Trashes")
	if e == nil {
		t.Fatal("sem .Trashes")
	}
	// contam: 501, a, lnk, junc, fifo = 5 itens; mnt é outro dispositivo (não conta e não entra)
	if e.Items != 5 || e.Bytes != 10 || e.NotFollowed != 3 || e.OtherDevice != 1 || e.State != StateOK {
		t.Errorf("e = %+v", e)
	}
}

func TestScanPastaDaListaEmOutroDispositivo(t *testing.T) {
	m := fstest.MapFS{
		".":              {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 1}},
		".Trashes":       {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 2}},
		".Trashes/x":     {Data: make([]byte, 5), Sys: fakeSys{dev: 2}},
		"$RECYCLE.BIN":   {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 1}},
		"$RECYCLE.BIN/y": {Data: make([]byte, 5), Sys: fakeSys{dev: 1}},
	}
	es := scan(t, m, Options{Fold: true})
	if e := byName(es, ".Trashes"); e == nil || e.State != StateIgnored || e.Deletable || e.Items != 0 {
		t.Errorf(".Trashes noutro dispositivo = %+v", e)
	}
	if e := byName(es, "$RECYCLE.BIN"); e == nil || e.State != StateOK || e.Items != 1 {
		t.Errorf("$RECYCLE.BIN = %+v", e)
	}
}

func TestScanSoMostrarNuncaApagavel(t *testing.T) {
	m := fstest.MapFS{"System Volume Information/x": file(3), "FOUND.000/y": file(4), ".DocumentRevisions-V100/z": file(5), "lost+found/q": file(1)}
	es := scan(t, m, Options{Fold: true})
	if len(es) != 4 {
		t.Fatalf("achou %d, quer 4", len(es))
	}
	for _, e := range es {
		if e.Deletable || e.DefaultMarked || e.Category != CatShowOnly {
			t.Errorf("%s: só mostrar, nunca apagar: %+v", e.Raw, e)
		}
	}
}

func TestScanVolumeSomenteLeituraNaoApaga(t *testing.T) {
	m := fstest.MapFS{"$RECYCLE.BIN/a": file(1)}
	e := byName(scan(t, m, Options{Fold: true, ReadOnly: true}), "$RECYCLE.BIN")
	if e == nil || e.Deletable || e.Items != 1 {
		t.Errorf("em volume somente leitura mostra e não apaga: %+v", e)
	}
}

func TestScanLimites(t *testing.T) {
	m := fstest.MapFS{}
	for i := 0; i < 50; i++ {
		m[filepath.ToSlash(filepath.Join("$RECYCLE.BIN", "d", string(rune('a'+i%26))+string(rune('a'+i/26))))] = file(1)
	}
	e := byName(scan(t, m, Options{Fold: true, Limits: Limits{MaxItems: 10}}), "$RECYCLE.BIN")
	if e == nil || !e.Truncated || e.Items > 10 || e.Items < 10 {
		t.Errorf("limite de itens: %+v", e)
	}
	deep := fstest.MapFS{"$RECYCLE.BIN/1/2/3/4/5/6/f": file(1)}
	e = byName(scan(t, deep, Options{Fold: true, Limits: Limits{MaxDepth: 3}}), "$RECYCLE.BIN")
	if e == nil || !e.Truncated {
		t.Errorf("limite de profundidade: %+v", e)
	}
}

func TestScanCancelado(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := fstest.MapFS{"$RECYCLE.BIN/a": file(1)}
	if _, err := ScanRoot(ctx, FromFS(m), Options{Fold: true}); err == nil {
		t.Error("contexto cancelado tem de devolver erro")
	}
}

func TestScanNomeInvalidoNaoVazaControle(t *testing.T) {
	m := fstest.MapFS{"._\x1b[31mX\u202e": file(1)}
	e := scan(t, m, Options{Fold: true})
	if len(e) != 1 || e[0].Raw != "._\x1b[31mX\u202e" || e[0].Name != `._\x1b[31mX\u202e` {
		t.Errorf("e = %+v", e)
	}
}

// ---- no disco de verdade (diretório temporário): link de verdade e permissão negada ----

func realRoot(t *testing.T, dir string) Tree {
	t.Helper()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return NewRootTree(r)
}

func TestScanDiscoRealLinkParaFora(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("link simbólico exige privilégio no Windows")
	}
	base := t.TempDir()
	vol, fora := filepath.Join(base, "vol"), filepath.Join(base, "fora")
	for _, d := range []string{vol, fora, filepath.Join(vol, ".Trashes", "501")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(fora, "segredo.txt"), 1234)
	mustWrite(t, filepath.Join(vol, ".Trashes", "501", "a.txt"), 7)
	// 1) link DENTRO da lixeira apontando para fora
	if err := os.Symlink(fora, filepath.Join(vol, ".Trashes", "501", "para-fora")); err != nil {
		t.Fatal(err)
	}
	// 2) link NO LUGAR da pasta da lista
	if err := os.Symlink(fora, filepath.Join(vol, "$RECYCLE.BIN")); err != nil {
		t.Fatal(err)
	}
	es := scan(t, realRoot(t, vol), Options{Fold: true})
	tr := byName(es, ".Trashes")
	if tr == nil || tr.Items != 3 || tr.Bytes != 7 || tr.NotFollowed != 1 {
		t.Errorf(".Trashes = %+v (o link para fora conta como 1 item e não é seguido)", tr)
	}
	rb := byName(es, "$RECYCLE.BIN")
	if rb == nil || rb.Kind != "link" || rb.State != StateIgnored || rb.Deletable || rb.Items != 0 || rb.Bytes != 0 {
		t.Errorf("$RECYCLE.BIN (link) = %+v", rb)
	}
}

func TestScanDiscoRealSemPermissao(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("precisa de Unix e de usuário comum")
	}
	vol := t.TempDir()
	closed := filepath.Join(vol, ".Trashes", "501")
	if err := os.MkdirAll(closed, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(closed, "a"), 1)
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
	e := byName(scan(t, realRoot(t, vol), Options{Fold: true}), ".Trashes")
	if e == nil || e.State != StateNoPerm || e.Unreadable != 1 || e.Deletable {
		t.Errorf(".Trashes sem permissão = %+v", e)
	}
}

func mustWrite(t *testing.T, p string, n int) {
	t.Helper()
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Diretório maior que o lote de leitura (dirBatch): nenhuma entrada se perde entre um lote e outro.
func TestScanDiretorioMaiorQueOLote(t *testing.T) {
	m := fstest.MapFS{}
	for i := 0; i < dirBatch*2+37; i++ {
		m[".Trashes/501/f"+strconv.Itoa(i)] = file(2)
	}
	e := byName(scan(t, m, Options{Fold: true}), ".Trashes")
	want := dirBatch*2 + 37 + 1 // os arquivos e a pasta 501
	if e == nil || e.Items != want || e.Bytes != int64(2*(dirBatch*2+37)) || e.Truncated {
		t.Errorf("e = %+v, quer %d itens", e, want)
	}
}

// Nome com UTF-8 inválido (normal em ext4, ex.: .Trash-1000/files/<nome em latin1>): o os.Root.FS() o recusaria por causa do
// fs.ValidPath e a pasta viraria "erro"; a leitura pelo *os.Root conta tudo. O APFS recusa criar o nome: o teste pula lá e
// roda no Linux (CI).
func TestScanDiscoRealNomeInvalido(t *testing.T) {
	vol := t.TempDir()
	dir := filepath.Join(vol, ".Trash-1000", "files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a\xffb"), make([]byte, 9), 0o644); err != nil {
		t.Skipf("este sistema de arquivos recusa nome com UTF-8 inválido: %v", err)
	}
	mustWrite(t, filepath.Join(dir, "normal"), 1)
	if err := os.WriteFile(filepath.Join(vol, "._\xfe\x1bz"), make([]byte, 3), 0o644); err != nil {
		t.Skipf("recusa nome inválido: %v", err)
	}
	es := scan(t, realRoot(t, vol), Options{Fold: false})
	e := byName(es, ".Trash-1000")
	if e == nil || e.State != StateOK || e.Items != 3 || e.Bytes != 10 || !e.Deletable { // files, a\xffb, normal
		t.Errorf(".Trash-1000 = %+v", e)
	}
	d := byName(es, "._\xfe\x1bz")
	if d == nil || d.Raw != "._\xfe\x1bz" || strings.ContainsAny(d.Name, "\x1b") {
		t.Errorf("._ inválido = %+v", d)
	}
}
