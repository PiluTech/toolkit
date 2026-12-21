package lixeiras

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/exec/exectest"
)

// plistXML renderiza um Dict em plist XML (só para montar variações sintéticas dos fixtures reais).
func plistXML(d Dict) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0">`)
	writeVal(&b, d)
	b.WriteString(`</plist>`)
	return b.String()
}

func writeVal(b *strings.Builder, v any) {
	switch x := v.(type) {
	case Dict:
		b.WriteString("<dict>")
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(b, "<key>%s</key>", k)
			writeVal(b, x[k])
		}
		b.WriteString("</dict>")
	case []Dict:
		b.WriteString("<array>")
		for _, e := range x {
			writeVal(b, e)
		}
		b.WriteString("</array>")
	case string:
		b.WriteString("<string>")
		_ = xmlEscape(b, x)
		b.WriteString("</string>")
	case bool:
		if x {
			b.WriteString("<true/>")
		} else {
			b.WriteString("<false/>")
		}
	case int:
		fmt.Fprintf(b, "<integer>%d</integer>", x)
	}
}

func xmlEscape(b *strings.Builder, s string) error {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	_, err := b.WriteString(r.Replace(s))
	return err
}

// macInfo monta o `diskutil info -plist` de um volume externo comum; os testes alteram o que importa.
func macInfo(over Dict) Dict {
	d := Dict{
		"DeviceIdentifier": "disk5s1", "DeviceNode": "/dev/disk5s1", "ParentWholeDisk": "disk5", "MountPoint": "/Volumes/SSD",
		"VolumeName": "SSD", "FilesystemType": "exfat", "FilesystemName": "ExFAT", "VolumeUUID": "11111111-0000-0000-0000-000000000000",
		"Internal": false, "RemovableMediaOrExternalDevice": true, "SystemImage": false, "OSInternalMedia": false,
		"WritableVolume": true, "BusProtocol": "USB", "Content": "Windows_NTFS",
	}
	for k, v := range over {
		d[k] = v
	}
	return d
}

func macList(leaves ...Dict) Dict {
	return Dict{"AllDisksAndPartitions": []Dict{{"DeviceIdentifier": "disk5", "Partitions": leaves}}}
}

func macRunner(t *testing.T, rootInfo string, list Dict, infos map[string]Dict) *exectest.FakeRunner {
	t.Helper()
	f := exectest.New(t)
	f.On("/usr/sbin/diskutil info -plist /", exectest.Exit(0, rootInfo))
	f.On("/usr/sbin/diskutil list -plist external", exectest.Exit(0, plistXML(list)))
	for id, info := range infos {
		f.On("/usr/sbin/diskutil info -plist "+id, exectest.Exit(0, plistXML(info)))
	}
	return f
}

var sysRoot = plistXML(Dict{
	"DeviceIdentifier": "disk3s1s1", "MountPoint": "/", "ParentWholeDisk": "disk3", "Internal": true,
	"APFSPhysicalStores": []Dict{{"APFSPhysicalStore": "disk0s2"}},
})

func devOK(string) (uint64, error) { return 16777237, nil }

func macVols(t *testing.T, f *exectest.FakeRunner, dev func(string) (uint64, error)) ([]Volume, []string) {
	t.Helper()
	return ListVolumes(context.Background(), "darwin", Deps{Runner: f, DeviceNodeID: dev})
}

func leaf(id, mount string) Dict {
	d := Dict{"DeviceIdentifier": id, "Content": "Windows_NTFS", "VolumeName": "X"}
	if mount != "" {
		d["MountPoint"] = mount
	}
	return d
}

func TestMacImagemRealExFAT(t *testing.T) {
	f := exectest.New(t)
	f.On("/usr/sbin/diskutil info -plist /", exectest.Exit(0, string(fixture(t, "mac/info_root.xml"))))
	f.On("/usr/sbin/diskutil list -plist external", exectest.Exit(0, string(fixture(t, "mac/list_external_img.xml"))))
	f.On("/usr/sbin/diskutil info -plist disk4s1", exectest.Exit(0, withUUID(string(fixture(t, "mac/info_img_exfat.xml")))))
	// imagem de disco é recusada por padrão; só o teste (campo não exportado) liga a exceção para provar o resto da leitura
	vols, skipped := macVols(t, f, devOK)
	if len(vols) != 1 || len(skipped) != 0 || vols[0].Eligible || vols[0].Refusal != RefImage {
		t.Fatalf("imagem montada tem de ser recusada por padrão: vols=%+v skipped=%v", vols, skipped)
	}
	vols, skipped = ListVolumes(context.Background(), "darwin", Deps{Runner: f, DeviceNodeID: devOK, allowImages: true})
	if len(vols) != 1 || len(skipped) != 0 {
		t.Fatalf("vols=%+v skipped=%v", vols, skipped)
	}
	v := vols[0]
	if !v.Eligible || v.Mount != "/Volumes/TKTEST" || v.FS != "exfat" || !v.CaseFold || v.ReadOnly || v.Disk != "disk4" || v.Bus != "Disk Image" || v.Dev != 16777237 || v.Device != "/dev/disk4s1" {
		t.Errorf("v = %+v", v)
	}
	for _, c := range f.Calls() {
		if !c.ReadOnly || c.Elevate {
			t.Errorf("comando fora do contrato de leitura: %v", c)
		}
	}
}

