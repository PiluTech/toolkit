package lixeiras

import (
	"context"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/exec/exectest"
)

// Fixtures SINTÉTICAS (formato do ConvertTo-Json do PowerShell). A VERIFICAR numa VM Windows (docs/lixeiras.md).
const winJSON = `{"Sys":[0],"SystemDrive":"C:","Parts":[
 {"Disk":0,"Bus":"NVMe","DiskRO":false,"PartRO":false,"PartSystem":true,"Letter":"C","Paths":["C:\\"],"FS":"NTFS","Label":"Windows","DriveType":"Fixed","VolumePath":"\\\\?\\Volume{aaaaaaaa-0000-0000-0000-000000000001}\\","Serial":"AAAA0001"},
 {"Disk":1,"Bus":"USB","DiskRO":false,"PartRO":false,"PartSystem":false,"Letter":"E","Paths":["E:\\"],"FS":"exFAT","Label":"SSD","DriveType":"Fixed","VolumePath":"\\\\?\\Volume{bbbbbbbb-0000-0000-0000-000000000002}\\","Serial":"bbbb0002"},
 {"Disk":2,"Bus":"USB","DiskRO":false,"PartRO":true,"PartSystem":false,"Letter":"","Paths":["\\\\?\\Volume{cccccccc-0000-0000-0000-000000000003}\\"],"FS":"NTFS","Label":"SEMLETRA","DriveType":"Removable","VolumePath":"\\\\?\\Volume{cccccccc-0000-0000-0000-000000000003}\\","Serial":"CCCC0003"},
 {"Disk":2,"Bus":"USB","DiskRO":false,"PartRO":false,"PartSystem":false,"Letter":"G","Paths":["G:\\"],"FS":"FAT32","Label":"PEN","DriveType":"Removable","VolumePath":"\\\\?\\Volume{dddddddd-0000-0000-0000-000000000004}\\","Serial":""}
]}`

func winVols(t *testing.T, js string) ([]Volume, []string, *exectest.FakeRunner) {
	t.Helper()
	f := exectest.New(t)
	c := winCmd()
	f.On(c.String(), exectest.Exit(0, js))
	v, s := ListVolumes(context.Background(), "windows", Deps{Runner: f})
	return v, s, f
}

func TestWindowsListaSoUSBERecusaOSistema(t *testing.T) {
	vols, skipped, _ := winVols(t, winJSON)
	if len(skipped) != 0 || len(vols) != 3 {
		t.Fatalf("vols=%+v skipped=%v", vols, skipped)
	}
	ssd := vols[0]
	if !ssd.Eligible || ssd.Mount != `E:\` || ssd.FS != "exfat" || !ssd.CaseFold || ssd.Serial != "BBBB0002" || ssd.Disk != "PhysicalDrive1" || ssd.Bus != "USB" {
		t.Errorf("ssd = %+v", ssd)
	}
	if v := vols[1]; v.Mounted || v.Eligible || v.Refusal != RefNotMounted || !v.ReadOnly {
		t.Errorf("sem letra = %+v", v)
	}
	if v := vols[2]; v.Eligible || v.Refusal != RefIdentity {
		t.Errorf("sem número de série = %+v", v)
	}
}

func TestWindowsSistemaNoUSB(t *testing.T) {
	js := strings.Replace(winJSON, `"Sys":[0]`, `"Sys":[1]`, 1)
	vols, _, _ := winVols(t, js)
	if vols[0].Eligible || vols[0].Refusal != RefSameDisk {
		t.Errorf("sistema inicializado do disco USB: %+v", vols[0])
	}
}

func TestWindowsSemDiscoDoSistema(t *testing.T) {
	js := strings.Replace(strings.Replace(winJSON, `"Sys":[0]`, `"Sys":[]`, 1), `"PartSystem":true`, `"PartSystem":false`, 1)
	js = strings.Replace(js, `"SystemDrive":"C:"`, `"SystemDrive":""`, 1)
	vols, _, _ := winVols(t, js)
	for _, v := range vols {
		if v.Eligible {
			t.Errorf("sem saber o disco do sistema nada é candidato: %+v", v)
		}
	}
}

// PowerShell 5.1 devolve objeto (não lista) quando há um elemento só.
func TestWindowsUmElementoSo(t *testing.T) {
	js := `{"Sys":0,"SystemDrive":"C:","Parts":{"Disk":1,"Bus":"USB","PartRO":false,"DiskRO":false,"PartSystem":false,"Letter":"E","Paths":["E:\\"],"FS":"NTFS","Label":"X","DriveType":"Fixed","VolumePath":"\\\\?\\Volume{eeeeeeee-0000-0000-0000-000000000005}\\","Serial":"EEEE0005"}}`
	vols, skipped, _ := winVols(t, js)
	if len(skipped) != 0 || len(vols) != 1 || !vols[0].Eligible {
		t.Errorf("vols=%+v skipped=%v", vols, skipped)
	}
}

func TestWindowsFalhaViraSkipped(t *testing.T) {
	f := exectest.New(t)
	f.On(winCmd().String(), exectest.Exit(1, ""))
	vols, skipped := ListVolumes(context.Background(), "windows", Deps{Runner: f})
	if len(vols) != 0 || len(skipped) != 1 {
		t.Errorf("vols=%v skipped=%v", vols, skipped)
	}
	f = exectest.New(t)
	f.On(winCmd().String(), exectest.Exit(0, "não é json"))
	if vols, skipped = ListVolumes(context.Background(), "windows", Deps{Runner: f}); len(vols) != 0 || len(skipped) != 1 {
		t.Errorf("json ruim: vols=%v skipped=%v", vols, skipped)
	}
}
