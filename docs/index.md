# STK dokumentation

STK är Sundsvalls Tennisklubbs bokningsöversikt och lunchsida.

## Översikt

- Appen visar bokningar, konflikter och en publik lunchsida.
- Kommunens bokningar speglas till MATCHi.
- Konflikter mellan kommunens och medlemmars bokningar hanteras i en konfliktkö.

## Arkitektur

- Webb: `src/nuxt` (Nuxt).
- API: `src/go` (Go) och `src/rust` (Rust).
- Databas: PostgreSQL i namespace `stk`.
- Bakgrundsjobb: `matchi-sync` och `matchi-verify`.

## Deploy

- Manifests: `environments/base` och `environments/prod`.
- Flux-kustomization: `stk` med path `environments/prod`.
- CI: `.github/workflows/ci.yaml` bygger images och uppdaterar `environments/prod/kustomization.yaml`.
- URL: `https://stk.simonbrundin.com`.
- OIDC-skydd med SecurityPolicy och publik route `/lunch`.

## Utveckling

- Se `AGENTS.md` för arkitektur, kommandon och regler.

## Länkar

- [Runbook](runbook.md)
- [README](../README.md)
- [AGENTS.md](../AGENTS.md)