func TestMacRecusas(t *testing.T) {
	apfsOnSystemDisk := Dict{"DeviceIdentifier": "disk6", "APFSPhysicalStores": []Dict{{"DeviceIdentifier": "disk0s2"}}, "APFSVolumes": []Dict{leaf("disk6s1", "/Volumes/Boot")}}
	cases := []struct {
		name string
		info Dict
		want Refusal
	}{
		{"externo comum", macInfo(nil), RefNone},
		{"interno", macInfo(Dict{"Internal": true}), RefInternal},
		{"Internal ausente", func() Dict { d := macInfo(nil); delete(d, "Internal"); return d }(), RefUnknown},
		{"não removível/externo", macInfo(Dict{"RemovableMediaOrExternalDevice": false}), RefUnknown},
		{"imagem do sistema", macInfo(Dict{"SystemImage": true}), RefSystem},
		{"mídia interna do SO", macInfo(Dict{"OSInternalMedia": true}), RefSystem},
		{"rede", macInfo(Dict{"DeviceNode": "//user@servidor/share"}), RefNetwork},
		{"mesmo disco físico do sistema", macInfo(Dict{"ParentWholeDisk": "disk0"}), RefSameDisk},
		{"ponto /", macInfo(Dict{"MountPoint": "/"}), RefSystem},
		{"sob /System", macInfo(Dict{"MountPoint": "/System/Volumes/Data"}), RefSystem},
		{"sem disco físico", func() Dict { d := macInfo(nil); delete(d, "ParentWholeDisk"); return d }(), RefUnknown},
	}
	for _, c := range cases {
		f := macRunner(t, sysRoot, macList(leaf("disk5s1", "/Volumes/SSD")), map[string]Dict{"disk5s1": c.info})
		vols, _ := macVols(t, f, devOK)
		if len(vols) != 1 {
			t.Errorf("%s: %d volumes", c.name, len(vols))
			continue
		}
		if c.want == RefNone && !vols[0].Eligible || c.want != RefNone && (vols[0].Eligible || vols[0].Refusal != c.want) {
			t.Errorf("%s: eligible=%v refusal=%q (%s), quer %q", c.name, vols[0].Eligible, vols[0].Refusal, vols[0].Detail, c.want)
		}
	}
	// APFS cujo contêiner está no disco do sistema (ex.: macOS inicializado de um SSD externo): recusado pelo contêiner
	f := macRunner(t, sysRoot, Dict{"AllDisksAndPartitions": []Dict{apfsOnSystemDisk}}, map[string]Dict{
		"disk6s1": macInfo(Dict{"DeviceIdentifier": "disk6s1", "DeviceNode": "/dev/disk6s1", "ParentWholeDisk": "disk6", "FilesystemType": "apfs", "MountPoint": "/Volumes/Boot"}),
	})
	if vols, _ := macVols(t, f, devOK); len(vols) != 1 || vols[0].Eligible || vols[0].Refusal != RefSameDisk {
		t.Errorf("APFS no disco do sistema: %+v", vols)
	}
}

func TestMacSomenteLeituraECaseFold(t *testing.T) {
	f := macRunner(t, sysRoot, macList(leaf("disk5s1", "/Volumes/N")), map[string]Dict{
		"disk5s1": macInfo(Dict{"FilesystemType": "ntfs", "FilesystemName": "NTFS", "WritableVolume": false}),
	})
	v, _ := macVols(t, f, devOK)
	if len(v) != 1 || !v[0].Eligible || !v[0].ReadOnly || v[0].FS != "ntfs" || !v[0].CaseFold {
		t.Errorf("NTFS = %+v", v)
	}
	f = macRunner(t, sysRoot, macList(leaf("disk5s1", "/Volumes/A")), map[string]Dict{
		"disk5s1": macInfo(Dict{"FilesystemType": "apfs", "FilesystemName": "Case-sensitive APFS"}),
	})
	v, _ = macVols(t, f, devOK)
	if len(v) != 1 || v[0].CaseFold {
		t.Errorf("APFS que distingue maiúsculas = %+v", v)
	}
}

