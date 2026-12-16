# Runbook: stk

Sundsvalls Tennisklubbs bokningsöversikt och lunchsida.

| | |
|---|---|
| URL | <https://stk.simonbrundin.com> (lunchsidan på `/lunch`) |
| Namespace | `stk` |
| Flux-kustomization | `stk` i `flux-system` (källa: `github.com/simonbrundin/stk`) |
| Manifests | `environments/prod` (bas i `environments/base`) |
| CI | `.github/workflows/ci.yaml` |

## Vad tjänsten gör

Tre deploymenter och två CronJobs i namespace `stk`:

- `nuxt-app` (1 replika) - Nuxt-appen på port 80. HTTPRoute `app` tar `/` via
  `simons-gateway` i namespace `envoy`, med `timeouts.request: 180s` eftersom
  MATCHi-jämförelser och bokningar kan ta uppemot en minut.
- `go-api` (1 replika, port 8080) - API:t, service `go-api-service`.
- `rust-api` (1 replika, port 8080) - Rust-API, health `/health`, service
  `rust-api-service`.
- `matchi-sync` (CronJob, `*/15 * * * *`) och `matchi-verify` (CronJob,
  `0 3 * * *`) kör `/sync`-binären för MATCHi-synk och verifiering.

Appen är OIDC-skyddad av SecurityPolicy `stk-oidc` mot Zitadel
(`https://auth.simonbrundin.com`, redirect
`https://stk.simonbrundin.com/oauth2/callback`), med undantag för den publika
`/lunch`-rutten (HTTPRoute `lunch` utan SecurityPolicy, plus statiska filer
`/_nuxt`, `/fonts`, `/images` och `/favicon.ico`).

## Deploy

Push till `main` triggar `.github/workflows/ci.yaml`:

1. Bygger och publicerar tre images (`nuxt-app`, `go-api`, `rust-api`) till GHCR
   (`ghcr.io/simonbrundin/stk-<komponent>:<sha>`). Obs: `platforms: linux/amd64`.
2. Committar nya image-taggar i `environments/prod/kustomization.yaml`
   (`images[].newTag`) till `main`.
3. Flux kustomization `stk` (beroende på `bootstrap`) deployar.

```bash
flux get kustomization stk --context admin@cluster1
kubectl --context admin@cluster1 -n stk get deploy,pods,cronjobs
kubectl --context admin@cluster1 -n stk logs deploy/nuxt-app --tail=100
kubectl --context admin@cluster1 -n stk logs deploy/go-api --tail=100
kubectl --context admin@cluster1 -n stk logs deploy/rust-api --tail=100

flux reconcile kustomization stk --with-source --context admin@cluster1
```

## Rollback

Sätt föregående image-taggar i `environments/prod/kustomization.yaml` (eller
`git revert` bot-committen) och merga till `main`; Flux rullar deploymenten.
Schemapåverkan rullas tillbaka via git (`environments/base/db/schema.sql`).

## Databas och backup

- CloudNativePG-kluster `stk-db` i namespace `stk`, 1 instans,
  `storageClass: cnpg`, 2 Gi. Databas/ägare `app`.
- Anslutningssträng: secret `stk-db-app` (nyckeln `uri`); `DATABASE_URL` patchas
  in i `go-api` och båda CronJobsen från den secret:en.
- Schema: `environments/base/db/schema.sql` appliceras av AtlasSchema.
  `environments/base/db/seeds.sql` finns för dev men plockas bort ur
  ConfigMap:en i prod. `environments/prod/db/mappings-job.yaml` kör
  `mappings.sql` som Jobbet `db-mappings` (idempotent).
- Backup: `ObjectStore` `stk-db-backups` -> `s3://plan-backups/stk-db` (R2, 30
  dagar). `ScheduledBackup` `stk-db-daily` 02:30 (`"0 30 2 * * *"`). Nycklarna
  ligger i secret `stk-db-backup`.
- Återställning: se `infrastructure/docs/backup-och-aterstallning.md`.

```bash
kubectl --context admin@cluster1 -n stk get clusters.postgresql.cnpg.io
kubectl --context admin@cluster1 -n stk get jobs
kubectl --context admin@cluster1 -n stk get objectstores,scheduledbackups
```

## E-post och hemligheter

Utgående mail går via Stalwart i klustret:
`MAIL_SMTP_ADDR=stalwart-stalwart.stalwart.svc.cluster.local:465`
(`MAIL_ENABLED=true`), kopierat till `go-api` och båda CronJobsen via patchar i
`environments/prod/kustomization.yaml`.

SOPS-krypterade filer i `environments/prod/secrets/` (Flux dekrypterar med
`sops-age`); klartext ligger i 1Password.

| Secret | Innehåll (namn) |
|---|---|
| `go-api-secrets` | `MATCHI_USERNAME`, `MATCHI_PASSWORD`, `MATCHI_TOTP_SECRET`, `MAIL_USERNAME`, `MAIL_PASSWORD` |
| `oidc` | Zitadel-klientens client-id/hemlighet (secret `stk-oidc-client`) |
| `db-backup` | `ACCESS_KEY_ID`, `ACCESS_SECRET_KEY` för R2 |

## Felsökning

- **MATCHi-synken misslyckas:** CronJobsen `matchi-sync`/`matchi-verify` använder
  `go-api`-imagen och läser `go-api-secrets` samt `stk-db-app`. Kolla
  `kubectl -n stk get jobs,pods` och loggarna för senaste jobbet.
- **Bokning/jämförelse timeout:** HTTPRoute `app` har 180 s request-timeout;
  långsamma MATCHi-anrop syns i `go-api`-loggen.
- **`/lunch` kräver inloggning eller saknar assets:** kontrollera HTTPRoute
  `lunch` (exakta matchningar `/lunch`, `/_nuxt`, `/fonts`, `/images`,
  `/favicon.ico`) och att SecurityPolicy `stk-oidc` bara gäller HTTPRoute `app`.
- **Mail skickas inte:** verifiera `MAIL_SMTP_ADDR` och att Stalwart-podden i
  namespace `stalwart` svarar på port 465.
- **Lunchsidan på GitHub Pages:** publiceras separat via `.github/workflows/pages.yaml`
  (`scripts/trigger-lunch-deploy.sh`) och speglas live på `/lunch`.
- **Arkitektur:** CI bygger `linux/amd64`; poddarna körs på `worker-9` (amd64).
  En podd på en arm64-nod ger `exec format error`.

## Eskalering

Ägare: `simonbrundin`. Tier: 2. Se tjänstens sida i katalogen för status och
beroenden.
