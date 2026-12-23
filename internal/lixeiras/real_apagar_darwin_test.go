//go:build darwin

package lixeiras

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	toolexec "github.com/PiluTech/toolkit/internal/exec"
)

// Apagar de verdade, SÓ em imagens de disco que o próprio teste cria e desanexa (docs/lixeiras.md): exFAT, FAT32, APFS e HFS+.
// Ligado por TOOLKIT_REAL_VOLUME_TEST=1, FORA do sandbox e pelo build-slot. Arquivos-sentinela FORA da lixeira, alvo de link
// fora do volume e um segundo volume no mesmo ponto: depois de apagar, as sentinelas ficam byte a byte iguais.

type attached struct {
	mount string
	whole string
	done  bool
	t     *testing.T
}

func (a *attached) detach() {
	if a.done {
		return
	}
	a.done = true
	if o, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "detach", "-force", a.whole).CombinedOutput(); err != nil && !strings.Contains(string(o), "No such file") {
		a.t.Errorf("não consegui desanexar %s: %v %s", a.whole, err, o)
	}
}

// attachAt cria e anexa uma imagem em mount (pasta que o teste já criou). O desanexar é registrado antes de ler o attach.
func attachAt(t *testing.T, dir, name, size, fs, mount string) *attached {
	t.Helper()
	img := filepath.Join(dir, name+".dmg")
	if out, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "create", "-size", size, "-fs", fs, "-volname", "TKTEST", img).CombinedOutput(); err != nil {
		t.Fatalf("hdiutil create falhou (rode FORA do sandbox do agente): %v: %s", err, out)
	}
	a := &attached{mount: mount, t: t}
	t.Cleanup(func() {
		if a.whole == "" {
			if o, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "detach", "-force", mount).CombinedOutput(); err != nil && !strings.Contains(string(o), "No such file") && !strings.Contains(string(o), "not currently mounted") {
				t.Errorf("detach %s: %v %s", mount, err, o)
			}
			return
		}
		a.detach()
	})
	out, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "attach", "-nobrowse", "-plist", "-mountpoint", mount, img).Output()
	if err != nil {
		t.Fatalf("hdiutil attach falhou: %v", err)
	}
	a.whole = wholeDiskFromAttach(t, out)
	return a
}

func realDeps() Deps { return Deps{Runner: toolexec.OSRunner{}, allowImages: true} }

func volumeAt(t *testing.T, mount string) Volume {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	vols, _ := ListVolumes(ctx, "darwin", realDeps())
	for _, v := range vols {
		if v.Mount == mount {
			if !v.Eligible {
				t.Fatalf("volume de teste não elegível: %+v", v)
			}
			return v
		}
	}
	t.Fatalf("volume %s não listado", mount)
	return Volume{}
}