func TestMacIdentidadeEMontagem(t *testing.T) {
	f := macRunner(t, sysRoot, macList(leaf("disk5s1", "/Volumes/SSD"), leaf("disk5s2", "")), map[string]Dict{"disk5s1": macInfo(nil)})
	vols, _ := macVols(t, f, func(string) (uint64, error) { return 0, errors.New("sem nó") })
	if len(vols) != 2 {
		t.Fatalf("vols = %+v", vols)
	}
	if vols[0].Eligible || vols[0].Refusal != RefIdentity {
		t.Errorf("sem st_rdev = %+v", vols[0])
	}
	if vols[1].Mounted || vols[1].Refusal != RefNotMounted || vols[1].Eligible {
		t.Errorf("não montado = %+v", vols[1])
	}
}

func TestMacSistemaIlegivelNaoDaCandidato(t *testing.T) {
	f := exectest.New(t)
	f.On("/usr/sbin/diskutil info -plist /", exectest.Exit(1, ""))
	vols, skipped := macVols(t, f, devOK)
	if len(vols) != 0 || len(skipped) != 1 {
		t.Errorf("vols=%v skipped=%v", vols, skipped)
	}
}

func TestMacIdentificadorMalicioso(t *testing.T) {
	f := macRunner(t, sysRoot, macList(leaf("disk5s1; rm -rf /", "/Volumes/X"), leaf("../disk5", "/Volumes/Y"), leaf("-plist", "/Volumes/Z")), nil)
	if vols, _ := macVols(t, f, devOK); len(vols) != 0 {
		t.Errorf("identificador inválido nunca vira argumento do diskutil: %+v", vols)
	}
}

// APFS externo (o caso mais comum no Mac): contêiner sintetizado, volume em APFSVolumes e a loja física no disco da imagem.
func TestMacAPFSReal(t *testing.T) {
	f := exectest.New(t)
	f.On("/usr/sbin/diskutil info -plist /", exectest.Exit(0, string(fixture(t, "mac/info_root.xml"))))
	f.On("/usr/sbin/diskutil list -plist external", exectest.Exit(0, string(fixture(t, "mac/list_external_apfs.xml"))))
	// o fixture real do APFS de imagem traz UUID nulo (só zeros): sem UUID não há identidade. Aqui ele ganha um UUID para o
	// resto do caminho ser provado; a imagem só entra com a exceção de teste.
	apfs := withUUID(string(fixture(t, "mac/info_apfs.xml")))
	f.On("/usr/sbin/diskutil info -plist disk7s1", exectest.Exit(0, apfs))
	if v, _ := macVols(t, f, devOK); len(v) != 1 || v[0].Eligible {
		t.Errorf("imagem/UUID nulo: %+v", v)
	}
	vols, _ := ListVolumes(context.Background(), "darwin", Deps{Runner: f, DeviceNodeID: devOK, allowImages: true})
	if len(vols) != 1 || !vols[0].Eligible || vols[0].FS != "apfs" || vols[0].Disk != "disk6" || vols[0].Mount != "/Volumes/TKAPFS" || !vols[0].CaseFold {
		t.Errorf("vols = %+v", vols)
	}
}

// O volume do sistema de verdade (fixture real do `diskutil info -plist /`) é sempre recusado, mesmo que apareça na lista.
func TestMacRaizRealNuncaCandidata(t *testing.T) {
	root, err := ParsePlist(fixture(t, "mac/info_root.xml"))
	if err != nil {
		t.Fatal(err)
	}
	v := macVolume(Deps{DeviceNodeID: devOK}, root, macPhysicalDisks(root, nil), nil)
	if v.Eligible || v.Refusal == RefNone {
		t.Errorf("o volume do sistema virou candidato: %+v", v)
	}
}

// withUUID troca o VolumeUUID nulo dos fixtures (anonimizados, só zeros) por um UUID de verdade: sem UUID não há identidade
// (item 2 da revisão), e o resto do caminho precisa ser provado.
func withUUID(plist string) string {
	return strings.Replace(plist, "<key>VolumeUUID</key>\n\t<string>00000000-0000-0000-0000-000000000000</string>", "<key>VolumeUUID</key>\n\t<string>7A7A7A7A-0000-4000-8000-000000000007</string>", 1)
}
