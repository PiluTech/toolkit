//go:build darwin

package lixeiras_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/PiluTech/toolkit/internal/cli"
	toolexec "github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/lixeiras"
	"github.com/PiluTech/toolkit/internal/tui"
)

// Sinais no meio do apagar, com a aba da TUI num pty de verdade: INT (kill -INT, sinal e não tecla), TERM+TERM e INT+TERM. O Bubble
// Tea trata SIGTERM como Quit e o main cancela o ctx em SIGINT: o Run voltava sem esperar o apagar, sem relatório. Agora o 1º sinal
// cancela entre os itens, o Run espera o Execute terminar (até 10 s), RESTAURA a tela, imprime o relatório parcial e o processo sai
// com código diferente de 0; o 2º sinal e o Ctrl+C digitado são
// engolidos (nunca os.Exit com a tela aberta). Cada passo espera o texto na tela, nunca um tempo fixo. Imagem de disco criada, anexada e desanexada pelo
// próprio teste (uma por caso); ligado por TOOLKIT_REAL_VOLUME_TEST=1, fora do sandbox e pelo build-slot (docs/lixeiras.md).
func TestTUISinaisDuranteOApagarNumPty(t *testing.T) {
	if os.Getenv("TOOLKIT_SIGTERM_HELPER") == "1" {
		helperTUISigterm()
		return
	}
	if os.Getenv("TOOLKIT_REAL_VOLUME_TEST") != "1" {
		t.Skip("defina TOOLKIT_REAL_VOLUME_TEST=1 (ver docs/lixeiras.md)")
	}
	for _, c := range []struct {
		name string
		sigs []syscall.Signal
	}{
		{"INT", []syscall.Signal{syscall.SIGINT}},
		{"TERM+TERM", []syscall.Signal{syscall.SIGTERM, syscall.SIGTERM}},
		{"INT+TERM", []syscall.Signal{syscall.SIGINT, syscall.SIGTERM}},
		{"TERM+Ctrl+C", []syscall.Signal{syscall.SIGTERM, typedCtrlC}},
	} {
		t.Run(c.name, func(t *testing.T) { runSinaisNumPty(t, c.sigs) })
	}
}

