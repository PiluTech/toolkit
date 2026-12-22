//go:build darwin

package lixeiras_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/PiluTech/toolkit/internal/cli"
	toolexec "github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

// SIGTERM no meio do apagar, com a aba da TUI num pty de verdade (o Bubble Tea trata SIGTERM como Quit e o Run voltava sem esperar
// o apagar, saindo com 0 e sem relatório). O sinal cancela entre os itens, o Run espera o Execute terminar, imprime o relatório
// parcial DEPOIS de fechar a tela e o processo sai com código diferente de 0. Imagem de disco criada, anexada e desanexada pelo
// próprio teste; ligado por TOOLKIT_REAL_VOLUME_TEST=1, fora do sandbox e pelo build-slot (docs/lixeiras.md).
func TestTUISigtermDuranteOApagarNumPty(t *testing.T) {
	if os.Getenv("TOOLKIT_SIGTERM_HELPER") == "1" {
		helperTUISigterm()
		return
	}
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
	img := filepath.Join(dir, "sig.dmg")
	if out, err := exec.CommandContext(context.Background(), "/usr/bin/hdiutil", "create", "-size", "16m", "-fs", "ExFAT", "-volname", "TKSIG", img).CombinedOutput(); err != nil {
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
	tops := []string{"$RECYCLE.BIN", ".Trash-1000", ".Trash-1001", ".Trash-1002", ".Trash-1003"}
	for _, top := range tops {
		sub := "files/b"
		if top == "$RECYCLE.BIN" {
			sub = "S-1-5-21-1/$I0001"
		}
		full := filepath.Join(mount, top, filepath.FromSlash(sub))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(mount, "leia-me.txt"), []byte("oi"), 0o644); err != nil {
		t.Fatal(err)
	}

	// em que posição da lista de discos a imagem aparece (a lista é ordenada pelo ponto de montagem)
	rep := lixeiras.Collect(context.Background(), "darwin", lixeiras.AllowImages(lixeiras.Deps{Runner: toolexec.OSRunner{}}), "", lixeiras.Limits{})
	idx := -1
	for i, v := range rep.Volumes {
		if v.Volume.Mount == mount {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("a imagem de teste não está na lista de discos: %+v", rep.Volumes)
	}

	marker := filepath.Join(dir, "marker")
	cmd := exec.CommandContext(context.Background(), "/usr/bin/script", "-q", "/dev/null", "/bin/sh", "-c",
		"stty cols 120 rows 40; exec "+shellQuote(os.Args[0])+" -test.run='^TestTUISigtermDuranteOApagarNumPty$'")
	cmd.Env = append(os.Environ(), "TOOLKIT_SIGTERM_HELPER=1", "TK_MOUNT="+mount, "TK_MARKER="+marker, "TOOLKIT_LANG=pt", "TERM=xterm-256color", "NO_COLOR=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuf
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
		}
	})
	send := func(s string, wait time.Duration) {
		_, _ = in.Write([]byte(s))
		time.Sleep(wait)
	}
	time.Sleep(6 * time.Second) // a leitura dos discos
	for i := 0; i < idx; i++ {
		send("\x1b[B", 300*time.Millisecond) // seta para baixo
	}
	send("\r", 3*time.Second) // abre o disco
	send("r", 2*time.Second)  // plano das pastas marcadas
	send("TKSIG", 500*time.Millisecond)
	send("\r", 0) // confirma pelo nome: o apagar começa

	var pid int
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if b, err := os.ReadFile(marker); err == nil {
			if pid, err = strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				break
			}
		}
	}
	if pid == 0 {
		t.Fatalf("o apagar não começou:\n%s", out.String())
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var ee *exec.ExitError
		if err == nil || !errors.As(err, &ee) || ee.ExitCode() == 0 {
			t.Errorf("o processo tem de sair com código diferente de 0: %v\n%s", err, out.String())
		}
	case <-time.After(40 * time.Second):
		t.Fatalf("o processo não saiu depois do SIGTERM:\n%s", out.String())
	}
	text := out.String()
	if !strings.Contains(text, "interrompido") || !strings.Contains(text, "encerrado por") {
		t.Errorf("faltou o relatório parcial depois de fechar a tela:\n%s", text)
	}
	left := 0
	for _, top := range tops {
		if _, err := os.Lstat(filepath.Join(mount, top)); err == nil {
			left++
		}
	}
	if left == 0 || left == len(tops) {
		t.Errorf("o apagar devia ter parado no meio: %d de %d pastas ficaram\n%s", left, len(tops), text)
	}
	if got, err := os.ReadFile(filepath.Join(mount, "leia-me.txt")); err != nil || string(got) != "oi" {
		t.Errorf("a sentinela mudou: %v", err)
	}
}

// helperTUISigterm roda a aba REAL (backend e sinais de produção) dentro do pty; só o Remove é lento, para o sinal cair no meio.
func helperTUISigterm() {
	deps := cli.Deps{GOOS: "darwin", Lixeiras: cli.LixDeps{
		Deps: lixeiras.SlowRemove(lixeiras.AllowImages(lixeiras.Deps{Runner: toolexec.OSRunner{}}), 900*time.Millisecond, os.Getenv("TK_MARKER")),
	}}
	ctx := context.Background()
	th := tui.Theme{Mono: true, NoMotion: true}
	tab := cli.NewLixeirasTab(ctx, deps, th)
	err := tui.RunAreas(ctx, tui.Options{Version: "v0", Mono: true, NoMotion: true},
		tui.AreaDef{Key: "maquina", Title: "Máquina", Short: "Máq", Tabs: []tui.Tab{tab}})
	err = cli.ReportSignalExit(os.Stdout, err)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stdout, err)
		os.Exit(3)
	}
	os.Exit(0)
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
