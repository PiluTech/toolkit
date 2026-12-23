package lixeiras

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	// UID é o uid de quem roda o toolkit (nil = os.Getuid; Windows não tem: sem uid nada é "do próprio usuário").
	UID func() (int, bool)
	// SID é o identificador da conta no Windows (nil = os/user; fora do Windows não há).
	SID func() (string, bool)

	allowImages bool
	// remove e free são os ganchos de teste do apagar (nil = removeReal e o espaço livre do sistema): o teste conta as chamadas
	// de remoção para provar que um volume recusado chega a ZERO.
	remove func(r *os.Root, name string, dir bool) error
	free   func(root *os.Root) (uint64, error)
	// beforeOpen roda entre o Lstat de uma pasta e o OpenRoot dela (só teste): é a janela em que um atacante trocaria a pasta
	// por um link.
	beforeOpen func(parent *os.Root, name string)
	// sameFile troca o os.SameFile (só teste): o dublê que sempre diz "igual" força o reaproveitamento de inode do ext4.
	sameFile func(a, b fs.FileInfo) bool
	// afterProof roda entre a prova de dono de uma lixeira compartilhada e a leitura dos nomes dela (só teste).
	afterProof func()
	scanRoot   func(ctx context.Context, t Tree, o Options) (RootScan, error)
}

func (d Deps) readFile(p string) ([]byte, error) {
	if d.ReadFile != nil {
		return d.ReadFile(p)
	}
	return os.ReadFile(p)
}

func (d Deps) freeFn() func(*os.Root) (uint64, error) {
	if d.free != nil {
		return d.free
	}
	return diskFree
}

func (d Deps) uid() (int, bool) {
	if d.UID != nil {
		return d.UID()
	}
	if u := os.Getuid(); u >= 0 { // -1 no Windows
		return u, true
	}
	return 0, false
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
	vols, note, err := listVolumes(ctx, goos, d)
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

// listVolumes separa os discos descartados pelo filtro (note) da consulta ao sistema que falhou (err).
func listVolumes(ctx context.Context, goos string, d Deps) (vols []Volume, note []string, err error) {
	switch goos {
	case "darwin":
		return listMac(ctx, d)
	case "linux":
		return listLinux(ctx, d)
	case "windows":
		vols, err = listWindows(ctx, d)
		return vols, nil, err
	}
	return nil, []string{"sistema sem suporte: " + textsafe.Line(goos)}, nil
}

// refuse marca o volume como recusado (nunca candidato).
func (v *Volume) refuse(r Refusal, detail string) {
	v.Eligible = false
	v.Refusal = r
	v.Detail = detail
}
