package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/exec/exectest"
	"github.com/PiluTech/toolkit/internal/lixeiras"
)

// lixReport é uma leitura SINTÉTICA: dois volumes (um candidato com nome malicioso, um recusado).
func lixReport() *lixeiras.Report {
	return &lixeiras.Report{OS: "darwin", Generated: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC), Volumes: []lixeiras.VolumeReport{
		{Volume: lixeiras.Volume{Mount: "/Volumes/SSD", Label: "SSD\x1b]0;pwn\x07\u202e", FS: "exfat", Bus: "USB", Disk: "disk5", Mounted: true, Eligible: true, CaseFold: true},
			Entries: []lixeiras.Entry{
				{Raw: "$RECYCLE.BIN", Name: "$RECYCLE.BIN", Pattern: "$RECYCLE.BIN", Category: lixeiras.CatTrash, Origin: lixeiras.OriginWindows, DefaultMarked: true, Deletable: true, Kind: "pasta", State: lixeiras.StateOK, Items: 3, Bytes: 1010},
				{Raw: ".DS_Store", Name: ".DS_Store", Pattern: ".DS_Store", Category: lixeiras.CatLeftover, Origin: lixeiras.OriginMac, Deletable: true, Kind: "arquivo", State: lixeiras.StateOK, Items: 1, Bytes: 6148},
				{Raw: "System Volume Information", Name: "System Volume Information", Pattern: "System Volume Information", Category: lixeiras.CatShowOnly, Origin: lixeiras.OriginWindows, Kind: "pasta", State: lixeiras.StateNoPerm},
			},
			Notes: []lixeiras.Note{{Code: lixeiras.NoteNoPermMac}}},
		{Volume: lixeiras.Volume{Mount: "/", Label: "Macintosh HD", Mounted: true, Refusal: lixeiras.RefSystem}},
	}}
}

func lixDeps(t *testing.T, rep *lixeiras.Report, lang string) (Deps, *[]string) {
	t.Helper()
	var mounts []string
	return Deps{GOOS: "darwin", NewRunner: func() exec.Runner { return exectest.New(t) },
		UpdateCheck: UpdateCheckDeps{Env: func(k string) string {
			if k == "TOOLKIT_LANG" {
				return lang
			}
			return ""
		}},
		Lixeiras: LixDeps{Collect: func(_ context.Context, _ string, _ lixeiras.Deps, only string, _ lixeiras.Limits) *lixeiras.Report {
			mounts = append(mounts, only)
			if only == "" {
				return rep
			}
			out := &lixeiras.Report{OS: rep.OS, Generated: rep.Generated, Skipped: rep.Skipped}
			for _, v := range rep.Volumes {
				if v.Volume.Mount == only {
					out.Volumes = append(out.Volumes, v)
				}
			}
			return out
		}}}, &mounts
}

