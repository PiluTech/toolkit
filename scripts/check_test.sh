#!/usr/bin/env bash
# Autoteste do check.sh: com ferramentas e scripts falsos num diretório temporário, cada etapa falha de propósito
# e o check.sh tem de sair com status diferente de zero (inclusive nas frentes paralelas).
# os scripts falsos são gerados com aspas simples de propósito: a expansão é deles, não deste arquivo
# shellcheck disable=SC2016
set -euo pipefail
src="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$tmp/scripts/bootstrap" "$tmp/bin"
cp "$src/check.sh" "$tmp/scripts/check.sh"

fake() { # <arquivo> <nome da etapa>
  printf '#!/bin/sh\n[ "${FALHA:-}" != "%s" ] || exit 1\n' "$2" >"$1"
  chmod +x "$1"
}
for s in instalar-ferramentas_test check-gofmt_test check-gofmt check-workflows_test check-workflows; do
  fake "$tmp/scripts/$s.sh" "$s"
done
fake "$tmp/scripts/bootstrap/unix_test.sh" unix_test
fake "$tmp/scripts/bootstrap/win_static_test.sh" win_static_test
fake "$tmp/bin/golangci-lint" lint
printf 'SC_VERSION="1.0.0"\n' >"$tmp/scripts/instalar-ferramentas.sh"
printf '#!/bin/sh\n[ "$1" != "--version" ] || { echo "version: 1.0.0"; exit 0; }\n[ "${FALHA:-}" != "shellcheck" ] || exit 1\n' >"$tmp/bin/shellcheck"
# o go falso se identifica por "<subcomando>" ou, no vet, "vet-<GOOS>"
printf '#!/bin/sh\netapa="$1"\n[ "$1" != vet ] || etapa="vet-$GOOS"\n[ "${FALHA:-}" != "$etapa" ] || exit 1\n' >"$tmp/bin/go"
chmod +x "$tmp/bin/shellcheck" "$tmp/bin/go"

roda() { PATH="$tmp/bin:$PATH" FALHA="$1" "$tmp/scripts/check.sh" >"$tmp/saida.log" 2>&1; }

if ! roda nenhuma; then
  cat "$tmp/saida.log" >&2
  echo "check_test: o check.sh falhou sem nenhuma etapa falhar" >&2
  exit 1
fi
for etapa in mod instalar-ferramentas_test check-gofmt_test check-gofmt check-workflows_test check-workflows vet-linux vet-windows vet-darwin lint test shellcheck unix_test win_static_test; do
  if roda "$etapa"; then
    echo "check_test: o check.sh passou com a etapa $etapa falhando" >&2
    exit 1
  fi
done
echo "check_test: ok"
