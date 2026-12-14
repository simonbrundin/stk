# Neon som dev-databas

Dev-miljön har **ingen Postgres i klustret**. `tilt up` deployar i stället
API:erna mot Neon (Lakebase Postgres, EU-regionen).

## Filer

| Fil                 | Gitignoras | Beskrivning                                   |
| ------------------- | ---------- | ---------------------------------------------- |
| `neon.env`          | Ja         | Anslutningssträngar (skälligheter)             |
| `neon.env.example`  | Nej        | Mall - kopiera till `neon.env`                 |
| `kustomization.yaml`| Nej        | Genererar Secreten `repo-template-db-neon`     |
| `seeds-job.yaml`    | Nej        | Job som kör `seeds.sql` mot Neon               |

Neon-projektet **STK** har en branch, `dev`, som bara används av dev-miljön.
Prod använder CNPG i klustret - det finns alltså ingen delad
"production"-branch i Neon att vara rädd om.

## Secretens nycklar

| Nyckel                | Endpoint          | Används av                    |
| --------------------- | ----------------- | ----------------------------- |
| `DATABASE_URL`        | poolad (`-pooler`)| Appens databasanslutning      |
| `DATABASE_URL_UNPOOLED` | direkt          | psql, migrationer             |
| `uri`                 | direkt            | Atlas Operator (målsdatabas)  |

`uri` saknar `channel_binding=require` - Atlas använder `lib/pq`, som inte
stöder parametern.

## Steg för att byta databas

1. Skriv `neon.env` (utgångspunkt: `neon.env.example`).
2. Deploya: `tilt up` (eller `kustomize build environments/dev | kubectl apply -f -`).

## Schema

Schemat appliceras av **Atlas Operator** i klustret, mot Neon.
`environments/base/db/schema.sql` är den deklarativa källan - ändra den
filen, inte databasen.

Atlas deployar en egen dev-databas-pod i klustret (`<cr>-atlas-dev-db`)
och diffar schemat mot den. Ingen extra databas behövs på Neon.

### Seed-data

Atlas applicerar bara `schema.sql`. `seeds.sql` ligger i ConfigMap:en
`repo-template-db-schema` men körs av Jobben `db-seeds` (`seeds-job.yaml`),
som väntar tills Atlas har skapat tabellerna. Seeds är idempotenta, så
Jobben kan köras om utan att rader dubblas. Prod-overlayn tar bort
`seeds.sql` ur ConfigMap:en och har ingen Job - ingen seed-data hamnar i prod.

## pgAdmin

`../pgadmin/pgadmin-neon-values.yaml` genereras ur `neon.env` av
`./sync-neon-env.sh` och innehåller servernsdefinitionen (med lösenord).
Filen gitignoras.