func runLix(t *testing.T, deps Deps, args ...string) (string, string, error) {
	t.Helper()
	var out, errb bytes.Buffer
	root := NewRootCmdWith(&out, &errb, deps)
	root.SetArgs(append([]string{"lixeiras", "--no-update-check"}, args...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func TestLixeirasTextoPt(t *testing.T) {
	deps, _ := lixDeps(t, lixReport(), "")
	out, errOut, err := runLix(t, deps)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Lixeiras e restos de sistema", "[x] $RECYCLE.BIN", "lixeira · Windows", "3 itens", "[ ] .DS_Store", "desmarcada por padrão",
		"[-] System Volume Information", "sem permissão para ler", "Acesso Total ao Disco", "Macintosh HD", "faz parte do sistema", "Só leitura: nada foi apagado"} {
		if !strings.Contains(out, want) {
			t.Errorf("saída sem %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errOut, "Lendo") {
		t.Errorf("stderr = %q", errOut)
	}
	if strings.ContainsAny(out, "\x1b\x07") || strings.Contains(out, "\u202e") {
		t.Errorf("sequência de controle do nome do volume vazou: %q", out)
	}
}

func TestLixeirasTextoIngles(t *testing.T) {
	deps, _ := lixDeps(t, lixReport(), "en")
	out, _, err := runLix(t, deps)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Trash folders and system leftovers", "trash · Windows", "3 items", "unchecked by default", "show only", "Full Disk Access", "part of the system", "Read-only: nothing was deleted"} {
		if !strings.Contains(out, want) {
			t.Errorf("EN sem %q:\n%s", want, out)
		}
	}
}

func TestLixeirasJSON(t *testing.T) {
	deps, _ := lixDeps(t, lixReport(), "")
	out, errOut, err := runLix(t, deps, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if errOut != "" {
		t.Errorf("stderr com --json tem de ficar vazio, veio %q", errOut)
	}
	if strings.ContainsAny(out, "\x1b\x07") || strings.Contains(out, "\u202e") {
		t.Errorf("controle vazou no JSON: %q", out)
	}
	var doc struct {
		OS      string `json:"os"`
		Volumes []struct {
			Volume struct {
				Mount    string `json:"mount"`
				Eligible bool   `json:"eligible"`
				Refusal  string `json:"refusal"`
			} `json:"volume"`
			Entries []struct {
				Name          string `json:"name"`
				Category      string `json:"category"`
				Origin        string `json:"origin"`
				DefaultMarked bool   `json:"default_marked"`
				Deletable     bool   `json:"deletable"`
				Items         int    `json:"items"`
				Bytes         int64  `json:"bytes"`
			} `json:"entries"`
		} `json:"volumes"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("JSON inválido: %v\n%s", err, out)
	}
	if doc.OS != "darwin" || len(doc.Volumes) != 2 || !doc.Volumes[0].Volume.Eligible || doc.Volumes[1].Volume.Refusal != "sistema" || len(doc.Volumes[0].Entries) != 3 {
		t.Errorf("doc = %+v", doc)
	}
	if e := doc.Volumes[0].Entries[0]; e.Name != "$RECYCLE.BIN" || e.Category != "lixeira" || e.Origin != "windows" || !e.DefaultMarked || !e.Deletable || e.Items != 3 || e.Bytes != 1010 {
		t.Errorf("entrada = %+v", e)
	}
	if strings.Contains(out, `"Raw"`) {
		t.Error("o nome cru não vai para o JSON")
	}
}

func TestLixeirasVolumeFiltra(t *testing.T) {
	deps, mounts := lixDeps(t, lixReport(), "")
	out, _, err := runLix(t, deps, "--volume", "/Volumes/SSD")
	if err != nil || !strings.Contains(out, "$RECYCLE.BIN") || (*mounts)[0] != "/Volumes/SSD" {
		t.Errorf("err=%v mounts=%v out=%s", err, *mounts, out)
	}
	_, _, err = runLix(t, deps, "--volume", "/Users/alguem\x1b[31m")
	if err == nil || strings.Contains(err.Error(), "\x1b") {
		t.Errorf("caminho que não é volume candidato = erro limpo; veio %v", err)
	}
}

func TestLixeirasNenhumVolume(t *testing.T) {
	deps, _ := lixDeps(t, &lixeiras.Report{OS: "linux", Generated: time.Now()}, "")
	out, _, err := runLix(t, deps)
	if err != nil || !strings.Contains(out, "Nenhum SSD externo") {
		t.Errorf("err=%v out=%s", err, out)
	}
}

// Desde o PR 3 (aba da TUI) os comandos aparecem na ajuda.
func TestLixeirasVisivelNaAjuda(t *testing.T) {
	var out, errb bytes.Buffer
	root := NewRootCmdWith(&out, &errb, Deps{GOOS: "linux"})
	root.SetArgs([]string{"--help"})
	_ = root.Execute()
	if !strings.Contains(out.String(), "lixeiras") {
		t.Errorf("o comando tem de aparecer na ajuda:\n%s", out.String())
	}
	for _, args := range [][]string{{"lixeiras"}, {"lixeiras", "limpar"}} {
		if c, _, err := root.Find(args); err != nil || c == nil || c.Hidden {
			t.Errorf("%v não pode ser Hidden: %v %v", args, c, err)
		}
	}
}
