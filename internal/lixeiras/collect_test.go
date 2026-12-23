package lixeiras

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/PiluTech/toolkit/internal/exec/exectest"
)

// macWith monta um macOS falso cujo único volume externo está montado em mount, com o st_dev dev.
func macWith(t *testing.T, mount string, over Dict, dev uint64) (*exectest.FakeRunner, Deps) {
	t.Helper()
	f := macRunner(t, sysRoot, macList(leaf("disk5s1", mount)), map[string]Dict{"disk5s1": macInfo(merge(Dict{"MountPoint": mount}, over))})
	return f, Deps{Runner: f, DeviceNodeID: func(string) (uint64, error) { return dev, nil }}
}

func merge(a, b Dict) Dict {
	for k, v := range b {
		a[k] = v
	}
	return a
}

// realMount cria uma pasta temporária que faz o papel de volume montado e devolve o caminho SEM links e o st_dev dela.
func realMount(t *testing.T) (string, uint64) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("identidade por st_dev: só Unix (no Windows é o número de série; A VERIFICAR em VM)")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := sysDevice(fi)
	if !ok {
		t.Fatal("sem st_dev")
	}
	return dir, dev
}

func plant(t *testing.T, dir string) {
	t.Helper()
	for p, n := range map[string]int{
		"$RECYCLE.BIN/S-1-5-21-1/$I0001": 10, "$RECYCLE.BIN/S-1-5-21-1/$R0001": 1000,
		".Trashes/501/a.txt": 5, ".Trash-1000/files/b": 7, ".DS_Store": 6148, "._a.jpg": 4096, "Fotos/a.jpg": 99999,
	} {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, full, n)
	}
}

func TestCollectLeAPastaEscolhidaEConfereAIdentidade(t *testing.T) {
	dir, dev := realMount(t)
	plant(t, dir)
	_, deps := macWith(t, dir, nil, dev)
	deps.UID = func() (int, bool) { return 501, true }
	r := Collect(context.Background(), "darwin", deps, "", Limits{})
	if len(r.Volumes) != 1 {
		t.Fatalf("volumes = %+v", r.Volumes)
	}
	vr := r.Volumes[0]
	if !vr.Volume.Eligible || vr.Err != "" {
		t.Fatalf("vr = %+v", vr)
	}
	// APFS/exFAT do macOS não distinguem maiúsculas; o fixture usa exfat
	want := map[string]struct {
		items  int
		bytes  int64
		marked bool
	}{
		"$RECYCLE.BIN": {2, 1010, false}, ".Trashes": {1, 5, true}, ".Trash-1000": {2, 7, false}, ".DS_Store": {1, 6148, false}, "._a.jpg": {1, 4096, false},
	}
	if len(vr.Entries) != len(want) {
		t.Fatalf("entradas = %+v", vr.Entries)
	}
	for _, e := range vr.Entries {
		w, ok := want[e.Raw]
		if !ok || e.Items != w.items || e.Bytes != w.bytes || e.DefaultMarked != w.marked || !e.Deletable {
			t.Errorf("%s = %+v (quer %+v)", e.Raw, e, w)
		}
	}
}

// Uma pasta comum criada em /Volumes/AlgumaCoisa não é um volume: o st_dev dela não é o do dispositivo anunciado.
func TestCollectPastaFalsaEmVolumes(t *testing.T) {
	dir, dev := realMount(t)
	plant(t, dir)
	_, deps := macWith(t, dir, nil, dev+1)
	vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]
	if vr.Volume.Eligible || vr.Volume.Refusal != RefIdentity || len(vr.Entries) != 0 {
		t.Errorf("pasta falsa foi lida: %+v", vr)
	}
}

func TestCollectPontoDeMontagemLink(t *testing.T) {
	dir, dev := realMount(t)
	link := filepath.Join(t.TempDir(), "volume")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	plant(t, dir)
	_, deps := macWith(t, link, nil, dev)
	vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]
	if vr.Volume.Eligible || vr.Volume.Refusal != RefLink || len(vr.Entries) != 0 {
		t.Errorf("link foi lido: %+v", vr)
	}
}

func TestCollectNTFSNoMacSoMostra(t *testing.T) {
	dir, dev := realMount(t)
	plant(t, dir)
	_, deps := macWith(t, dir, Dict{"FilesystemType": "ntfs", "FilesystemName": "NTFS", "WritableVolume": false}, dev)
	vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]
	if len(vr.Entries) == 0 || !hasNote(vr, NoteNTFSMac) {
		t.Fatalf("vr = %+v", vr)
	}
	for _, e := range vr.Entries {
		if e.Deletable {
			t.Errorf("NTFS no macOS é só leitura: %s não pode ser apagável", e.Raw)
		}
	}
}

func TestCollectSomenteLeituraDoMountNaoApaga(t *testing.T) {
	dir, dev := realMount(t)
	plant(t, dir)
	_, deps := macWith(t, dir, Dict{"WritableVolume": false}, dev)
	vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]
	if !hasNote(vr, NoteReadOnly) {
		t.Errorf("sem nota de somente leitura: %+v", vr.Notes)
	}
	for _, e := range vr.Entries {
		if e.Deletable {
			t.Errorf("%s não pode ser apagável em volume somente leitura", e.Raw)
		}
	}
}

func TestCollectSemPermissaoEACCESExplicaDonoEModo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lê tudo")
	}
	dir, dev := realMount(t)
	plant(t, dir)
	closed := filepath.Join(dir, ".Trashes", "501")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
	_, deps := macWith(t, dir, nil, dev)
	vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]
	// chmod 0 é EACCES (dono/modo), não a privacidade do macOS (EPERM): a nota tem de dizer a verdade
	if !hasNote(vr, NoteNoPerm) || hasNote(vr, NoteNoPermMac) {
		t.Errorf("nota de permissão errada para EACCES: %+v", vr.Notes)
	}
	if e := byName(vr.Entries, ".Trashes"); e == nil || e.State != StateNoPerm || e.Deletable {
		t.Errorf(".Trashes = %+v", e)
	}
}

func TestCollectVolumeVazioDiz(t *testing.T) {
	dir, dev := realMount(t)
	_, deps := macWith(t, dir, nil, dev)
	vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]
	if len(vr.Entries) != 0 || !hasNote(vr, NoteNone) {
		t.Errorf("vr = %+v", vr)
	}
}

func TestCollectFiltraPeloPontoDeMontagem(t *testing.T) {
	dir, dev := realMount(t)
	_, deps := macWith(t, dir, nil, dev)
	if r := Collect(context.Background(), "darwin", deps, "/Volumes/Outro", Limits{}); len(r.Volumes) != 0 {
		t.Errorf("filtro por caminho que não é um volume candidato lê nada: %+v", r.Volumes)
	}
}

func hasNote(vr VolumeReport, code string) bool {
	for _, n := range vr.Notes {
		if n.Code == code {
			return true
		}
	}
	return false
}

// A leitura tem de funcionar com a raiz de um volume sem nenhum arquivo da lista, mesmo com nomes estranhos na raiz.
func TestCollectIgnoraOutrasEntradas(t *testing.T) {
	dir, dev := realMount(t)
	for _, n := range []string{"$recycle", "Trashes", ".Trash-abc", "lost+found "} {
		mustWrite(t, filepath.Join(dir, n), 1)
	}
	_, deps := macWith(t, dir, nil, dev)
	vr := Collect(context.Background(), "darwin", deps, "", Limits{}).Volumes[0]
	if len(vr.Entries) != 0 {
		t.Errorf("nada disso está na lista fechada: %+v", vr.Entries)
	}
}
