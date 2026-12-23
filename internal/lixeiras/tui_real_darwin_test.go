//go:build darwin

package lixeiras_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/PiluTech/toolkit/internal/cli"
	toolexec "github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

// Uma passada REAL da aba da TUI sobre uma imagem de disco que o próprio teste cria, anexa e desanexa (docs/lixeiras.md):
// ler, abrir o disco, ver o plano, tentar sem o nome (nada sai), digitar o nome e ver as pastas saírem de verdade, com as
// sentinelas intactas. Ligado por TOOLKIT_REAL_VOLUME_TEST=1, FORA do sandbox e pelo build-slot. Nunca escreve em outro disco.
func TestTUIVolumeVirtualReal(t *testing.T) {
	if os.Getenv("TOOLKIT_REAL_VOLUME_TEST") != "1" {
		t.Skip("defina TOOLKIT_REAL_VOLUME_TEST=1 (ver docs/lixeiras.md)")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(dir, "mnt")
	if err := os.Mkdir(mount, 0o755); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "tui.dmg")
	if out, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "create", "-size", "16m", "-fs", "ExFAT", "-volname", "TKTUI", img).CombinedOutput(); err != nil {
		t.Fatalf("hdiutil create falhou (rode FORA do sandbox do agente): %v: %s", err, out)
	}
	t.Cleanup(func() { // só o ponto de montagem que este teste criou
		if o, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "detach", "-force", mount).CombinedOutput(); err != nil && !strings.Contains(string(o), "not currently mounted") && !strings.Contains(string(o), "No such file") {
			t.Errorf("detach %s: %v %s", mount, err, o)
		}
	})
	if out, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "attach", "-nobrowse", "-mountpoint", mount, img).CombinedOutput(); err != nil {
		t.Fatalf("hdiutil attach falhou: %v: %s", err, out)
	}
	files := map[string]string{
		"Fotos/a.jpg": "foto-a", "leia-me.txt": "oi",
		"$RECYCLE.BIN/S-1-5-21-1/$I0001": "i", "$RECYCLE.BIN/S-1-5-21-1/$R0001": "rrrr", ".Trash-1000/files/b": "bb",
	}
	for p, c := range files {
		full := filepath.Join(mount, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	deps := cli.Deps{GOOS: "darwin", Lixeiras: cli.LixDeps{
		Deps:    lixeiras.AllowImages(lixeiras.Deps{Runner: toolexec.OSRunner{}}),
		Signals: func(p context.Context) (context.Context, func()) { return context.WithCancel(p) },
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	tab := cli.NewLixeirasTab(ctx, deps, tui.Theme{Mono: true, NoMotion: true})
	m := tui.NewWithAreas(tui.Options{Version: "v0", Mono: true, NoMotion: true}, []tui.AreaDef{{Key: "maquina", Title: "Máquina", Short: "Máq", Tabs: []tui.Tab{tab}}})
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
	var walk func(c tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			for _, s := range msg {
				walk(s)
			}
		default:
			if strings.Contains(strings.ToLower(typeName(msg)), "tick") {
				return
			}
			_, next := m.Update(msg)
			walk(next)
		}
	}
	press := func(msgs ...tea.KeyPressMsg) {
		for _, k := range msgs {
			_, cmd := m.Update(k)
			walk(cmd)
		}
	}
	text := func(s string) {
		for _, r := range s {
			press(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	view := func() string { return m.View().Content }

	walk(tab.Init())
	for i := 0; i < 12 && !strings.Contains(selectedLine(view()), "TKTUI"); i++ {
		press(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if !strings.Contains(selectedLine(view()), "TKTUI") {
		t.Fatalf("a imagem de teste não está na lista:\n%s", view())
	}
	press(enter)
	// no macOS nenhuma das duas é da conta atual: vêm desmarcadas e se marcam uma a uma
	if v := view(); !strings.Contains(v, "[ ] $RECYCLE.BIN/S-1-5-21-1") || !strings.Contains(v, "[ ] .Trash-1000") {
		t.Fatalf("pastas:\n%s", v)
	}
	for i := 0; i < 12; i++ {
		if l := selectedLine(view()); strings.Contains(l, "[ ] $RECYCLE.BIN") || strings.Contains(l, "[ ] .Trash-1000") {
			press(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		}
		press(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if v := view(); !strings.Contains(v, "[x] $RECYCLE.BIN") || !strings.Contains(v, "[x] .Trash-1000") {
		t.Fatalf("depois de marcar:\n%s", v)
	}
	press(tea.KeyPressMsg{Code: 'r', Text: "r"}, tea.KeyPressMsg{Code: 's', Text: "s"}, enter)
	if _, err := os.Lstat(filepath.Join(mount, "$RECYCLE.BIN")); err != nil {
		t.Fatalf("sem o nome digitado nada pode sair: %v", err)
	}
	press(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	text("TKTUI")
	press(enter)
	for _, gone := range []string{"$RECYCLE.BIN", ".Trash-1000"} {
		if _, err := os.Lstat(filepath.Join(mount, gone)); err == nil {
			t.Errorf("%s não saiu\n%s", gone, view())
		}
	}
	for _, keep := range []string{"Fotos/a.jpg", "leia-me.txt"} {
		got, err := os.ReadFile(filepath.Join(mount, keep))
		if err != nil || string(got) != files[keep] {
			t.Errorf("sentinela %s mudou: %v", keep, err)
		}
	}
	if v := strings.ToLower(view()); !strings.Contains(v, "resultado do apagar") && !strings.Contains(v, "delete result") && !strings.Contains(v, "resultado del borrado") { // o idioma vem do ambiente
		t.Errorf("resultado:\n%s", view())
	}
}

func typeName(v any) string { return fmt.Sprintf("%T", v) }

func selectedLine(v string) string {
	for _, l := range strings.Split(v, "\n") {
		if strings.HasPrefix(strings.TrimLeft(l, " "), "> ") {
			return l
		}
	}
	return ""
}
