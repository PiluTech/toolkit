package lixeiras

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/exec/exectest"
)

// Testes da revisão do PR 1 (itens 1 a 7 e menores). Cada um nasceu vermelho antes da correção.

var (
	errEPERM  error = syscall.EPERM
	errEACCES error = syscall.EACCES
)

// Item 3: outro ponto de montagem ou link dentro = não apagável por inteiro, com o motivo, e nunca marcada.
func TestScanOutroPontoImpedeELinkNao(t *testing.T) {
	m := fstest.MapFS{
		".":                           {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		".Trashes":                    {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		".Trashes/501":                {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		".Trashes/501/mnt":            {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 9}},
		"$RECYCLE.BIN":                {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		"$RECYCLE.BIN/S-1-5-21-1":     {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		"$RECYCLE.BIN/S-1-5-21-1/lnk": {Mode: fs.ModeSymlink, Data: []byte("/"), Sys: fakeSys{dev: 7}},
		".Trash-1000":                 {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		".Trash-1000/files/a":         {Data: []byte("x"), Sys: fakeSys{dev: 7}},
	}
	es := scan(t, m, Options{GOOS: "windows", SID: "S-1-5-21-1", Fold: true})
	if e := byName(es, ".Trashes"); e.Deletable || e.DefaultMarked || e.Why != WhyOtherDevice || e.OtherDevice != 1 {
		t.Errorf(".Trashes com outro ponto: %+v", e)
	}
	// PR 2: o apagar é item a item e remove o próprio link, sem seguir: link dentro NÃO impede mais (outro ponto de montagem, sim)
	if e := byName(es, "$RECYCLE.BIN"); !e.Deletable || !e.DefaultMarked || e.Why != "" || e.NotFollowed != 1 {
		t.Errorf("$RECYCLE.BIN com link: %+v", e)
	}
	if e := byName(es, ".Trash-1000"); !e.Deletable || !e.Explicit || e.Why != WhyForeign {
		t.Errorf("sem ressalva continua apagável: %+v", e)
	}
}

// Menor: default_marked=false sempre que não for apagável.
func TestScanNaoApagavelNuncaMarcada(t *testing.T) {
	m := fstest.MapFS{"$RECYCLE.BIN/S-1-5-21-1/$I0001": file(1)}
	for _, o := range []Options{{Fold: true, ReadOnly: true}} {
		es := scan(t, m, o)
		if e := es[0]; e.Deletable || e.DefaultMarked || e.Why != WhyReadOnly {
			t.Errorf("somente leitura: %+v", e)
		}
	}
}

// failTree entrega as n primeiras entradas da raiz e então falha.
type failTree struct {
	Tree
	after int
	err   error
}

func (f failTree) ReadDir(name string, fn func(fs.DirEntry) bool) error {
	if name != "." {
		return f.Tree.ReadDir(name, fn)
	}
	n := 0
	var stopped bool
	err := f.Tree.ReadDir(name, func(d fs.DirEntry) bool {
		if n >= f.after {
			stopped = true
			return false
		}
		n++
		return fn(d)
	})
	if stopped {
		return f.err
	}
	return err
}

// Item 4: erro no meio da leitura da raiz = lista incompleta, nada apagável (e nunca "nenhuma lixeira").
func TestScanErroNoMeioDaRaizEIncompleto(t *testing.T) {
	m := fstest.MapFS{"$RECYCLE.BIN/S-1-5-21-1/$I0001": file(1), ".Trashes/501/a": file(2), "z.txt": file(1)}
	rs, err := ScanRoot(context.Background(), failTree{Tree: FromFS(m), after: 1, err: errors.New("input/output error")}, Options{Fold: true})
	if err != nil {
		t.Fatal(err)
	}
	if !rs.Incomplete || rs.Err == "" || len(rs.Entries) == 0 {
		t.Fatalf("rs = %+v", rs)
	}
	for _, e := range rs.Entries {
		if e.Deletable || e.DefaultMarked || e.Why != WhyIncomplete {
			t.Errorf("lista incompleta: nada apagável: %+v", e)
		}
	}
}

func TestScanCorteEmMaxRootEIncompleto(t *testing.T) {
	m := fstest.MapFS{"a": file(1), "b": file(1), "c": file(1), "$RECYCLE.BIN/x": file(1)}
	rs, err := ScanRoot(context.Background(), FromFS(m), Options{Fold: true, Limits: Limits{MaxRoot: 2}})
	if err != nil || !rs.Incomplete {
		t.Fatalf("rs=%+v err=%v", rs, err)
	}
	for _, e := range rs.Entries {
		if e.Deletable || e.DefaultMarked {
			t.Errorf("incompleta: %+v", e)
		}
	}
	rs, _ = ScanRoot(context.Background(), FromFS(m), Options{Fold: true})
	if rs.Incomplete {
		t.Errorf("sem corte não é incompleta: %+v", rs)
	}
}

// Item 7: nomes ambíguos só vêm marcados com evidência no conteúdo.
func TestScanNomesAmbiguosPedemEvidencia(t *testing.T) {
	m := fstest.MapFS{
		"RECYCLER/S-1-5-21-5/INFO2": file(5), // XP: pasta com SID
		"Recycled/INFO2":            file(5),
		".Trash/1000/files/a":       file(1), ".Trash/1000/info/a.trashinfo": file(1),
		"$RECYCLE.BIN/S-1-5-21-1/x": file(1), ".Trashes/501/a": file(1), // nomes inequívocos: não pedem prova
	}
	es := scan(t, m, Options{Fold: true})
	for _, n := range []string{"RECYCLER", "Recycled", ".Trash", "$RECYCLE.BIN", ".Trashes"} {
		if e := byName(es, n); e == nil || !Markable(*e) || !e.Deletable {
			t.Errorf("%s deveria ser marcável: %+v", n, e)
		}
	}
	if e := byName(es, "RECYCLER"); !e.Evidence {
		t.Errorf("RECYCLER sem Evidence: %+v", e)
	}
	// sem evidência: desmarcadas, com o motivo
	m = fstest.MapFS{"RECYCLER/foto.jpg": file(9), "Recycled/x.txt": file(1), ".Trash/qualquer": file(1), "RECYCLER2": file(1)}
	es = scan(t, m, Options{Fold: true})
	for _, n := range []string{"RECYCLER", "Recycled", ".Trash"} {
		e := byName(es, n)
		if e == nil || Markable(*e) || e.Evidence || (e.Why != WhyNoEvidence && e.Why != WhyUnproven) {
			t.Errorf("%s sem prova: %+v", n, e)
		}
	}
	// pasta vazia também não prova nada
	es = scan(t, fstest.MapFS{"RECYCLER": {Mode: fs.ModeDir | 0o755}}, Options{Fold: true})
	if e := byName(es, "RECYCLER"); e == nil || e.DefaultMarked {
		t.Errorf("RECYCLER vazia: %+v", e)
	}
}

// permTree falha a leitura de uma pasta com o erro dado e mente o modo dela.
type permTree struct {
	Tree
	err  error
	mode fs.FileMode
}

type modeInfo struct {
	fs.FileInfo
	mode fs.FileMode
}

func (m modeInfo) Mode() fs.FileMode { return m.mode }

func (p permTree) Lstat(name string) (fs.FileInfo, error) {
	fi, err := p.Tree.Lstat(name)
	if err != nil || name == "." || p.mode == 0 {
		return fi, err
	}
	return modeInfo{fi, p.mode}, nil
}

func (p permTree) ReadDir(name string, fn func(fs.DirEntry) bool) error {
	if name != "." {
		return &fs.PathError{Op: "open", Path: name, Err: p.err}
	}
	return p.Tree.ReadDir(name, fn)
}

func TestPermissaoEPERMxEACCES(t *testing.T) {
	m := fstest.MapFS{".Trashes/501/a": file(1)}
	cases := []struct {
		name string
		err  error
		want string
	}{{"eperm", errEPERM, PermPrivacy}, {"eacces", errEACCES, PermMode}}
	for _, c := range cases {
		es := scan(t, permTree{Tree: FromFS(m), err: c.err}, Options{Fold: true})
		e := byName(es, ".Trashes")
		if e == nil || e.State != StateNoPerm || e.PermKind != c.want || e.Deletable || e.Why != WhyState {
			t.Errorf("%s: %+v", c.name, e)
		}
	}
	// o .Trashes do Finder: modo 1333, sem leitura. Caso comum, com o porquê.
	es := scan(t, permTree{Tree: FromFS(m), err: errEACCES, mode: fs.ModeDir | fs.ModeSticky | 0o333}, Options{Fold: true})
	if e := byName(es, ".Trashes"); !e.NoRead || e.PermKind != PermMode || e.State != StateNoPerm {
		t.Errorf(".Trashes 1333: %+v", e)
	}
	es = scan(t, permTree{Tree: FromFS(m), err: errEACCES, mode: fs.ModeDir | 0o755}, Options{Fold: true})
	if e := byName(es, ".Trashes"); e.NoRead {
		t.Errorf("pasta legível pelo modo não é NoRead: %+v", e)
	}
}

func TestTextoPermissaoDiferenteEVerdadeiro(t *testing.T) {
	mk := func(e Entry, goos string) string {
		vr := VolumeReport{Volume: Volume{Mount: "/Volumes/X", Eligible: true, Mounted: true}, Entries: []Entry{e}}
		vr.Notes = permNotes(goos, vr.Entries)
		return Text(&Report{OS: goos, Volumes: []VolumeReport{vr}}, diagfmt.PT)
	}
	base := Entry{Raw: ".Trashes", Name: ".Trashes", Category: CatTrash, Origin: OriginMac, State: StateNoPerm}
	priv, mode, finder := base, base, base
	priv.PermKind = PermPrivacy
	mode.PermKind = PermMode
	finder.PermKind, finder.NoRead = PermMode, true
	tp, tm, tf := mk(priv, "darwin"), mk(mode, "darwin"), mk(finder, "darwin")
	if !strings.Contains(tp, "Privacidade") || strings.Contains(tp, "modo da pasta") {
		t.Errorf("EPERM no macOS fala de privacidade:\n%s", tp)
	}
	if strings.Contains(tm, "Privacidade") || !strings.Contains(tm, "dono") {
		t.Errorf("EACCES fala de dono/modo, não de privacidade:\n%s", tm)
	}
	if !strings.Contains(tf, "Finder") || !strings.Contains(tf, "1333") || strings.Contains(tf, "Acesso Total") {
		t.Errorf(".Trashes do Finder:\n%s", tf)
	}
	for _, l := range []diagfmt.Lang{diagfmt.EN, diagfmt.ES} {
		a := Text(&Report{OS: "darwin", Volumes: []VolumeReport{{Volume: Volume{Mount: "/V", Eligible: true}, Entries: []Entry{finder}, Notes: permNotes("darwin", []Entry{finder})}}}, l)
		if strings.Contains(a, "não") || !strings.Contains(a, "Finder") {
			t.Errorf("sem tradução (%v):\n%s", l, a)
		}
	}
}

// Menor: falha na listagem aparece no texto em vez de "nenhum SSD".
func TestTextoFalhaNaListagemNaoDizNenhumSSD(t *testing.T) {
	txt := Text(&Report{OS: "linux", Skipped: []string{"lsblk não encontrado"}}, diagfmt.PT)
	if strings.Contains(txt, "Nenhum SSD") || !strings.Contains(txt, "lsblk não encontrado") || !strings.Contains(txt, "Não deu para listar") {
		t.Errorf("texto:\n%s", txt)
	}
	if txt := Text(&Report{OS: "linux"}, diagfmt.PT); !strings.Contains(txt, "Nenhum SSD") {
		t.Errorf("sem falha e sem volume segue dizendo nenhum:\n%s", txt)
	}
}

// Item 2 (Mac): mesmo ponto de montagem, mesmo st_dev e mesmo nó, UUID diferente na segunda consulta = recusado.
func TestOpenVolumeTrocaDeUUIDERecusada(t *testing.T) {
	dir, dev := realMount(t)
	plant(t, dir)
	f := exectest.New(t)
	f.On("/usr/sbin/diskutil info -plist /", exectest.Exit(0, sysRoot))
	f.On("/usr/sbin/diskutil list -plist external", exectest.Exit(0, plistXML(macList(leaf("disk5s1", dir)))))
	a := macInfo(Dict{"MountPoint": dir})
	b := macInfo(Dict{"MountPoint": dir, "VolumeUUID": "22222222-0000-0000-0000-000000000000"})
	f.On("/usr/sbin/diskutil info -plist disk5s1", exectest.Exit(0, plistXML(a)), exectest.Exit(0, plistXML(b)))
	deps := Deps{Runner: f, DeviceNodeID: func(string) (uint64, error) { return dev, nil }}
	vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]
	if vr.Volume.Eligible || vr.Volume.Refusal != RefIdentity || len(vr.Entries) != 0 {
		t.Errorf("troca de UUID não foi percebida: %+v", vr)
	}
	// mesma resposta nas duas consultas = lê
	f = exectest.New(t)
	f.On("/usr/sbin/diskutil info -plist /", exectest.Exit(0, sysRoot))
	f.On("/usr/sbin/diskutil list -plist external", exectest.Exit(0, plistXML(macList(leaf("disk5s1", dir)))))
	f.On("/usr/sbin/diskutil info -plist disk5s1", exectest.Exit(0, plistXML(a)))
	deps.Runner = f
	if vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]; !vr.Volume.Eligible || len(vr.Entries) == 0 {
		t.Errorf("volume estável não foi lido: %+v", vr)
	}
}

// Item 2: sem UUID = recusado (Mac e Linux).
func TestSemUUIDERecusado(t *testing.T) {
	info := macInfo(nil)
	delete(info, "VolumeUUID")
	f := macRunner(t, sysRoot, macList(leaf("disk5s1", "/Volumes/SSD")), map[string]Dict{"disk5s1": info})
	if v, _ := macVols(t, f, devOK); len(v) != 1 || v[0].Eligible || v[0].Refusal != RefIdentity {
		t.Errorf("mac sem UUID: %+v", v)
	}
	js := strings.Replace(lsblkSys, `"uuid":"1A2B3C4D5E6F7A8B"`, `"uuid":null`, 1)
	if v, _ := linVols(linRunner(t, js), mountinfoSys, nil); len(v) == 0 || v[0].Eligible || v[0].Refusal != RefIdentity {
		t.Errorf("linux sem UUID: %+v", v)
	}
}

// Item 6: EFI/Recovery montada em disco externo é recusada por Content (Mac) e PARTTYPE (Linux).
func TestParticaoDeServicoRecusadaMac(t *testing.T) {
	for _, c := range []string{"EFI", "Apple_Boot", "Apple_APFS_Recovery", "C12A7328-F81F-11D2-BA4B-00A0C93EC93B", "DE94BBA4-06D1-4D40-A16A-BFD50179D6AC"} {
		f := macRunner(t, sysRoot, macList(leaf("disk5s1", "/Volumes/EFI")), map[string]Dict{"disk5s1": macInfo(Dict{"Content": c, "MountPoint": "/Volumes/EFI", "FilesystemType": "msdos"})})
		v, _ := macVols(t, f, devOK)
		if len(v) != 1 || v[0].Eligible || v[0].Refusal != RefPartition {
			t.Errorf("%s: %+v", c, v)
		}
	}
}

func TestParticaoDeServicoRecusadaLinux(t *testing.T) {
	for _, pt := range []string{"c12a7328-f81f-11d2-ba4b-00a0c93ec93b", "C12A7328-F81F-11D2-BA4B-00A0C93EC93B", "de94bba4-06d1-4d40-a16a-bfd50179d6ac", "0xef"} {
		js := strings.Replace(lsblkSys, `"type":"part","tran":null,"fstype":"ntfs"`, `"type":"part","tran":null,"parttype":"`+pt+`","fstype":"ntfs"`, 1)
		v, _ := linVols(linRunner(t, js), mountinfoSys, nil)
		if len(v) == 0 || v[0].Eligible || v[0].Refusal != RefPartition {
			t.Errorf("%s: %+v", pt, v)
		}
	}
	js := strings.Replace(lsblkSys, `"type":"part","tran":null,"fstype":"ntfs"`, `"type":"part","tran":null,"parttype":"ebd0a0a2-b9e5-4433-87c0-68b6b72699c7","fstype":"ntfs"`, 1)
	if v, _ := linVols(linRunner(t, js), mountinfoSys, nil); len(v) == 0 || !v[0].Eligible {
		t.Errorf("partição de dados Microsoft é normal: %+v", v)
	}
}

func TestParticaoDeServicoRecusadaWindows(t *testing.T) {
	js := strings.Replace(winJSON, `"Letter":"E",`, `"Letter":"E","PartType":"System",`, 1)
	vols, _, _ := winVols(t, js)
	if vols[0].Eligible || vols[0].Refusal != RefPartition {
		t.Errorf("EFI no USB: %+v", vols[0])
	}
	// EFI sem letra: continua sendo partição de serviço, não "monte para ver"
	js = strings.Replace(winJSON, `"Letter":"E","Paths":["E:\\"]`, `"Letter":"","PartType":"Recovery","Paths":[]`, 1)
	vols, _, _ = winVols(t, js)
	if vols[0].Refusal != RefPartition {
		t.Errorf("recovery sem letra: %+v", vols[0])
	}
}

// Item 2 (Windows): o GUID do volume é a identidade (o serial de 32 bits sozinho não basta).
func TestWindowsExigeGUID(t *testing.T) {
	vols, _, _ := winVols(t, winJSON)
	if vols[0].UUID != "bbbbbbbb-0000-0000-0000-000000000002" || vols[0].Serial != "BBBB0002" || !vols[0].Eligible {
		t.Errorf("ssd = %+v", vols[0])
	}
	js := strings.Replace(winJSON, `"VolumePath":"\\\\?\\Volume{bbbbbbbb-0000-0000-0000-000000000002}\\"`, `"VolumePath":"\\\\?\\GLOBALROOT\\Device\\x\\"`, 1)
	vols, _, _ = winVols(t, js)
	if vols[0].Eligible || vols[0].Refusal != RefIdentity {
		t.Errorf("sem GUID de volume: %+v", vols[0])
	}
}

// Menores do Linux: disco do sistema por prefixo, exigir ter achado "/", recusar bind de subpasta.
func TestLinuxBindDeSubpastaRecusado(t *testing.T) {
	mi := strings.Replace(mountinfoSys, "40 22 8:17 / /media", "40 22 8:17 /backup /media", 1)
	v, _ := linVols(linRunner(t, lsblkSys), mi, nil)
	if len(v) == 0 || v[0].Eligible {
		t.Errorf("bind de subpasta: %+v", v)
	}
	// o mesmo dispositivo montado duas vezes: vale a montagem da raiz
	mi = mountinfoSys + "50 22 8:17 /sub /mnt/sub rw - ntfs /dev/sdb1 rw\n"
	if v, _ := linVols(linRunner(t, lsblkSys), mi, nil); len(v) == 0 || !v[0].Eligible || v[0].Mount != "/media/user/DISCO EXT" {
		t.Errorf("montagem da raiz e outra de subpasta: %+v", v)
	}
}

func TestLinuxDiscoDoSistemaPorPrefixo(t *testing.T) {
	// o USB tem uma partição montada sob /var/lib: o disco dele guarda parte do sistema
	js := strings.Replace(lsblkSys, `"mountpoints":[null]},
   {"name":"sdb3"`, `"mountpoints":["/var/lib/docker"]},
   {"name":"sdb3"`, 1)
	v, _ := linVols(linRunner(t, js), mountinfoSys, nil)
	for _, x := range v {
		if x.Eligible {
			t.Errorf("disco com montagem sob /var não é externo de dados: %+v", x)
		}
	}
	// sem "/" achado, nada é candidato, mesmo que /boot/efi apareça
	js = strings.Replace(lsblkSys, `"mountpoints":["/"]`, `"mountpoints":["/mnt/y"]`, 1)
	for _, x := range func() []Volume { v, _ := linVols(linRunner(t, js), mountinfoSys, nil); return v }() {
		if x.Eligible {
			t.Errorf("sem achar a raiz do sistema: %+v", x)
		}
	}
}

// Menor: volume travado não prende a ferramenta.
func TestVolumeTravadoTemTempoMaximo(t *testing.T) {
	dir, dev := realMount(t)
	plant(t, dir)
	_, deps := macWith(t, dir, nil, dev)
	block := make(chan struct{})
	defer close(block)
	deps.scanRoot = func(_ context.Context, _ Tree, _ Options) (RootScan, error) {
		<-block
		return RootScan{}, nil
	}
	start := time.Now()
	vr := Collect(context.Background(), "darwin", deps, "", Limits{VolumeTimeout: 100 * time.Millisecond}).Volumes[0]
	if time.Since(start) > 5*time.Second {
		t.Fatal("o volume travado prendeu a leitura")
	}
	if !vr.Incomplete || len(vr.Entries) != 0 || !hasNote(vr, NoteTimeout) || hasNote(vr, NoteNone) {
		t.Errorf("vr = %+v", vr)
	}
}

// Item 4 no Collect: leitura incompleta tem nota e nunca a nota "nada".
func TestCollectIncompletoNuncaDizNada(t *testing.T) {
	dir, dev := realMount(t)
	plant(t, dir)
	_, deps := macWith(t, dir, nil, dev)
	vr := Collect(context.Background(), "darwin", deps, "", Limits{MaxRoot: 2}).Volumes[0]
	if !vr.Incomplete || !hasNote(vr, NoteIncomplete) || hasNote(vr, NoteNone) {
		t.Fatalf("vr = %+v", vr)
	}
	for _, e := range vr.Entries {
		if e.Deletable || e.DefaultMarked {
			t.Errorf("incompleta: %+v", e)
		}
	}
}
