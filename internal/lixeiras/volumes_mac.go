package lixeiras

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/PiluTech/toolkit/internal/textsafe"
)

const diskutil = "/usr/sbin/diskutil"

// listMac lista os discos EXTERNOS pelo diskutil (`diskutil list -plist external`: inclui imagens de disco anexadas pelo
// usuário) e, de cada partição montada, lê `diskutil info -plist`. O disco do sistema vem de `diskutil info -plist /`: se
// isso falhar, nada é candidato (não dá para provar que o volume não é do sistema).
func listMac(ctx context.Context, d Deps) ([]Volume, []string, error) {
	rootRaw, err := d.run(ctx, diskutil, "info", "-plist", "/")
	if err != nil {
		return nil, nil, errors.New("não deu para identificar o disco do sistema (diskutil info /): " + textsafe.Line(err.Error()))
	}
	root, err := ParsePlist(rootRaw)
	if err != nil {
		return nil, nil, errors.New("diskutil info /: " + textsafe.Line(err.Error()))
	}
	sysDisks := macPhysicalDisks(root, nil)
	if len(sysDisks) == 0 {
		return nil, nil, errors.New("não deu para identificar o disco físico do sistema")
	}
	listRaw, err := d.run(ctx, diskutil, "list", "-plist", "external")
	if err != nil {
		return nil, nil, errors.New("diskutil list external: " + textsafe.Line(err.Error()))
	}
	list, err := ParsePlist(listRaw)
	if err != nil {
		return nil, nil, errors.New("diskutil list external: " + textsafe.Line(err.Error()))
	}
	var out []Volume
	var note []string
	for _, disk := range list.list("AllDisksAndPartitions") {
		for _, leaf := range macLeaves(disk) {
			id := leaf.str("DeviceIdentifier")
			if !validDiskID(id) {
				note = append(note, fmt.Sprintf("partição com identificador de disco inválido (%q): não lida", textsafe.Line(id)))
				continue
			}
			if leaf.str("MountPoint") == "" {
				if v, ok := macUnmounted(leaf); ok {
					out = append(out, v)
				}
				continue
			}
			infoRaw, err := d.run(ctx, diskutil, "info", "-plist", id)
			if err != nil {
				out = append(out, Volume{Device: "/dev/" + id, Mounted: true, Refusal: RefUnknown, queryFailed: true, Detail: "diskutil info falhou: " + textsafe.Line(err.Error())})
				continue
			}
			info, err := ParsePlist(infoRaw)
			if err != nil {
				out = append(out, Volume{Device: "/dev/" + id, Mounted: true, Refusal: RefUnknown, queryFailed: true, Detail: "diskutil info ilegível: " + textsafe.Line(err.Error())})
				continue
			}
			vol := macVolume(d, info, sysDisks, disk)
			if vol.Eligible && isServiceContent(leaf.str("Content")) {
				vol.refuse(RefPartition, "partição de serviço (EFI, Recovery ou reservada)")
			}
			out = append(out, vol)
		}
	}
	return out, note, nil
}

// macLeaves devolve as partições comuns e os volumes APFS de um disco da lista.
func macLeaves(disk Dict) []Dict {
	return append(disk.list("Partitions"), disk.list("APFSVolumes")...)
}

// validDiskID aceita só `disk<N>[s<N>...]`: o identificador vai para a linha de comando do diskutil.
func validDiskID(s string) bool {
	if !strings.HasPrefix(s, "disk") || len(s) < 5 || len(s) > 24 {
		return false
	}
	for _, r := range s[4:] {
		if (r < '0' || r > '9') && r != 's' {
			return false
		}
	}
	return s[4] >= '0' && s[4] <= '9'
}

// macUnmounted descreve uma partição de dados que existe mas não está montada (nada é montado pelo toolkit).
func macUnmounted(leaf Dict) (Volume, bool) {
	content := leaf.str("Content")
	switch content {
	case "EFI", "Apple_APFS", "Apple_Boot", "Microsoft Reserved", "Apple_APFS_ISC", "Apple_APFS_Recovery", "Apple_APFS_Container", "FDisk_partition_scheme", "GUID_partition_scheme":
		return Volume{}, false
	}
	v := Volume{Label: leaf.str("VolumeName"), Device: "/dev/" + leaf.str("DeviceIdentifier"), UUID: leaf.str("VolumeUUID"), Mounted: false, FS: macContentFS(content)}
	v.refuse(RefNotMounted, "não está montado: o toolkit nunca monta nem lê um volume que o sistema não montou")
	return v, true
}

func macContentFS(content string) string {
	switch content {
	case "Windows_NTFS":
		return "ntfs/exfat"
	case "Windows_FAT_32", "DOS_FAT_32":
		return "fat32"
	case "Apple_HFS":
		return "hfs"
	}
	return ""
}

