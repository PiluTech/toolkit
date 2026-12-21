package lixeiras

import (
	"context"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/exec/exectest"
)

// Fixtures SINTÉTICAS do util-linux (lsblk -J) e do kernel (/proc/self/mountinfo). A VERIFICAR com saídas reais (docs/lixeiras.md).
const lsblkSys = `{"blockdevices":[
 {"name":"nvme0n1","path":"/dev/nvme0n1","maj:min":"259:0","rm":false,"ro":false,"type":"disk","tran":"nvme","fstype":null,"label":null,"uuid":null,"mountpoints":[null],"children":[
   {"name":"nvme0n1p1","path":"/dev/nvme0n1p1","maj:min":"259:1","rm":false,"ro":false,"type":"part","tran":null,"fstype":"vfat","label":"EFI","uuid":"AAAA-0001","mountpoints":["/boot/efi"]},
   {"name":"nvme0n1p2","path":"/dev/nvme0n1p2","maj:min":"259:2","rm":false,"ro":false,"type":"part","tran":null,"fstype":"ext4","label":null,"uuid":"u-sys","mountpoints":["/"]}]},
 {"name":"sdb","path":"/dev/sdb","maj:min":"8:16","rm":true,"ro":false,"type":"disk","tran":"usb","fstype":null,"label":null,"uuid":null,"mountpoints":[null],"children":[
   {"name":"sdb1","path":"/dev/sdb1","maj:min":"8:17","rm":true,"ro":false,"type":"part","tran":null,"fstype":"ntfs","label":"DISCO EXT","uuid":"1A2B3C4D5E6F7A8B","mountpoints":["/media/user/DISCO EXT"]},
   {"name":"sdb2","path":"/dev/sdb2","maj:min":"8:18","rm":true,"ro":false,"type":"part","tran":null,"fstype":"exfat","label":"CARTAO","uuid":"AB12-CD34","mountpoints":[null]},
   {"name":"sdb3","path":"/dev/sdb3","maj:min":"8:19","rm":true,"ro":false,"type":"part","tran":null,"fstype":"crypto_LUKS","label":null,"uuid":"u-luks","mountpoints":[null]}]},
 {"name":"loop0","path":"/dev/loop0","maj:min":"7:0","rm":false,"ro":true,"type":"loop","tran":null,"fstype":"squashfs","label":null,"uuid":null,"mountpoints":["/snap/core/1"]}
]}`

const mountinfoSys = `22 1 259:2 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p2 rw,errors=remount-ro
23 22 259:1 / /boot/efi rw,relatime shared:2 - vfat /dev/nvme0n1p1 rw,fmask=0077
40 22 8:17 / /media/user/DISCO\040EXT rw,nosuid,nodev,relatime shared:9 - fuseblk /dev/sdb1 rw,user_id=0,allow_other
41 22 7:0 / /snap/core/1 ro,nodev,relatime - squashfs /dev/loop0 ro
`

func linRunner(t *testing.T, lsblk string) *exectest.FakeRunner {
	t.Helper()
	f := exectest.New(t).WithPath("lsblk", "/usr/bin/lsblk")
	f.On("/usr/bin/lsblk -J -b -o "+lsblkCols, exectest.Exit(0, lsblk))
	return f
}

func linVols(f *exectest.FakeRunner, mountinfo string, miErr error) ([]Volume, []string) {
	return ListVolumes(context.Background(), "linux", Deps{Runner: f, ReadFile: func(p string) ([]byte, error) {
		if p != "/proc/self/mountinfo" {
			return nil, miErr
		}
		return []byte(mountinfo), miErr
	}})
}

func TestLinuxListaSoExternosEMarcaIdentidade(t *testing.T) {
	vols, skipped := linVols(linRunner(t, lsblkSys), mountinfoSys, nil)
	if len(skipped) != 0 || len(vols) != 2 {
		t.Fatalf("vols=%+v skipped=%v", vols, skipped)
	}
	n := vols[0]
	if !n.Eligible || n.Mount != "/media/user/DISCO EXT" || n.FS != "ntfs" || !n.CaseFold || n.ReadOnly || n.Disk != "sdb" || n.Bus != "USB" || n.Dev != makedev(8, 17) || n.Device != "/dev/sdb1" || n.Label != "DISCO EXT" {
		t.Errorf("ntfs = %+v", n)
	}
	if u := vols[1]; u.Mounted || u.Eligible || u.Refusal != RefNotMounted || u.FS != "exfat" {
		t.Errorf("exfat sem montar = %+v", u)
	}
}

func TestLinuxMakedev(t *testing.T) {
	// valores do glibc: makedev(8,17) = 0x811, makedev(259,1) = 0x10301 (major 259 = 0x103), makedev(8,300) = 0x10082c
	if makedev(8, 17) != 0x811 || makedev(259, 1) != 0x10301 || makedev(8, 300) != 0x10082c {
		t.Errorf("makedev = %#x %#x %#x", makedev(8, 17), makedev(259, 1), makedev(8, 300))
	}
}

