package lixeiras

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/textsafe"
)

// Deps são as portas do mundo: tudo que a listagem usa passa por aqui, então os testes injetam saídas falsas.
type Deps struct {
	// Runner executa os comandos de LEITURA (embrulhado por exec.ReadOnlyRunner: comando de mutação ou com Elevate é recusado).
	Runner exec.Runner
	// ReadFile lê arquivos do sistema (nil = os.ReadFile). Linux: /proc/self/mountinfo.
	ReadFile func(path string) ([]byte, error)
	// DeviceNodeID devolve o st_rdev do nó de dispositivo (/dev/disk4s1), que a raiz montada tem de repetir em st_dev
	// (nil = os.Stat; só macOS).
	DeviceNodeID func(path string) (uint64, error)
	Now          func() time.Time

	allowImages bool
	scanRoot    func(ctx context.Context, t Tree, o Options) (RootScan, error)
}

func (d Deps) readFile(p string) ([]byte, error) {
	if d.ReadFile != nil {
		return d.ReadFile(p)
	}
	return os.ReadFile(p)
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

const cmdTimeout = 30 * time.Second

// run executa UM comando de leitura (ReadOnly, sem Elevate; o ReadOnlyRunner recusa o contrário).
func (d Deps) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	res, err := exec.ReadOnlyRunner(d.Runner).Run(ctx, exec.Cmd{Name: name, Args: args, ReadOnly: true, Timeout: cmdTimeout, Env: []string{"LC_ALL=C"}})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return res.Stdout, fmt.Errorf("%s: saiu com %d: %s", name, res.ExitCode, textsafe.Line(string(res.Stderr)))
	}
	return res.Stdout, nil
}

// ListVolumes lista os volumes (candidatos e recusados, com o motivo) do sistema goos. Só leitura. O que não deu para ler
// volta em skipped: nunca vira "nenhum volume" em silêncio.
func ListVolumes(ctx context.Context, goos string, d Deps) (vols []Volume, skipped []string) {
	var err error
	var note []string // discos descartados em silêncio pelo filtro: entram em "não lido", com o motivo
	switch goos {
	case "darwin":
		vols, note, err = listMac(ctx, d)
	case "linux":
		vols, note, err = listLinux(ctx, d)
	case "windows":
		vols, err = listWindows(ctx, d)
	default:
		return nil, []string{"sistema sem suporte: " + textsafe.Line(goos)}
	}
	skipped = append(skipped, note...)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			skipped = append(skipped, "tempo esgotado ou cancelado")
		} else {
			skipped = append(skipped, textsafe.Line(err.Error()))
		}
	}
	return vols, skipped
}

// refuse marca o volume como recusado (nunca candidato).
func (v *Volume) refuse(r Refusal, detail string) {
	v.Eligible = false
	v.Refusal = r
	v.Detail = detail
}