func runSinaisNumPty(t *testing.T, sigs []syscall.Signal) {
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

	// o helper só enxerga a imagem deste teste (a posição numa lista com outros discos pode mudar entre um processo e outro)
	rep := lixeiras.Collect(context.Background(), "darwin", lixeiras.AllowImages(lixeiras.Deps{Runner: toolexec.OSRunner{}}), mount, lixeiras.Limits{})
	if len(rep.Volumes) != 1 || rep.Volumes[0].Volume.Mount != mount {
		t.Fatalf("a imagem de teste não está na lista de discos: %+v", rep.Volumes)
	}

	marker := filepath.Join(dir, "marker")
	raw := filepath.Join(dir, "raw.log") // a saída crua de cada consulta do helper
	cmd := exec.CommandContext(context.Background(), "/usr/bin/script", "-q", "/dev/null", "/bin/sh", "-c",
		"stty cols 120 rows 40; exec "+shellQuote(os.Args[0])+" -test.run='^TestTUISinaisDuranteOApagarNumPty$'")
	cmd.Env = append(os.Environ(), "TOOLKIT_SIGTERM_HELPER=1", "TK_MOUNT="+mount, "TK_MARKER="+marker, "TK_RAW="+raw, "TOOLKIT_LANG=pt", "TERM=xterm-256color", "NO_COLOR=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuf
	cmd.Stdout, cmd.Stderr = &out, &out
	// falhou: guarda FORA do t.TempDir a tela inteira, a lista de discos que o teste usou e outra lida na hora
	t.Cleanup(func() {
		log, _ := os.ReadFile(raw)
		// também quando passa: avisa se alguma reconsulta veio sem o volume (a nova tentativa disparou)
		if n := listsWithout(string(log), mount); n > 0 {
			t.Logf("%d de %d respostas de diskutil list sem o ponto de montagem do teste", n, strings.Count(string(log), rawList))
			if f, err := os.CreateTemp(os.Getenv("TOOLKIT_SIG_DUMP"), "tui-sinais-raw-*.log"); err == nil {
				_, _ = f.Write(log)
				_ = f.Close()
				t.Logf("saída crua em %s", f.Name())
			}
		}
		if !t.Failed() {
			return
		}
		list := func(r *lixeiras.Report) (s string) {
			for i, v := range r.Volumes {
				s += fmt.Sprintf("%d mount=%q device=%q eligible=%v refusal=%q detail=%q err=%q\n", i, v.Volume.Mount, v.Volume.Device, v.Volume.Eligible, v.Volume.Refusal, v.Volume.Detail, v.Err)
			}
			return s + fmt.Sprintf("skipped=%q\n", r.Skipped)
		}
		f, err := os.CreateTemp(os.Getenv("TOOLKIT_SIG_DUMP"), "tui-sinais-*.txt")
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = f.Close() }()
		now := lixeiras.Collect(context.Background(), "darwin", lixeiras.AllowImages(lixeiras.Deps{Runner: toolexec.OSRunner{}}), "", lixeiras.Limits{})
		_, _ = fmt.Fprintf(f, "caso=%s mount=%q\n\n== lista do teste\n%s\n== lista na hora da falha\n%s\n== tela sem ANSI\n%s\n\n== saída bruta\n%q\n", t.Name(), mount, list(rep), list(now), ansi.Strip(out.String()), out.String())
		_, _ = fmt.Fprintf(f, "\n== saída crua das consultas do helper\n%s\n", log)
		t.Logf("diagnóstico em %s", f.Name())
	})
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
	send := func(keys string) int { // devolve o ponto da saída a partir do qual a resposta a estas teclas aparece
		from := len(out.String())
		if _, err := in.Write([]byte(keys)); err != nil {
			t.Fatal(err)
		}
		return from
	}
	// espera o texto aparecer na saída depois de from (sem as sequências de controle). Textos de uma palavra só: o renderizador
	// pode trocar espaço por movimento de cursor.
	wait := func(from int, want string) {
		t.Helper()
		for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if strings.Contains(ansi.Strip(out.String()[from:]), want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%q não apareceu na tela:\n%s", want, out.String())
			}
		}
	}
	wait(0, "TKSIG") // a lista de discos foi lida
	// as teclas são tratadas em ordem; só o que lê o disco (abrir, plano) precisa ser esperado
	wait(send("\r"), ".Trash-1003") // abre o disco
	// no macOS essas lixeiras não são da conta atual: vêm desmarcadas e se marcam uma a uma, na ordem da leitura
	marks := ""
	for _, e := range rep.Volumes[0].Entries {
		if e.Explicit && lixeiras.Markable(e) {
			marks += " "
		}
		marks += "\x1b[B"
	}
	send(marks)
	wait(send("r"), "desfazer") // o plano das pastas marcadas, com a confirmação
	send("TKSIG\r")             // confirma pelo nome: o apagar começa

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
	for i, sg := range sigs {
		from := len(out.String())
		if sg == typedCtrlC {
			send("\x03")
		} else if err := syscall.Kill(pid, sg); err != nil {
			t.Fatal(err)
		}
		if i == 0 && len(sigs) > 1 {
			wait(from, "Encerrando") // o 1º foi tratado: o que vem agora cai durante a espera do Execute
		}
	}
	select {
	case err := <-done:
		var ee *exec.ExitError
		switch {
		case err == nil || !errors.As(err, &ee) || ee.ExitCode() == 0:
			t.Errorf("o processo tem de sair com código diferente de 0: %v\n%s", err, out.String())
		case ee.ExitCode() == 130:
			t.Errorf("o 2º sinal encerrou o processo na hora (130) em vez de esperar o Execute\n%s", out.String())
		case ee.ExitCode() != 3:
			t.Errorf("código %d, quer 3 (a saída do helper para SignalError)\n%s", ee.ExitCode(), out.String())
		}
	case <-time.After(40 * time.Second):
		t.Fatalf("o processo não saiu depois dos sinais:\n%s", out.String())
	}
	text := out.String()
	if !strings.Contains(text, "interrompido pelo sistema") || !strings.Contains(text, "encerrado por") || !strings.Contains(text, "relatório parcial mostra o que saiu") {
		t.Errorf("faltou o relatório parcial (motivo \"pelo sistema\") depois de fechar a tela:\n%s", text)
	}
	// terminal restaurado: saiu do alt-screen (e do modo raw: o relatório quebra linha normalmente) ANTES do relatório
	leave, at := strings.LastIndex(text, "\x1b[?1049l"), strings.LastIndex(text, "interrompido pelo sistema")
	if leave < 0 || at < leave {
		t.Errorf("a tela não foi restaurada antes do relatório (saiu do alt-screen em %d, relatório em %d):\n%s", leave, at, text)
	}
	if strings.Contains(text[max(leave, 0):], "(Ctrl+C)") {
		t.Errorf("o relatório de sinal não diz Ctrl+C:\n%s", text)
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

// typedCtrlC marca, na lista de sinais de um caso, o Ctrl+C DIGITADO no terminal (não é sinal).
const typedCtrlC = syscall.Signal(0)

// helperTUISigterm roda a aba REAL (backend e sinais de produção) dentro do pty; só o Remove é lento, para o sinal cair no meio.
func helperTUISigterm() {
	deps := cli.Deps{GOOS: "darwin", Lixeiras: cli.LixDeps{
		Collect: func(ctx context.Context, goos string, d lixeiras.Deps, _ string, lim lixeiras.Limits) *lixeiras.Report {
			return lixeiras.Collect(ctx, goos, d, os.Getenv("TK_MOUNT"), lim)
		},
		Deps: lixeiras.SlowRemove(lixeiras.AllowImages(lixeiras.Deps{Runner: recRunner{toolexec.OSRunner{}, os.Getenv("TK_RAW")}}), 900*time.Millisecond, os.Getenv("TK_MARKER")),
	}}
	// como o main: o ctx é cancelado pelo SIGINT (o caso que o Run precisa tratar como o SIGTERM)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	th := tui.Theme{Mono: true, NoMotion: true}
	tab := cli.NewLixeirasTab(ctx, deps, th)
	err := tui.RunAreas(ctx, tui.Options{Version: "v0", Mono: true, NoMotion: true},
		tui.AreaDef{Key: "maquina", Title: "Máquina", Short: "Máq", Tabs: []tui.Tab{tab}})
	err = cli.ReportSignalExit(os.Stdout, err)
	stop()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stdout, err)
		os.Exit(3)
	}
	os.Exit(0)
}

const rawList = "### list -plist external"

// recRunner anexa a um arquivo, na hora (o helper sai por os.Exit), o que cada comando de leitura devolveu.
type recRunner struct {
	toolexec.Runner
	path string
}

func (r recRunner) Run(ctx context.Context, c toolexec.Cmd) (toolexec.Result, error) {
	res, err := r.Runner.Run(ctx, c)
	if f, ferr := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); ferr == nil {
		_, _ = fmt.Fprintf(f, "### %s\n# %s exit=%d err=%v\n# stderr: %q\n%s\n", strings.Join(c.Args, " "), time.Now().Format("15:04:05.000"), res.ExitCode, err, res.Stderr, res.Stdout)
		_ = f.Close()
	}
	return res, err
}

// listsWithout conta as respostas do diskutil list que não trazem o ponto de montagem.
func listsWithout(log, mount string) (n int) {
	for _, block := range strings.Split(log, "\n### ") {
		if strings.HasPrefix(strings.TrimPrefix(block, "### ")+" ", strings.TrimPrefix(rawList, "### ")) && !strings.Contains(block, mount) {
			n++
		}
	}
	return n
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