func TestLinuxSomenteLeituraPeloMountinfo(t *testing.T) {
	mi := strings.Replace(mountinfoSys, "rw,nosuid,nodev,relatime shared:9 - fuseblk /dev/sdb1 rw", "ro,nosuid,nodev,relatime shared:9 - fuseblk /dev/sdb1 ro", 1)
	vols, _ := linVols(linRunner(t, lsblkSys), mi, nil)
	if len(vols) == 0 || !vols[0].ReadOnly || !vols[0].Eligible {
		t.Errorf("ro = %+v", vols)
	}
}

// Sistema iniciado do próprio pendrive: o disco do sistema é o USB, então nada é candidato.
func TestLinuxSistemaNoUSBRecusaTudo(t *testing.T) {
	js := strings.Replace(lsblkSys, `"mountpoints":["/media/user/DISCO EXT"]`, `"mountpoints":["/"]`, 1)
	vols, _ := linVols(linRunner(t, js), mountinfoSys, nil)
	if len(vols) != 2 {
		t.Fatalf("vols = %+v", vols)
	}
	for _, v := range vols {
		if v.Eligible {
			t.Errorf("%s não pode ser candidato: %+v", v.Device, v)
		}
	}
	if vols[0].Refusal != RefSameDisk {
		t.Errorf("refusal = %q", vols[0].Refusal)
	}
}

func TestLinuxSemDiscoDoSistemaRecusaTudo(t *testing.T) {
	js := strings.Replace(strings.Replace(lsblkSys, `"/boot/efi"`, `"/mnt/x"`, 1), `["/"]`, `["/mnt/y"]`, 1)
	vols, _ := linVols(linRunner(t, js), mountinfoSys, nil)
	for _, v := range vols {
		if v.Eligible {
			t.Errorf("sem saber o disco do sistema nada é candidato: %+v", v)
		}
	}
}

func TestLinuxMountinfoAusenteRecusa(t *testing.T) {
	vols, _ := linVols(linRunner(t, lsblkSys), "", context.DeadlineExceeded)
	for _, v := range vols {
		if v.Eligible {
			t.Errorf("sem mountinfo não dá para provar: %+v", v)
		}
	}
}

func TestLinuxLsblkAusenteOuIlegivel(t *testing.T) {
	f := exectest.New(t)
	vols, skipped := linVols(f, "", nil)
	if len(vols) != 0 || len(skipped) != 1 {
		t.Errorf("vols=%v skipped=%v", vols, skipped)
	}
	vols, skipped = linVols(linRunner(t, `{"blockdevices": [`), "", nil)
	if len(vols) != 0 || len(skipped) != 1 {
		t.Errorf("vols=%v skipped=%v", vols, skipped)
	}
}

// lsblk antigo imprime rm/ro como "0"/"1" e só tem MOUNTPOINT.
func TestLinuxLsblkAntigo(t *testing.T) {
	js := `{"blockdevices":[
 {"name":"sda","path":"/dev/sda","maj:min":"8:0","rm":"0","ro":"0","type":"disk","tran":"sata","fstype":null,"mountpoint":null,"children":[
   {"name":"sda1","path":"/dev/sda1","maj:min":"8:1","rm":"0","ro":"0","type":"part","fstype":"ext4","mountpoint":"/"}]},
 {"name":"sdb","path":"/dev/sdb","maj:min":"8:16","rm":"1","ro":"0","type":"disk","tran":null,"fstype":null,"mountpoint":null,"children":[
   {"name":"sdb1","path":"/dev/sdb1","maj:min":"8:17","rm":"1","ro":"0","type":"part","fstype":"vfat","label":"PEN","uuid":"AB12-CD34","mountpoint":"/mnt/pen"}]}]}`
	mi := "22 1 8:1 / / rw - ext4 /dev/sda1 rw\n40 22 8:17 / /mnt/pen rw - vfat /dev/sdb1 rw\n"
	vols, _ := linVols(linRunner(t, js), mi, nil)
	if len(vols) != 1 || !vols[0].Eligible || vols[0].Mount != "/mnt/pen" || vols[0].FS != "vfat" {
		t.Errorf("vols = %+v", vols)
	}
}

func TestUnescapeMount(t *testing.T) {
	for in, want := range map[string]string{`/a\040b`: "/a b", `/x\134y`: `/x\y`, `/n\012m`: "/n\nm", `/ok`: "/ok", `/curto\04`: `/curto\04`, `\`: `\`} {
		if got := unescapeMount(in); got != want {
			t.Errorf("unescape(%q) = %q, quer %q", in, got, want)
		}
	}
}
