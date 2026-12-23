//go:build darwin

package lixeiras

import (
	"context"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	toolexec "github.com/PiluTech/toolkit/internal/exec"
)

// Teste REAL em volume virtual: cria uma imagem exFAT/FAT32, anexa SEM navegador (-nobrowse) num ponto de montagem
// temporário, planta as pastas da lista e confere a listagem de verdade (diskutil real). O disco é desanexado no fim, SÓ o
// da imagem criada aqui. NUNCA toca em disco real da máquina. Ligado por TOOLKIT_REAL_VOLUME_TEST=1 (docs/lixeiras.md):
// rode pelo ~/.maestri-local/build-slot.sh e FORA do sandbox do agente (o hdiutil precisa).

func attachImage(t *testing.T, size, fs string) (mount string) {
	t.Helper()
	dir := t.TempDir()
	img := filepath.Join(dir, "tk.dmg")
	if out, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "create", "-size", size, "-fs", fs, "-volname", "TKTEST", img).CombinedOutput(); err != nil {
		t.Fatalf("hdiutil create falhou (rode FORA do sandbox do agente): %v: %s", err, out)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	mount = filepath.Join(resolved, "mnt")
	if err := os.Mkdir(mount, 0o755); err != nil {
		t.Fatal(err)
	}
	// o desanexar é registrado ANTES de ler a saída do attach: se o plist vier ilegível o teste falha, mas a imagem criada aqui
	// não fica anexada. Sem o disco inteiro ainda, desanexa pelo ponto de montagem (que é desta imagem).
	var whole string
	t.Cleanup(func() {
		target := whole
		if target == "" {
			target = mount
		}
		// só o disco desta imagem; -force porque o teste pode ter deixado arquivo aberto
		if o, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "detach", "-force", target).CombinedOutput(); err != nil && !strings.Contains(string(o), "No such file") {
			t.Errorf("não consegui desanexar %s: %v %s", target, err, o)
		}
	})
	out, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "attach", "-nobrowse", "-plist", "-mountpoint", mount, img).Output()
	if err != nil {
		t.Fatalf("hdiutil attach falhou: %v", err)
	}
	whole = wholeDiskFromAttach(t, out)
	return mount
}

// wholeDiskFromAttach acha o /dev/diskN inteiro (sem sN) na saída plist do attach.
func wholeDiskFromAttach(t *testing.T, plist []byte) string {
	t.Helper()
	d, err := ParsePlist(plist)
	if err != nil {
		// o attach imprime avisos antes do plist em alguns casos
		if i := strings.Index(string(plist), "<?xml"); i >= 0 {
			d, err = ParsePlist(plist[i:])
		}
		if err != nil {
			t.Fatalf("plist do attach: %v", err)
		}
	}
	_ = xml.Header
	for _, e := range d.list("system-entities") {
		dev := e.str("dev-entry")
		if strings.HasPrefix(dev, "/dev/disk") && !strings.Contains(dev[len("/dev/disk"):], "s") {
			return dev
		}
	}
	t.Fatalf("sem disco inteiro no attach: %v", d)
	return ""
}

