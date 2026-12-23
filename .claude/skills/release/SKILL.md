---
name: release
description: Passos para lançar uma versão do toolkit. Só quando o Paulo pedir a release.
disable-model-invocation: true
---

Siga `docs/release.md` do começo ao fim. Antes:

- Tag, push de tag e publicação só com o OK do Paulo naquela versão. O rascunho quem publica é o Paulo.
- `main` limpa e atualizada, `./scripts/ci.sh` verde e `win_test.ps1` rodado na VM Windows.
- Notas em `docs/notas-de-versao/vX.Y.Z.md`.
