# PLAN: Branch `dev` e Pipeline CI/CD Completo (`mcp-core`)

> **Modo:** Orquestração Multi-Agente (`/orchestrate`) — Branching Strategy (`main` + `dev`) + GitHub Actions CI/CD com Testes, Scanner de Vulnerabilidades com Abertura Automática de Issues (não bloqueante), Release Notes SemVer e Publicação no Docker Hub.

---

## 📋 Overview

Estruturar o ciclo de vida Git e automação completa de CI/CD para o repositório independente `mcp-core/`:
1. Criar a branch `dev` a partir de `main` como branch ativa de desenvolvimento.
2. Criar workflow de **Pull Request** (`ci-pr.yml`) executando a suíte completa de testes e validações Go.
3. Criar workflow de **Merge / Entrega Contínua** (`cd-pipeline.yml`) para pushes/merges em `dev` e `main` em 4 estágios encadeados:
   - **Estágio 1 — Segunda Suíte de Testes:** `go vet`, `go test -race -cover`, `go build`.
   - **Estágio 2 — Verificação de Vulnerabilidades (Não Bloqueante):** `Trivy` (filesystem + imagem Docker, severidades `MEDIUM`, `HIGH`, `CRITICAL`) + `govulncheck`; cria automaticamente **GitHub Issues** (1 por vulnerabilidade única, deduplicada) com título da vulnerabilidade e explicação detalhada em português, **sem bloquear o merge ou os próximos estágios**.
   - **Estágio 3 — Release Notes & Versionamento SemVer:** calcula próxima versão SemVer baseada em Conventional Commits (estável `vX.Y.Z` na `main` e pre-release `vX.Y.Z-dev.N` na `dev`, iniciando em `v0.1.0` / `v0.1.0-dev.1`), cria tag e publica GitHub Release com changelog automático.
   - **Estágio 4 — Publicação no Docker Hub:** build e push da imagem `${{ secrets.DOCKERHUB_USERNAME }}/mcp-core` versionada de acordo com a tag da última release (`vX.Y.Z` / `X.Y.Z` + `latest` na `main`; `vX.Y.Z-dev.N` / `X.Y.Z-dev.N` + `dev` na `dev`).

- **Project Type:** `BACKEND` (Go + GitHub Actions CI/CD + Docker Hub)

## Decisions Approved
1. Docker Hub repository: `${{ secrets.DOCKERHUB_USERNAME }}/mcp-core` using secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`, tagged according to the latest release tag.
2. SemVer: `vX.Y.Z` + Docker tag `latest` on `main`; `vX.Y.Z-dev.N` + Docker tag `dev` on `dev`.
3. Vulnerability Issues: 1 GitHub Issue per unique vulnerability (`MEDIUM`, `HIGH`, `CRITICAL`), deduplicated against already-open issues.

## Fluxo do Pipeline

```mermaid
flowchart TD
    PR["Pull Request -> dev ou main"] --> CI["ci-pr.yml\ngo vet + go test -race + go build"]

    Merge["Merge / Push -> dev ou main"] --> T2["Job 1: test-suite\ngo vet + go test -race + go build"]
    T2 -->|Sucesso| Vuln["Job 2: vulnerability-scan\nTrivy (fs + image) + govulncheck\n(Não bloqueante)"]
    Vuln -->|Achou MEDIUM+| Issue["Cria GitHub Issue\n(Deduplicada + Explicação em PT-BR)"]
    Vuln -->|Sempre avança| Rel["Job 3: release-semver\nCalcula SemVer + Tag + GitHub Release Notes"]
    Rel --> Docker["Job 4: docker-publish\nBuild & Push no Docker Hub com tag da release"]
```

## Entregáveis & Agentes

| ID | Task | Agent | Entregável |
| :--- | :--- | :--- | :--- |
| **T1** | Branch `dev`, `ci-pr.yml`, `cd-pipeline.yml`, `semver_release.mjs` | `devops-engineer` | `.github/workflows/*.yml`, `.github/scripts/semver_release.mjs` |
| **T2** | Scanner Trivy + `govulncheck`, abertura automática de Issues e hardening de `permissions`/Dockerfile | `security-auditor` | `.github/scripts/create_vuln_issues.mjs`, `Dockerfile` (non-root) |
| **T3** | Testes unitários Node (`node:test`), validação YAML, `go vet`/`go test`/`go build` e scripts de auditoria | `test-engineer` | `.github/scripts/*.test.mjs`, relatório de verificação |
