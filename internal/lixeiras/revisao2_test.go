package lixeiras

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

// Segunda revisão do Crivo (PR 95): cada teste nasceu vermelho.

// lstatFalha falha o Lstat do nome dado (disco que some no meio da leitura).
type lstatFalha struct {
	Tree
	name string
}

func (f lstatFalha) Lstat(n string) (fs.FileInfo, error) {
	if n == f.name {
		return nil, errors.New("i/o error")
	}
	return f.Tree.Lstat(n)
}

// 1) retorno antecipado nunca sai marcado nem apagável.
func TestRetornoAntecipadoNuncaMarcado(t *testing.T) {
	m := fstest.MapFS{
		".":                     {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		"$RECYCLE.BIN":          {Data: []byte("x"), Mode: 0o644, Sys: fakeSys{dev: 7}}, // arquivo no lugar da pasta
		".Trashes":              {Mode: fs.ModeSymlink | 0o777, Data: []byte("/etc"), Sys: fakeSys{dev: 7}},
		".Trash-1000":           {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 9}}, // outro ponto de montagem
		"RECYCLER":              {Mode: fs.ModeDir | 0o755, Sys: fakeSys{dev: 7}},
		"RECYCLER/S-1-5-21-1/a": {Data: []byte("x"), Sys: fakeSys{dev: 7}},
	}
	es := scan(t, m, Options{})
	for _, name := range []string{"$RECYCLE.BIN", ".Trashes", ".Trash-1000"} {
		e := byName(es, name)
		if e == nil {
			t.Fatalf("%s: entrada ausente", name)
		}
		if e.DefaultMarked || e.Deletable {
			t.Errorf("%s: marked=%v deletable=%v state=%s", name, e.DefaultMarked, e.Deletable, e.State)
		}
	}
	tr := lstatFalha{Tree: FromFS(fstest.MapFS{"$RECYCLE.BIN/a": file(1)}), name: "$RECYCLE.BIN"}
	got, err := ScanRoot(context.Background(), tr, Options{})
	if err != nil {
		t.Fatal(err)
	}
	e := byName(got.Entries, "$RECYCLE.BIN")
	if e == nil || e.DefaultMarked || e.Deletable {
		t.Errorf("falha no Lstat: %+v", e)
	}
}

// 2) leitura cortada por MaxItems ou MaxDepth: não apagável, desmarcada, motivo próprio.
func TestTruncadoNaoApagavel(t *testing.T) {
	m := fstest.MapFS{
		"$RECYCLE.BIN/S-1-5-21-1/a": file(1),
		"$RECYCLE.BIN/S-1-5-21-1/b": file(1),
		"$RECYCLE.BIN/S-1-5-21-1/c": file(1),
		".Trashes/501/x/y/z/w":      file(1),
	}
	for name, lim := range map[string]Limits{"$RECYCLE.BIN": {MaxItems: 2}, ".Trashes": {MaxDepth: 2}} {
		e := byName(scan(t, m, Options{Limits: lim}), name)
		if e == nil || !e.Truncated {
			t.Fatalf("%s: esperava Truncated: %+v", name, e)
		}
		if e.Deletable || e.DefaultMarked || e.Why != WhyTruncated {
			t.Errorf("%s: deletable=%v marked=%v why=%q", name, e.Deletable, e.DefaultMarked, e.Why)
		}
	}
}

// 3) prova de lixeira: $I/$R + 6 alfanuméricos exatos; desktop.ini sozinho não prova nada.
func TestTrashEvidenceEstrita(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		want  bool
	}{
		{"$Receitas.docx", []string{"$Receitas.docx"}, false},
		{"$resumo.txt", []string{"$resumo.txt"}, false},
		{"so desktop.ini", []string{"desktop.ini"}, false},
		{"$I + 6", []string{"$I0AB12Z.txt"}, true},
		{"$R + 6 sem extensão", []string{"$R9XYZ01"}, true},
		{"$I curto", []string{"$I0AB1"}, false},
		{"$I longo demais", []string{"$I0AB12Zx"}, false},
		{"$I com símbolo", []string{"$I0AB-2Z"}, false},
	}
	for _, c := range cases {
		m := fstest.MapFS{}
		for _, f := range c.files {
			m["RECYCLER/"+f] = file(1)
		}
		if got := trashEvidence(FromFS(m), "RECYCLER", "RECYCLER"); got != c.want {
			t.Errorf("%s: trashEvidence = %v, quer %v", c.name, got, c.want)
		}
	}
}

// 4) .Trashes 1333: ninguém tem leitura, só o root lê (o texto não pode dizer que o dono lê).
func TestNotaTrashesNaoDizQueODonoLe(t *testing.T) {
	r := &Report{OS: "darwin", Volumes: []VolumeReport{{
		Volume:  Volume{Mount: "/Volumes/X", Eligible: true},
		Entries: []Entry{},
		Notes:   []Note{{Code: NoteTrashesNoRead}},
	}}}
	for l, bad := range map[diagfmt.Lang][]string{
		diagfmt.PT: {"além do dono", "só ele lê"},
		diagfmt.EN: {"except for the owner", "only they can read"},
		diagfmt.ES: {"salvo para el dueño", "solo él lee"},
	} {
		out := Text(r, l)
		for _, s := range bad {
			if strings.Contains(out, s) {
				t.Errorf("lang %d: texto ainda diz %q", l, s)
			}
		}
		if !strings.Contains(out, "root") {
			t.Errorf("lang %d: texto deve dizer que só o root lê", l)
		}
	}
}

// 5a) Linux: disco que não é USB nem removível (NVMe/SATA em gabinete USB4/Thunderbolt) é descartado, mas dito.
func TestLinuxDiscoDescartadoApareceEmNaoLido(t *testing.T) {
	extra := `{"name":"nvme1n1","path":"/dev/nvme1n1","maj:min":"259:8","rm":false,"ro":false,"type":"disk","tran":"nvme","fstype":null,"label":null,"uuid":null,"mountpoints":[null],"children":[]},
 {"name":"loop0"`
	lsblk := strings.Replace(lsblkSys, `{"name":"loop0"`, extra, 1)
	vols, skipped := linVols(linRunner(t, lsblk), mountinfoSys, nil)
	if len(vols) != 2 {
		t.Fatalf("vols = %+v", vols)
	}
	if len(skipped) != 1 || !strings.Contains(skipped[0], "nvme1n1") {
		t.Fatalf("o disco descartado tem de aparecer em skipped com o nome: %v", skipped)
	}
	if strings.Contains(strings.Join(skipped, "|"), "nvme0n1") {
		t.Errorf("disco do sistema não entra em skipped: %v", skipped)
	}
}

// 5b) macOS: DeviceIdentifier inválido é descartado, mas dito.
func TestMacIdentificadorInvalidoApareceEmNaoLido(t *testing.T) {
	f := macRunner(t, sysRoot, macList(leaf("-plist", "/Volumes/Z")), nil)
	vols, skipped := macVols(t, f, devOK)
	if len(vols) != 0 || len(skipped) != 1 || !strings.Contains(skipped[0], "-plist") {
		t.Fatalf("vols=%v skipped=%v", vols, skipped)
	}
	out := Text(&Report{OS: "darwin", Skipped: skipped}, diagfmt.PT)
	if strings.Contains(out, "Nenhum SSD externo") {
		t.Errorf("texto falso: %s", out)
	}
}