func TestVolumeVirtualReal(t *testing.T) {
	if os.Getenv("TOOLKIT_REAL_VOLUME_TEST") != "1" {
		t.Skip("defina TOOLKIT_REAL_VOLUME_TEST=1 (ver docs/lixeiras.md)")
	}
	for _, c := range []struct{ name, size, fs string }{{"exfat", "16m", "ExFAT"}, {"fat32", "64m", "MS-DOS FAT32"}, {"apfs", "64m", "APFS"}, {"hfsplus", "16m", "HFS+"}} {
		t.Run(c.name, func(t *testing.T) {
			mount := attachImage(t, c.size, c.fs)
			for p, n := range map[string]int{
				"$RECYCLE.BIN/S-1-5-21-1/$I0001": 10, "$RECYCLE.BIN/S-1-5-21-1/$R0001": 1000, ".Trashes/501/a.txt": 5,
				".Trash-1000/files/b": 7, "._x": 4096, "System Volume Information/c": 3, "Fotos/a.jpg": 99999,
			} {
				full := filepath.Join(mount, filepath.FromSlash(p))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, make([]byte, n), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			// a imagem de disco é recusada em produção (RefImage); só o teste, por este campo não exportado, liga a exceção para provar
			// a leitura num volume virtual. Nenhuma flag nem variável de ambiente do binário faz isso.
			deps := Deps{Runner: toolexec.OSRunner{}, allowImages: true}
			if all, _ := ListVolumes(ctx, "darwin", Deps{Runner: toolexec.OSRunner{}}); func() bool {
				for _, v := range all {
					if v.Mount == mount {
						return v.Eligible || v.Refusal != RefImage
					}
				}
				return true
			}() {
				t.Errorf("a imagem montada em %s tinha de ser recusada por padrão (RefImage)", mount)
			}

			// o volume do sistema nunca é candidato, nem pedindo pelo caminho
			if r := Collect(ctx, "darwin", deps, "/", Limits{}); len(r.Volumes) != 0 {
				t.Fatalf("o volume do sistema não pode ser listado como candidato: %+v", r.Volumes)
			}
			all, _ := ListVolumes(ctx, "darwin", deps)
			for _, v := range all {
				if v.Mount == "/" && v.Eligible {
					t.Errorf("/ eligível: %+v", v)
				}
			}

			r := Collect(ctx, "darwin", deps, mount, Limits{})
			if len(r.Volumes) != 1 || len(r.Skipped) != 0 {
				t.Fatalf("report = %+v", r)
			}
			vr := r.Volumes[0]
			if !vr.Volume.Eligible || vr.Volume.Mount != mount || vr.Volume.Bus != "Disk Image" || !vr.Volume.CaseFold || vr.Volume.ReadOnly || vr.Err != "" {
				t.Fatalf("volume = %+v err=%q", vr.Volume, vr.Err)
			}
			// O macOS cria arquivos `._*` (AppleDouble) ao lado do que se grava em FAT/exFAT: por isso a conta esperada vem de uma
			// caminhada INDEPENDENTE (filepath.WalkDir do teste), não de números fixos.
			got := map[string]Entry{}
			for _, e := range vr.Entries {
				got[e.Raw] = e
			}
			for _, name := range []string{"$RECYCLE.BIN", ".Trashes", ".Trash-1000", "System Volume Information"} {
				e, ok := got[name]
				dir := name
				if e.Sub != "" { // pasta compartilhada: o item é o que há dentro da pasta do dono
					dir = e.Sub
				}
				items, bytes := oracle(t, filepath.Join(mount, filepath.FromSlash(dir)))
				if !ok || e.Items != items || e.Bytes != bytes || e.State != StateOK {
					t.Errorf("%s = %+v (o WalkDir do teste contou %d itens e %d bytes)", name, e, items, bytes)
				}
				if items < 1 {
					t.Errorf("%s: o teste plantou mais que isso (%d)", name, items)
				}
			}
			if e, ok := got["._x"]; !ok || e.Kind != "arquivo" || e.Bytes != 4096 || e.DefaultMarked {
				t.Errorf("._x = %+v", e)
			}
			if e := got["System Volume Information"]; e.Deletable || e.Category != CatShowOnly {
				t.Errorf("System Volume Information nunca é apagável: %+v", e)
			}
			if got["$RECYCLE.BIN"].Origin != OriginWindows || !got["$RECYCLE.BIN"].Deletable || got["$RECYCLE.BIN"].DefaultMarked || !got["$RECYCLE.BIN"].Explicit {
				t.Errorf("$RECYCLE.BIN = %+v", got["$RECYCLE.BIN"])
			}
			if _, ok := got["Fotos"]; ok {
				t.Error("Fotos não é da lista fechada")
			}
			// somente leitura: tudo o que plantamos continua lá
			for _, p := range []string{"$RECYCLE.BIN/S-1-5-21-1/$R0001", ".Trashes/501/a.txt", "Fotos/a.jpg"} {
				if _, err := os.Stat(filepath.Join(mount, filepath.FromSlash(p))); err != nil {
					t.Errorf("a listagem alterou o volume: %v", err)
				}
			}
		})
	}
}

// oracle conta, por fora do pacote, os itens (tudo menos a pasta raiz) e os bytes de arquivos comuns sob dir.
func oracle(t *testing.T, dir string) (items int, bytes int64) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		items++
		if d.Type().IsRegular() {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			bytes += fi.Size()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return items, bytes
}