// macPhysicalDisks devolve o(s) disco(s) físico(s) por trás de um volume: o das lojas físicas do APFS, ou o ParentWholeDisk.
func macPhysicalDisks(info Dict, container Dict) map[string]bool {
	out := map[string]bool{}
	for _, src := range []Dict{info, container} {
		if src == nil {
			continue
		}
		for _, s := range src.list("APFSPhysicalStores") {
			if id := firstNonEmpty(s.str("APFSPhysicalStore"), s.str("DeviceIdentifier")); id != "" {
				out[wholeDisk(id)] = true
			}
		}
	}
	if len(out) == 0 {
		if p := info.str("ParentWholeDisk"); p != "" {
			out[wholeDisk(p)] = true
		}
	}
	return out
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// wholeDisk reduz disk3s2 a disk3.
func wholeDisk(id string) string {
	i := strings.IndexByte(id[4:], 's')
	if i < 0 {
		return id
	}
	return id[:4+i]
}

func macVolume(d Deps, info Dict, sysDisks map[string]bool, container Dict) Volume {
	node := info.str("DeviceNode")
	disks := macPhysicalDisks(info, container)
	v := Volume{
		Mount: info.str("MountPoint"), Label: info.str("VolumeName"), FS: strings.ToLower(info.str("FilesystemType")),
		Device: node, UUID: info.str("VolumeUUID"), Bus: info.str("BusProtocol"), Mounted: info.str("MountPoint") != "",
	}
	for k := range disks {
		if v.Disk == "" || k < v.Disk {
			v.Disk = k
		}
	}
	name := info.str("FilesystemName")
	v.CaseFold = FoldFS(v.FS) && !strings.Contains(strings.ToLower(name), "case-sensitive")
	if w, ok := info.boolean("WritableVolume"); ok {
		v.ReadOnly = !w
	} else if w, ok := info.boolean("Writable"); ok {
		v.ReadOnly = !w
	}

	switch {
	case isTrue(info, "SystemImage") || isTrue(info, "OSInternalMedia"):
		v.refuse(RefSystem, "faz parte do sistema")
	case v.Mount == "/" || strings.HasPrefix(v.Mount, "/System/") || strings.HasPrefix(v.Mount, "/private/var/vm"):
		v.refuse(RefSystem, "é o volume do sistema")
	case len(disks) == 0:
		v.refuse(RefUnknown, "não deu para identificar o disco físico")
	case intersects(disks, sysDisks):
		v.refuse(RefSameDisk, "está no mesmo disco físico que o sistema")
	case !strings.HasPrefix(node, "/dev/"):
		v.refuse(RefNetwork, "não é um dispositivo local")
	case isTrue(info, "Internal"):
		v.refuse(RefInternal, "disco interno")
	case isServiceContent(info.str("Content")):
		v.refuse(RefPartition, "partição de serviço (EFI, Recovery ou reservada)")
	case isDiskImage(info, v.Bus) && !d.allowImages:
		v.refuse(RefImage, "imagem de disco montada (.dmg, disco de simulador...): não é um disco externo de verdade")
	default:
		internal, hasInternal := info.boolean("Internal")
		ext, hasExt := info.boolean("RemovableMediaOrExternalDevice")
		if !hasInternal || internal || !hasExt || !ext {
			v.refuse(RefUnknown, "não deu para provar que o disco é externo")
			break
		}
		if !validUUID(v.UUID) {
			v.refuse(RefIdentity, "o volume não tem UUID: sem ele não dá para provar que é o mesmo volume")
			break
		}
		id, err := d.deviceNodeID(node)
		if err != nil || id == 0 {
			v.refuse(RefIdentity, "não deu para ler o dispositivo do volume")
			break
		}
		v.Dev = id
		v.Eligible = true
	}
	return v
}

// isDiskImage: imagem de disco anexada (.dmg, runtime do simulador do iOS...): aparece como "externa" para o diskutil mas
// não é um disco físico que o usuário possa ter ligado. Recusada por padrão.
func isDiskImage(info Dict, bus string) bool {
	return strings.EqualFold(strings.TrimSpace(bus), "Disk Image") || strings.EqualFold(info.str("VirtualOrPhysical"), "Virtual")
}

// serviceContent são os tipos de partição que nunca guardam dados do usuário (EFI, boot, recovery, reservada).
var serviceContent = map[string]bool{
	"efi": true, "apple_boot": true, "apple_apfs_recovery": true, "apple_apfs_isc": true, "apple_recovery": true, "microsoft reserved": true,
	"c12a7328-f81f-11d2-ba4b-00a0c93ec93b": true, "de94bba4-06d1-4d40-a16a-bfd50179d6ac": true,
	"426f6f74-0000-11aa-aa11-00306543ecc1": true, "e3c9e316-0b5c-4db8-817d-f92df00215ae": true,
}

func isServiceContent(c string) bool { return serviceContent[strings.ToLower(strings.TrimSpace(c))] }

func isTrue(d Dict, k string) bool { v, _ := d.boolean(k); return v }

func intersects(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

func (d Deps) deviceNodeID(path string) (uint64, error) {
	if d.DeviceNodeID != nil {
		return d.DeviceNodeID(path)
	}
	return statRdev(path)
}

// validUUID: não vazio e não só zeros (o UUID nulo que alguns volumes devolvem não identifica nada).
func validUUID(u string) bool { return strings.Trim(strings.TrimSpace(u), "0-") != "" }
