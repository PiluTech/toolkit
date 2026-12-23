#!/usr/bin/env bash
# Conferência rápida (alvo: até 2 minutos com cache): o que se roda antes de entregar. O ci.sh, que o CI roda,
# chama este arquivo primeiro e depois faz as etapas pesadas.
# Não executa instalador, dism, apt nem reboot: os testes usam o exec.Runner falso.
set -euo pipefail
cd "$(dirname "$0")/.."

export GOFLAGS="${GOFLAGS:-} -mod=readonly"
# ~/.local/bin no FIM: um binário do usuário nunca sombreia go/gofmt/ferramentas do sistema.
export PATH="$PATH:$HOME/.local/bin"

step() { printf '\n==> %s\n' "$*"; }

step "go mod verify / tidy"
go mod verify
go mod tidy -diff

step "tools.sha256 consistente com a versão do instalador"
./scripts/instalar-ferramentas_test.sh

step "gofmt (autoteste do verificador + verificação)"
./scripts/check-gofmt_test.sh
./scripts/check-gofmt.sh .

step "workflows do GitHub Actions (actionlint quando existe + regras de supply chain do release.yml)"
./scripts/check-workflows_test.sh
./scripts/check-workflows.sh

lane_estatica() {
  step "go vet (linux, windows, darwin)"
  for os in linux windows darwin; do
    GOOS=$os go vet ./...
  done

  step "golangci-lint"
  if ! command -v golangci-lint >/dev/null 2>&1; then
    echo "golangci-lint não encontrado (esperado v2.15.0): rode scripts/instalar-ferramentas.sh" >&2
    exit 1
  fi
  golangci-lint run ./...
}

lane_testes() {
  step "go test -race"
  go test -race ./...
}

lane_bootstraps() {
  step "bootstraps (shellcheck quando existe + testes com release falsa)"
  if command -v shellcheck >/dev/null 2>&1; then
    # a versão do shellcheck é a de tools.sha256: um mais novo acusa regras que o gate local não conhece
    sc_want="$(sed -n 's/^SC_VERSION="\(.*\)"/\1/p' scripts/instalar-ferramentas.sh)"
    sc_have="$(shellcheck --version | sed -n 's/^version: //p')"
    if [ "$sc_have" != "$sc_want" ]; then
      if [ -n "${CI:-}" ]; then echo "shellcheck $sc_have != $sc_want (rode scripts/instalar-ferramentas.sh)" >&2; exit 1; fi
      echo "aviso: shellcheck $sc_have != $sc_want do projeto (rode scripts/instalar-ferramentas.sh)" >&2
    fi
    shellcheck scripts/bootstrap/*.sh scripts/release.sh scripts/release_test.sh scripts/release-checksums.sh \
      scripts/release-sign-macos.sh scripts/release-sign-macos_test.sh scripts/check-workflows.sh scripts/check-workflows_test.sh \
      scripts/gerar-icone.sh scripts/provisionar-icone.sh scripts/gerar-icone_test.sh scripts/check.sh scripts/check_test.sh
  else
    echo "shellcheck não encontrado: pulando a análise estática dos bootstraps" >&2
  fi
  ./scripts/bootstrap/unix_test.sh
  ./scripts/bootstrap/win_static_test.sh
}

# As três frentes rodam em paralelo, cada uma com o seu log. Cada uma é um subshell com set -e e o seu status é
# lido por PID: um "wait" sem PID devolve 0, e chamar a função com "||" desligaria o set -e dentro dela.
logs="$(mktemp -d)"
trap 'rm -rf "$logs"' EXIT
lanes="estatica testes bootstraps"
pids=""
for lane in $lanes; do
  (
    set -e
    "lane_$lane"
  ) >"$logs/$lane.log" 2>&1 &
  pids="$pids $!"
done

falhas=""
# shellcheck disable=SC2086 # as listas são separadas por espaço de propósito (bash 3.2 do macOS)
set -- $pids
for lane in $lanes; do
  wait "$1" || falhas="$falhas $lane"
  shift
  cat "$logs/$lane.log"
done

if [ -n "$falhas" ]; then
  printf '\ncheck: FALHOU em:%s\n' "$falhas" >&2
  exit 1
fi
printf '\ncheck: tudo certo\n'
