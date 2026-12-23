#!/usr/bin/env bash
# Gate local, a fonte da verdade do CI (o workflow roda este mesmo script).
# Não executa instalador, dism, apt nem reboot: os testes usam o exec.Runner falso.
set -euo pipefail
cd "$(dirname "$0")/.."

export GOFLAGS="${GOFLAGS:-} -mod=readonly"
# ~/.local/bin no FIM: um binário do usuário nunca sombreia go/gofmt/ferramentas do sistema.
export PATH="$PATH:$HOME/.local/bin"

step() { printf '\n==> %s\n' "$*"; }

# Git Bash/MSYS (runner windows-latest): os scripts de release, de assinatura (macOS) e do ícone dependem de
# permissões POSIX (chmod 600), de ferramentas do macOS e de node/python da máquina do Paulo; no Windows rodam só no
# macOS/Linux. O que é do Windows (win.ps1, go test, build) continua no gate.
is_windows=0
case "$(uname -s)" in MINGW* | MSYS* | CYGWIN*) is_windows=1 ;; esac

step "conferência rápida (scripts/check.sh)"
./scripts/check_test.sh
./scripts/check.sh

step "release, assinatura e ícone (scripts)"
if [ "$is_windows" = 1 ]; then
  echo "Windows: pulando release_test, release-sign-macos_test e gerar-icone_test (permissões POSIX, macOS e node/python)"
else
  ./scripts/release_test.sh
  ./scripts/release-sign-macos_test.sh
  ./scripts/gerar-icone_test.sh
fi

# Versão fixa (golang.org/x/vuln): falha em vulnerabilidade ALCANÇÁVEL (govulncheck sai com 3). Precisa de rede
# para o banco de vulnerabilidades; sem ela o gate falha em vez de fingir que passou.
GOVULNCHECK_VERSION="v1.9.0"
step "govulncheck $GOVULNCHECK_VERSION (vulnerabilidade alcançável reprova)"
GOFLAGS="" go run "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}" ./...

step "compila os testes dos outros SOs (sem executar)"
for os in linux windows; do
  for pkg in $(go list ./...); do
    GOOS=$os go test -c -o /dev/null "$pkg"
  done
done

step "cross-compile dos 6 alvos (CGO_ENABLED=0)"
for target in windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  CGO_ENABLED=0 GOOS="${target%/*}" GOARCH="${target#*/}" go build -trimpath -o /dev/null ./cmd/toolkit
  echo "ok $target"
done

if command -v goreleaser >/dev/null 2>&1 && [ -f .goreleaser.yaml ]; then
  step "goreleaser check"
  goreleaser check
fi

printf '\nCI local: tudo certo\n'
