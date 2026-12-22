package lixeiras

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/PiluTech/toolkit/internal/textsafe"
)

// lsblkCols: só colunas de leitura. MOUNTPOINTS (util-linux >= 2.37) pode faltar em sistema velho: o fallback é MOUNTPOINT.
const lsblkCols = "NAME,PATH,MAJ:MIN,RM,RO,TYPE,TRAN,FSTYPE,LABEL,UUID,PARTTYPE,MOUNTPOINTS"

type flex bool

// UnmarshalJSON aceita o booleano (lsblk novo) e "0"/"1"/0/1 (lsblk velho).
func (f *flex) UnmarshalJSON(b []byte) error {
	switch strings.Trim(string(b), `"`) {
	case "1", "true":
		*f = true
	default:
		*f = false
	}
	return nil
}

type lsblkDev struct {
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	MajMin      string     `json:"maj:min"`
	RM          flex       `json:"rm"`
	RO          flex       `json:"ro"`
	Type        string     `json:"type"`
	Tran        string     `json:"tran"`
	FSType      string     `json:"fstype"`
	Label       string     `json:"label"`
	UUID        string     `json:"uuid"`
	PartType    string     `json:"parttype"`
	Mountpoints []*string  `json:"mountpoints"`
	Mountpoint  string     `json:"mountpoint"`
	Children    []lsblkDev `json:"children"`
}

func (d lsblkDev) mounts() []string {
	var out []string
	for _, m := range d.Mountpoints {
		if m != nil && *m != "" {
			out = append(out, *m)
		}
	}
	if len(out) == 0 && d.Mountpoint != "" {
		out = append(out, d.Mountpoint)
	}
	return out
}

// systemMounts são as pastas do sistema: o disco que tem "/" ou qualquer montagem dentro delas (/var/lib/x, /boot/efi...) é do
// sistema. A comparação é por prefixo de caminho inteiro (/var casa /var/lib, não /variado).
var systemMounts = []string{"/boot", "/usr", "/var", "/home", "/opt", "/etc", "/srv", "/snap"}

func isSystemMount(m string) bool {
	if m == "/" || m == "[SWAP]" {
		return true
	}
	for _, p := range systemMounts {
		if m == p || strings.HasPrefix(m, p+"/") {
			return true
		}
	}
	return false
}

func (d lsblkDev) holdsSystem() bool {
	for _, m := range d.mounts() {
		if isSystemMount(m) {
			return true
		}
	}
	for _, c := range d.Children {
		if c.holdsSystem() {
			return true
		}
	}
	return false
}

// holdsRoot: o disco tem a montagem "/" (sem ela não dá para saber qual é o disco do sistema).
func (d lsblkDev) holdsRoot() bool {
	for _, m := range d.mounts() {
		if m == "/" {
			return true
		}
	}
	for _, c := range d.Children {
		if c.holdsRoot() {
			return true
		}
	}
	return false
}

// serviceParts são os PARTTYPE de partições de serviço (GPT em GUID, MBR em hexadecimal): EFI, recovery do Windows, boot da
// Apple, reservada da Microsoft, BIOS boot e a EFI do MBR (0xef).
var serviceParts = map[string]bool{
	"c12a7328-f81f-11d2-ba4b-00a0c93ec93b": true, "de94bba4-06d1-4d40-a16a-bfd50179d6ac": true,
	"426f6f74-0000-11aa-aa11-00306543ecc1": true, "e3c9e316-0b5c-4db8-817d-f92df00215ae": true,
	"21686148-6449-6e6f-744e-656564454649": true, "0xef": true, "0x27": true,
}

// dataFS são os sistemas de arquivos de dados que o toolkit mostra quando não montados.
var dataFS = map[string]bool{"ntfs": true, "exfat": true, "vfat": true, "ext2": true, "ext3": true, "ext4": true, "btrfs": true, "xfs": true, "f2fs": true, "hfsplus": true, "hfs": true, "udf": true}