func writeAll(t *testing.T, mount string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(mount, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func digest(b []byte) [32]byte { return sha256.Sum256(b) }

func checkFiles(t *testing.T, mount string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		got, err := os.ReadFile(filepath.Join(mount, filepath.FromSlash(p)))
		if err != nil || digest(got) != digest([]byte(c)) || !bytes.Equal(got, []byte(c)) {
			t.Errorf("sentinela %s mudou: %v", p, err)
		}
	}
}

func TestApagarVolumeVirtualReal(t *testing.T) {
	if os.Getenv("TOOLKIT_REAL_VOLUME_TEST") != "1" {
		t.Skip("defina TOOLKIT_REAL_VOLUME_TEST=1 (ver docs/lixeiras.md)")
	}
	for _, c := range []struct {
		name, size, fs string
		symlinks, mode bool // o sistema de arquivos guarda link / modo 1333
	}{{"exfat", "16m", "ExFAT", false, false}, {"fat32", "64m", "MS-DOS FAT32", false, false}, {"apfs", "64m", "APFS", true, true}, {"hfsplus", "16m", "HFS+", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			mount := filepath.Join(dir, "mnt")
			if err := os.Mkdir(mount, 0o755); err != nil {
				t.Fatal(err)
			}
			a := attachAt(t, dir, "a", c.size, c.fs, mount)
			outside := filepath.Join(dir, "fora-do-volume")
			sentinels := map[string]string{"Fotos/a.jpg": "foto-a", "Fotos/sub/b.jpg": "foto-b", "leia-me.txt": "oi", "keep/x": "x"}
			trash := map[string]string{
				"$RECYCLE.BIN/S-1-5-21-1/$I0001": "i", "$RECYCLE.BIN/S-1-5-21-1/$R0001": "rrrr", ".Trash-1000/files/b": "bb",
				"$RECYCLE.BIN/S-1-5-21-1/pasta/fundo/c": "cc",
			}
			writeAll(t, mount, sentinels)
			writeAll(t, mount, trash)
			if err := os.MkdirAll(outside, 0o755); err != nil {
				t.Fatal(err)
			}
			outFiles := map[string]string{"alvo.txt": "fora"}
			writeAll(t, outside, outFiles)
			if c.symlinks {
				for name, target := range map[string]string{"l-fora": outside, "l-dentro": filepath.Join(mount, "Fotos"), "l-rel": "../../Fotos"} {
					if err := os.Symlink(target, filepath.Join(mount, "$RECYCLE.BIN", "S-1-5-21-1", name)); err != nil {
						t.Fatalf("symlink: %v", err)
					}
				}
			}
			if c.mode {
				uid := strconv.Itoa(os.Getuid())
				other := strconv.Itoa(os.Getuid() + 7)
				writeAll(t, mount, map[string]string{".Trashes/" + uid + "/t.txt": "tt", ".Trashes/" + uid + "/d/u.txt": "uu", ".Trashes/" + other + "/de-outro.txt": "dd"})
				if err := os.Chmod(filepath.Join(mount, ".Trashes", other), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(mount, ".Trashes"), 0o1333); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(filepath.Join(mount, ".Trashes"), 0o700) })
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			v := volumeAt(t, mount)
			// no macOS só a .Trashes/<uid> é da conta atual: sem escolha, $RECYCLE.BIN e .Trash-1000 não entram
			own := 0
			if c.mode {
				own = 1
			}
			def, err := Prepare(ctx, "darwin", realDeps(), v, Limits{}, nil, nil)
			if err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			if len(def.Items()) != own {
				t.Fatalf("plano sem escolha = %+v", def.Items())
			}
			def.Close()
			chosen := map[string]bool{}
			for _, vr := range Collect(ctx, "darwin", realDeps(), mount, Limits{}).Volumes {
				for _, e := range vr.Entries {
					if e.Explicit {
						chosen[EntryKey(e)] = true
					}
				}
			}
			p, err := Prepare(ctx, "darwin", realDeps(), v, Limits{}, nil, chosen)
			if err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			defer p.Close()
			if len(p.Items()) != 2+own {
				t.Fatalf("plano = %+v", p.Items())
			}
			res := p.Execute(ctx)
			if !res.OK() {
				t.Fatalf("res = %+v", res)
			}
			for _, gone := range []string{"$RECYCLE.BIN", ".Trash-1000"} {
				if _, err := os.Lstat(filepath.Join(mount, gone)); err == nil {
					t.Errorf("%s não saiu", gone)
				}
			}
			if c.mode {
				uid := strconv.Itoa(os.Getuid())
				_ = os.Chmod(filepath.Join(mount, ".Trashes"), 0o700)
				if _, err := os.Lstat(filepath.Join(mount, ".Trashes", uid)); err != nil {
					t.Errorf(".Trashes/<uid> tinha de ficar: %v", err)
				}
				if _, err := os.Lstat(filepath.Join(mount, ".Trashes", uid, "t.txt")); err == nil {
					t.Error("o conteúdo de .Trashes/<uid> não saiu")
				}
				checkFiles(t, mount, map[string]string{".Trashes/" + strconv.Itoa(os.Getuid()+7) + "/de-outro.txt": "dd"})
			}
			checkFiles(t, mount, sentinels)
			checkFiles(t, outside, outFiles)
			if !res.Measured {
				t.Errorf("espaço livre não medido: %+v", res)
			}

			// um SEGUNDO volume no mesmo ponto de montagem entre o plano e o apagar: nada dele pode sair
			writeAll(t, mount, trash)
			p2, err := Prepare(ctx, "darwin", realDeps(), volumeAt(t, mount), Limits{}, nil, chosen)
			if err != nil {
				t.Fatalf("Prepare 2: %v", err)
			}
			defer p2.Close()
			a.detach()
			b := attachAt(t, dir, "b", c.size, c.fs, mount)
			_ = b
			writeAll(t, mount, sentinels)
			writeAll(t, mount, trash)
			res2 := p2.Execute(ctx)
			if res2.OK() || res2.RemovedItems != 0 {
				t.Fatalf("o volume trocado no mesmo ponto não pode ser tocado: %+v", res2)
			}
			checkFiles(t, mount, sentinels)
			checkFiles(t, mount, trash)
		})
	}
}