func listLinux(ctx context.Context, d Deps) ([]Volume, []string, error) {
	lsblk, err := d.Runner.LookPath("lsblk")
	if err != nil {
		return nil, nil, errors.New("lsblk não encontrado: não dá para listar os discos")
	}
	raw, err := d.run(ctx, lsblk, "-J", "-b", "-o", lsblkCols)
	if err != nil {
		return nil, nil, errors.New("lsblk: " + textsafe.Line(err.Error()))
	}
	var doc struct {
		Blockdevices []lsblkDev `json:"blockdevices"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, errors.New("lsblk: saída ilegível: " + textsafe.Line(err.Error()))
	}
	sysFound := false
	for _, b := range doc.Blockdevices {
		if b.holdsRoot() {
			sysFound = true
		}
	}
	mi, miErr := d.readFile("/proc/self/mountinfo")
	mounts := parseMountinfo(string(mi))

	var out []Volume
	var note []string
	for _, disk := range doc.Blockdevices {
		if disk.Type != "disk" {
			continue
		}
		usb := strings.EqualFold(disk.Tran, "usb")
		if !usb && !bool(disk.RM) {
			// Disco interno: não é candidato. Mas NVMe/SATA em gabinete USB4/Thunderbolt chega aqui com tran=nvme/sata e
			// RM=0, então o descarte é dito (o do próprio sistema não: é o esperado). Assim "nenhum SSD externo" nunca é falso.
			if !disk.holdsSystem() {
				note = append(note, fmt.Sprintf("disco %s (barramento %s, não removível) não é USB nem removível: não lido (se for um SSD externo em gabinete USB4/Thunderbolt, ele não foi examinado)", textsafe.Line(disk.Name), textsafe.Line(strings.ToLower(disk.Tran))))
			}
			continue
		}
		for _, leaf := range linuxLeaves(disk) {
			if leaf.FSType == "" || !dataFS[strings.ToLower(leaf.FSType)] {
				continue
			}
			v := Volume{Label: leaf.Label, FS: strings.ToLower(leaf.FSType), Device: leaf.Path, UUID: leaf.UUID, Disk: disk.Name, Bus: strings.ToUpper(disk.Tran), CaseFold: FoldFS(leaf.FSType)}
			ms := leaf.mounts()
			if len(ms) == 0 {
				v.refuse(RefNotMounted, "não está montado: o toolkit nunca monta nem lê um volume que o sistema não montou")
				out = append(out, v)
				continue
			}
			v.Mounted = true
			v.Mount = ms[0]
			maj, minor, ok := parseMajMin(leaf.MajMin)
			switch {
			case !sysFound:
				v.refuse(RefUnknown, "não deu para identificar o disco do sistema")
			case disk.holdsSystem():
				v.refuse(RefSameDisk, "está no mesmo disco físico que o sistema")
			case miErr != nil || len(mounts) == 0:
				v.refuse(RefUnknown, "não deu para ler /proc/self/mountinfo")
				v.queryFailed = true
			case serviceParts[strings.ToLower(strings.TrimSpace(leaf.PartType))]:
				v.refuse(RefPartition, "partição de serviço (EFI, Recovery ou reservada)")
			case !validUUID(leaf.UUID):
				v.refuse(RefIdentity, "o volume não tem UUID: sem ele não dá para provar que é o mesmo volume")
			case !ok:
				v.refuse(RefIdentity, "não deu para ler o dispositivo do volume")
			default:
				mt, found := mounts[mountKey{maj, minor}]
				if !found {
					v.refuse(RefUnknown, "o volume não aparece no mountinfo")
					break
				}
				if mt.root != "/" {
					v.refuse(RefIdentity, "é a montagem de uma subpasta (bind), não do volume inteiro")
					break
				}
				v.Mount = mt.point
				v.ReadOnly = mt.ro || bool(leaf.RO)
				v.Dev = makedev(maj, minor)
				v.Eligible = true
			}
			out = append(out, v)
		}
	}
	return out, note, nil
}

// linuxLeaves devolve o disco (se tiver sistema de arquivos direto) e todas as partições/filhos com sistema de arquivos.
func linuxLeaves(disk lsblkDev) []lsblkDev {
	var out []lsblkDev
	if disk.FSType != "" {
		out = append(out, disk)
	}
	var rec func(c []lsblkDev)
	rec = func(c []lsblkDev) {
		for _, x := range c {
			if x.FSType != "" {
				out = append(out, x)
			}
			rec(x.Children)
		}
	}
	rec(disk.Children)
	return out
}

type mountKey struct{ maj, min uint64 }
type mountInfo struct {
	point string
	root  string // campo "raiz" do mountinfo: "/" = o volume inteiro; outro = bind de subpasta
	ro    bool
}

// parseMountinfo lê /proc/self/mountinfo (campos: id pai maj:min raiz ponto opções [opcionais] - tipo origem opções-super).
// Com o mesmo dispositivo montado mais de uma vez fica o primeiro (o ponto de montagem mais antigo).
func parseMountinfo(s string) map[mountKey]mountInfo {
	out := map[mountKey]mountInfo{}
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		dash := -1
		for i, x := range f {
			if x == "-" {
				dash = i
				break
			}
		}
		if dash < 6 || dash+2 >= len(f) { // precisa de tipo e origem depois do traço
			continue
		}
		maj, minor, ok := parseMajMin(f[2])
		if !ok {
			continue
		}
		k := mountKey{maj, minor}
		if prev, dup := out[k]; dup && (prev.root == "/" || unescapeMount(f[3]) != "/") {
			continue // fica a primeira montagem da raiz do volume; um bind de subpasta nunca a substitui
		}
		ro := hasOpt(f[5], "ro")
		if dash+3 < len(f) {
			ro = ro || hasOpt(f[dash+3], "ro")
		}
		out[k] = mountInfo{point: unescapeMount(f[4]), root: unescapeMount(f[3]), ro: ro}
	}
	return out
}

func hasOpt(opts, want string) bool {
	for _, o := range strings.Split(opts, ",") {
		if o == want {
			return true
		}
	}
	return false
}

// unescapeMount desfaz os escapes octais do kernel (\040 = espaço, \011 = tab, \012 = nova linha, \134 = barra).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func parseMajMin(s string) (maj, minor uint64, ok bool) {
	a, b, found := strings.Cut(strings.TrimSpace(s), ":")
	if !found {
		return 0, 0, false
	}
	x, e1 := strconv.ParseUint(a, 10, 32)
	y, e2 := strconv.ParseUint(b, 10, 32)
	if e1 != nil || e2 != nil {
		return 0, 0, false
	}
	return x, y, true
}

// makedev é o dev_t do Linux (o mesmo st_dev que o stat devolve para a raiz montada).
func makedev(maj, minor uint64) uint64 {
	return (maj&0xfff)<<8 | (minor & 0xff) | (minor&^0xff)<<12 | (maj&^0xfff)<<32
}
