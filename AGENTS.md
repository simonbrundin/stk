# Arkitektur

## Översikt

```
┌─────────────┐     ┌─────────────┐     ┌─────────────┐
│   Browser   │────▶│  Nuxt SPA   │────▶│   Go API    │
│             │◀────│             │◀────│             │
└─────────────┘     └─────────────┘     └──────┬──────┘
                                                │
                                                ▼
                                        ┌─────────────┐
                                        │  PostgreSQL │
                                        └─────────────┘
```

## Stack

| Lager        | Teknologi    | Docker Image        | Port | Syfte                     |
| ------------ | ------------ | ------------------- | ---- | ------------------------- |
| **Frontend** | Nuxt 3 (SPA) | `nginx:alpine`      | 80   | Interface, statiska filer |
| **API**      | Go + Gin     | `gcr.io/distroless` | 8080 | REST API, affärslogik     |
| **CLI**      | Go           | Lokal binär         | -    | Utvecklingsverktyg        |
| **Databas**  | PostgreSQL   | CNPG                | 5432 | Data-lagring (Kubernetes) |
| **Schema**   | Atlas        | Operator            | -    | Schema-migration (K8s)    |

## Kommunikation

### Arkitektur

Nuxt och Go API kommunicerar via nginx proxy för att undvika CORS och hårdkodade portar:

```
┌─────────────────────────────────────────────────────────────┐
│                     Kubernetes Cluster                       │
│                                                             │
│   ┌─────────────┐       ┌─────────────┐       ┌─────────┐  │
│   │  Nuxt SPA   │──────▶│   nginx    │──────▶│ Go API  │  │
│   │  (nginx)   │ /api/ │   proxy    │       │  :8080  │  │
│   └─────────────┘       └─────────────┘       └─────────┘  │
│         │                     │                     │       │
│         │                     │                     │       │
│         ▼                     ▼                     ▼       │
│   Browser hämta         proxy /api/           Go binary   │
│   statiska filer       till :8080             /health     │
└─────────────────────────────────────────────────────────────┘
```

### Varför nginx proxy?

| Problem                    | Lösning                             |
| -------------------------- | ----------------------------------- |
| CORS vid cross-origin      | Alla anrop är same-origin via nginx |
| Hårdkodade portar          | Relative URLs (`/api/health`)       |
| Olika portar i dev vs prod | Samma kod, nginx sköter routing     |

### Implementation

**Nuxt** - använder relativ URL:

```typescript
const response = await fetch("/api/health");
```

**nginx** - proxy config i Dockerfile:

```nginx
location /api/ {
    proxy_pass http://go-api-service:8080/;
}
```

**Resultat:**

- `localhost:9998/api/health` → nginx → `go-api-service:8080/health`
- Ingen CORS behövs
- Inga hårdkodade portar

## API Dokumentation (OpenAPI + Scalar)

Go API använder OpenAPI 2.0-specifikation med **Scalar UI** för interaktiv dokumentation:

| Endpoint                | Beskrivning              |
| ---------------------- | ------------------------ |
| `/docs/*any`           | Scalar UI (mörkt tema)   |
| `/docs/openapi.json`   | OpenAPI specifikation     |

### Implementation

Projektet använder:
- **swaggo/swag** - Genererar OpenAPI-specifikation från Go-anmärkningar
- **PeterTakahashi/gin-openapi** - Serverar Scalar UI

Konfigurationen i `main.go`:

```go
import (
    openapiui "github.com/PeterTakahashi/gin-openapi/openapiui"
)

r.GET("/docs/*any", openapiui.WrapHandler(openapiui.Config{
    SpecURL:      "/docs/openapi.json",
    Title:        "Repo Template API",
    Theme:        "dark",
}))
```

Miljövariabler:
- `DOCS_PATH` - Sökväg till swagger.json (default: `./cmd/api/docs/swagger.json`)
- `API_HOST` - Host att använda i OpenAPI-spec (sätts automatiskt i produktion)

### Lägga till dokumentation till en endpoint

Alla endpoints som ska synas i Scalar-dokumentationen måste ha swaggo-anmärkningar direkt ovanför handler-funktionen:

```go
// @Summary		Health check
// @Description	Returns the health status of the API
// @Tags			health
// @Produce		json
// @Success		200	{object}	map[string]interface{}
// @Router		/health [get]
r.GET("/health", func(c *gin.Context) {
    c.JSON(http.StatusOK, gin.H{"status": "ok"})
})
```

### Obligatoriska anmärkningar

| Anmärkning                  | Beskrivning                                 | Obligatorisk |
| --------------------------- | ------------------------------------------- | ------------ |
| `@Summary`                  | Kort beskrivning av operationen             | Ja           |
| `@Description`              | Utökad beskrivning                          | Nej          |
| `@Tags`                     | Grupp/ kategori (visas som flikar i Scalar) | Ja           |
| `@Router`                   | URL-mappning och HTTP-metod                 | Ja           |
| `@Success` eller `@Failure` | Response-specifikation                      | Ja           |

### HTTP-metod

Swaggo använder **endast `@Router`** för att ange HTTP-metod (ingen separat @Get/@Post etc). Metoden anges i hakparentes i Router-anmärkningen.

### Router-anmärkning

```go
// @Router		/endpoint [method]
```

Exempel:

```go
// @Router /users [get]
// @Router /users [post]
// @Router /users/{id} [get]
// @Router /users/{id} [put]
// @Router /users/{id} [delete]
```

### Response-specifikation

```go
// @Success		200	{object}	ModelName
// @Success		200	{array}	ModelName
// @Success		200	{object}	ResponseWrapper	"Beskrivning"
// @Failure		400	{object}	ErrorResponse
// @Failure		500	{object}	map[string]interface{}
```

Format: `{status_code}	{type}	{model_or_type}	"description"`

Typer: `object`, `array`, `string`, `integer`, `boolean`

### Path- och Query-parametrar

Format: `@Param name type dataType required "comment"`

```go
// @Param id     path     int      true  "User ID"
// @Param limit  query    int      false "Max results"        default(10)
// @Param filter query    string   false "Filter expression"
// @Param page   query    int      false "Page number"        minimum(1)
// @Param tags   query    []string false "Tags to filter by"  collectionFormat(multi)
```

**Param type** (var parametern kommer ifrån): `query`, `path`, `header`, `body`, `formData`

**Data type**: `string`, `int`, `integer`, `bool`, `boolean`, `array`, `file`

**Attributes**: `default(value)`, `minimum(n)`, `maximum(n)`, `minLength(n)`, `maxLength(n)`, `Enums(A,B,C)`, `Format(email)`

### Request body

```go
// @Accept		json
// @Param		body	body	CreateUserRequest	true	"User data"
```

### Model-definitioner

Definiera request/response-modeller som Go-structs med anmärkningar:

```go
// UserResponse är svaret för en användare
// @Description	User information with computed fields
type UserResponse struct {
    // @Description	Unik identifierare
    // @Example		123
    ID        int64  `json:"id"`

    // @Description	Användarens e-postadress
    // @Example		user@example.com
    Email     string `json:"email"`

    // @Description	Visningsnamn
    // @Example		Anna Svensson
    Name      string `json:"name"`

    // @Description	Skapad tidpunkt (ISO 8601)
    // @Example		2024-01-15T10:30:00Z
    CreatedAt string `json:"created_at"`
}

// CreateUserRequest är request-body för att skapa en användare
type CreateUserRequest struct {
    // @Description	E-postadress (unik)
    // @Example		newuser@example.com
    Email string `json:"email" binding:"required,email"`

    // @Description	Namn
    // @Example		Ny Användare
    Name  string `json:"name" binding:"required,min=2"`
}

// OBS: Swaggo läser validation-regler från Gin's `binding:"..."` taggar.
// Exempel: `binding:"required,email"`, `binding:"required,min=2,max=100"`
// Läs mer: https://pkg.go.dev/github.com/swaggo/swag#ModelDefinition

// ErrorResponse är standard-felsvar
type ErrorResponse struct {
    // @Description	Felkod
    // @Example		validation_error
    Code    string `json:"code"`

    // @Description	Felmeddelande
    // @Example		Invalid email format
    Message string `json:"message"`
}
```

### Fullständigt endpoint-exempel

```go
package handlers

import (
    "net/http"

    "github.com/gin-gonic/gin"
)

// GetUsers godoc
// @Summary		Hämta alla användare
// @Description	Returnerar en paginerad lista med alla användare i systemet
// @Tags			users
// @Accept		json
// @Produce		json
// @Param		page	query	int		false	"Sidnummer"		default(1)
// @Param		limit	query	int		false	"Resultat per sida"	default(20)
// @Param		search	query	string	false	"Sökfilter"
// @Success		200	{object}	UsersResponse
// @Failure		400	{object}	ErrorResponse
// @Failure		500	{object}	ErrorResponse
// @Router		/users [get]
func GetUsers(c *gin.Context) {
    // ... handler implementation
}

// GetUser godoc
// @Summary		Hämta en användare
// @Description	Returnerar en specifik användare baserat på ID
// @Tags			users
// @Accept		json
// @Produce		json
// @Param		id	path		int		true	"Användar-ID"
// @Success		200	{object}	UserResponse
// @Failure		404	{object}	ErrorResponse
// @Failure		500	{object}	ErrorResponse
// @Router		/users/{id} [get]
func GetUser(c *gin.Context) {
    // ... handler implementation
}

// CreateUser godoc
// @Summary		Skapa ny användare
// @Description	Skapar en ny användare med angiven e-post och namn
// @Tags			users
// @Accept		json
// @Produce		json
// @Param		body	body	CreateUserRequest	true	"Användardata"
// @Success		201	{object}	UserResponse
// @Failure		400	{object}	ErrorResponse	"Valideringsfel"
// @Failure		409	{object}	ErrorResponse	"E-post redan registrerad"
// @Failure		500	{object}	ErrorResponse
// @Router		/users [post]
func CreateUser(c *gin.Context) {
    // ... handler implementation
}

// DeleteUser godoc
// @Summary		Ta bort användare
// @Description	Tar bort en användare permanent
// @Tags			users
// @Accept		json
// @Produce		json
// @Param		id	path		int		true	"Användar-ID"
// @Success		204	"Ingen content"
// @Failure		404	{object}	ErrorResponse
// @Failure		500	{object}	ErrorResponse
// @Router		/users/{id} [delete]
func DeleteUser(c *gin.Context) {
    // ... handler implementation
}
```

### Registrera handlers i main.go

Projektet använder `SpecProvider` för att läsa OpenAPI-specifikation direkt från fil istället för att importera `docs`-paketet:

```go
package main

import (
    "encoding/json"
    "net/http"
    "os"
    "strings"
    "time"

    openapiui "github.com/PeterTakahashi/gin-openapi/openapiui"
    "github.com/gin-contrib/cors"
    "github.com/gin-gonic/gin"
)

// @title           Repo Template API
// @version         1.0
// @description     API för STK
// @BasePath        /

func getDocsPath() string {
    if path := os.Getenv("DOCS_PATH"); path != "" {
        return path
    }
    return "./cmd/api/docs/swagger.json"
}

func readSwaggerSpec() ([]byte, error) {
    return os.ReadFile(getDocsPath())
}

func withHost(specJSON []byte, host string) ([]byte, error) {
    var spec map[string]interface{}
    if err := json.Unmarshal(specJSON, &spec); err != nil {
        return nil, err
    }
    if host == "" {
        delete(spec, "host")
    } else {
        spec["host"] = host
    }
    return json.Marshal(spec)
}

func main() {
    r := gin.Default()

    // CORS - endast om CORS_ORIGINS är satt
    corsOrigins := os.Getenv("CORS_ORIGINS")
    if corsOrigins != "" {
        corsConfig := cors.Config{
            AllowMethods:  []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
            AllowHeaders:  []string{"Origin", "Content-Type", "Accept", "Authorization"},
            ExposeHeaders: []string{"Content-Length"},
        }
        if corsOrigins == "*" {
            corsConfig.AllowAllOrigins = true
        } else {
            corsConfig.AllowOrigins = strings.Split(corsOrigins, ",")
        }
        r.Use(cors.New(corsConfig))
    }

    // Scalar UI på /docs/*any
    r.GET("/docs/*any", openapiui.WrapHandler(openapiui.Config{
        SpecURL: "/docs/openapi.json",
        SpecProvider: func() ([]byte, error) {
            host := os.Getenv("API_HOST")
            spec, err := readSwaggerSpec()
            if err != nil {
                return nil, err
            }
            return withHost(spec, host)
        },
        Title: "Repo Template API",
        Theme: "dark",
    }))

    // Health check
    // @Summary     Health check
    // @Description Returns the health status of the API
    // @Tags        health
    // @Produce     json
    // @Success     200 {object} map[string]interface{}
    // @Router      /health [get]
    r.GET("/health", func(c *gin.Context) {
        c.JSON(http.StatusOK, gin.H{
            "status":    "ok",
            "version":   os.Getenv("APP_VERSION"),
            "timestamp": time.Now().UTC().Format(time.RFC3339),
        })
    })

    // Din API routes här:
    // r.GET("/api/users", ...)
    // r.POST("/api/users", ...)

    port := os.Getenv("PORT")
    if port == "" || !strings.HasPrefix(port, ":") {
        if port == "" {
            port = "8080"
        }
        port = ":" + port
    }
    r.Run(port)
}
```

**Miljövariabler:**
- `CORS_ORIGINS` - CORS-origins ("*" för alla, kommaseparerad för specifika)
- `DOCS_PATH` - Sökväg till swagger.json (default: `./cmd/api/docs/swagger.json`)
- `API_HOST` - Host att använda i OpenAPI-spec
- `PORT` - Port att lyssna på (default: 8080)
- `APP_VERSION` - Version att visa i /health

### Generera OpenAPI-spec

```bash
# Lokalt
cd src/go && swag init -g cmd/api/main.go -o cmd/api/docs --parseFuncBody

# I Docker (automatiskt under build)
```

### Docker

OpenAPI-spec genereras i separat Docker-stage och kopieras till `/app/docs/`.

```dockerfile
# =============================================================================
# Stage 1: Generate OpenAPI docs with swag
# =============================================================================
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS swag

RUN apk add --no-cache go git && \
    go install github.com/swaggo/swag/cmd/swag@v1.16.6 && \
    mv $(go env GOPATH)/bin/swag /usr/local/bin/

WORKDIR /build
COPY . .
RUN swag init -g cmd/api/main.go -o cmd/api/docs --parseFuncBody --quiet

# =============================================================================
# Stage 2: Builder
# =============================================================================
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

ENV GOTOOLCHAIN=auto CGO_ENABLED=0

RUN apk add --no-cache git ca-certificates tzdata
WORKDIR /build

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

ARG TARGETOS
ARG TARGETARCH

COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags="-s -w" -trimpath -o /api ./cmd/api

# =============================================================================
# Stage 3: Runtime - distroless
# =============================================================================
FROM gcr.io/distroless/static-debian12:nonroot AS runtime

COPY --from=builder /api /api
COPY --from=swag /build/cmd/api/docs /app/docs

ENV DOCS_PATH=/app/docs/swagger.json
USER nonroot

EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -q --spider http://localhost:8080/health

ENTRYPOINT ["/api"]
```

## Kataloger

```
src/
├── nuxt/              # Frontend (Nuxt SPA)
│   ├── app/           # Vue-komponenter, pages, routing
│   ├── nuxt.config.ts # SPA-konfiguration
│   └── Dockerfile     # Multi-stage: dev + nginx-prod
│
└── go/                # Backend (Go API)
    ├── cmd/
    │   ├── api/       # REST API entry point
    │   │   └── docs/   # Genererad OpenAPI-spec (swag)
    │   └── cli/       # CLI + TUI (counter-demo)
    ├── internal/      # Intern logik
    │   └── counter/   # Counter domain (exempel)
    ├── go.mod         # Go dependencies
    └── Dockerfile     # Multi-stage: distroless runtime
│
└── rust/              # Backend (Rust API)
    ├── src/
    │   ├── main.rs    # Entry point + graceful shutdown
    │   ├── lib.rs     # build_app() – router som används av testerna
    │   ├── config.rs  # Env-var-konfiguration
    │   ├── openapi.rs # OpenAPI-metadata (utoipa)
    │   ├── docs.rs    # Scalar UI
    │   └── routes/    # Endpoints (health, greeting)
    ├── tests/         # Integrationstester
    ├── Cargo.toml     # Cargo dependencies
    └── Dockerfile     # Multi-stage: musl-static → distroless

environments/
├── base/              # Gemensamma manifests
│   ├── db/
│   │   ├── schema.sql         # Databas-schema
│   │   └── atlas-schema.yaml  # Atlas Schema CRD
│   ├── go-api-deployment.yaml
│   ├── rust-api-deployment.yaml
│   └── nuxt-deployment.yaml
└── [dev|pr|prod]/    # Miljö-specifika overrides
```

## Kommunikation

### Frontend → API

```typescript
// Använder runtimeConfig
const config = useRuntimeConfig();
const data = await fetch(`${config.public.apiBase}/endpoint`);
```

### API → PostgreSQL

```go
// Standard database/sql med pq-drivrutin
db, _ := sql.Open("postgres", os.Getenv("DATABASE_URL"))
```

## Miljövariabler

| Variabel               | Nuxt | Go  | Beskrivning                  |
| ---------------------- | ---- | --- | ---------------------------- |
| `DATABASE_URL`         | -    | ✅  | PostgreSQL connection string |
| `NUXT_PUBLIC_API_BASE` | ✅   | -   | URL till Go API              |
| `API_PROXY_TARGET`     | ✅   | -   | Dev-proxy för `/api/` mot Go API:t (default: `http://localhost:8080`) |
| `PORT`                 | -    | ✅  | API port (default: 8080)     |
| `ACTORSMARTBOOK_BASE_URL` | - | ✅  | Kommunens bokningssystem (default: `https://sundsvall.actorsmartbook.se`) |
| `ACTORSMARTBOOK_RESOURCE_FILTER` | - | ✅ | Resurser (hallar/banor) som hämtas (default: `628,629,630,631,632,751,633,634,635,636,637`) |
| `MATCHI_BASE_URL` | - | ✅ | MATCHi (default: `https://www.matchi.se`) |
| `MATCHI_USERNAME` | - | ✅ | MATCHi-användare (hemligt, i `go-api-secrets`) |
| `MATCHI_PASSWORD` | - | ✅ | MATCHi-lösenord (hemligt, i `go-api-secrets`) |
| `MATCHI_TOTP_SECRET` | - | ✅ | Base32-hemligheten bakom kontots engångskod (hemligt, i `go-api-secrets`) |
| `MATCHI_LINK_CUSTOMER_ID` | - | ✅ | MATCHi-kundnummer för bokningar via "Boka i MATCHi" (default: `7067`) |
| `SYNC_DAYS` | - | ✅ | Hur många dagar som speglas (default: `21`) |
| `SYNC_ORGANIZATION_FILTER` | - | ✅ | Regex som filtrerar vilka bokningar som speglas (tomt = alla) |
| `SYNC_REMOVE_ORPHANS` | - | ✅ | `true` avbokar bokningar som försvunnit från det kommunala systemet (default: `false`) |
| `SYNC_DRY_RUN` | - | ✅ | `true` rapporterar bara vad som skulle göras - varken MATCHi eller databasen rörs (default: `false`, men `true` i dev) |
| `MAIL_SMTP_ADDR` | - | ✅ | SMTP-server för konfliktnotiser (Stalwart, `:465` med implicit TLS) |
| `MAIL_USERNAME` / `MAIL_PASSWORD` | - | ✅ | SMTP-konto (hemligt, i `go-api-secrets`) |
| `MAIL_FROM` | - | ✅ | Avsändare, t.ex. `Baldershallen <simon@simonbrundin.com>` |
| `MAIL_REPLY_TO` | - | ✅ | Svar ska gå till `info@baldershallen.se` |
| `MAIL_TO` | - | ✅ | Mottagare, kommaseparerad |
| `MAIL_INSECURE_TLS` | - | ✅ | `true` accepterar Stalwarts självsignerade certifikat |
| `MAIL_BASE_URL` | - | ✅ | Adress till appen, används för länken i mejlet |

### Kommunens bokningssystem (Actor Smartbook)

Go API har en klient mot Sundsvalls kommuns bokningssystem:

| Endpoint                              | Beskrivning                                        |
| ------------------------------------- | -------------------------------------------------- |
| `GET /actorsmartbook/appointments`    | Bokningar i en period (`from`/`to`, max 31 dagar)  |

`from`/`to` accepterar RFC3339 (`2026-11-02T18:00:00+01:00`), datum
(`2026-11-02`) och relativa uttryck (`now`, `today`, `now+7d`, `now-1d`).
Övre gränsen för en period är 31 dagar.

Tidsformatet i kommunens API (`/Date(1793642400000)/`) kodar **lokal väggklocka
som UTC** (`TimeZoneOffset: 0`). Klienten tolkar därför UTC-komponenterna som
tid i `Europe/Stockholm`, vilket gör att DST-övergångar hanteras korrekt.

Kommunens JSON-parser kräver eskapade snedstreck i datumsträngen
(`"\/Date(...)\/"`). Klienten serialiserar därför datum med en egen
`MarshalJSON` - `encoding/json` rå-formatet (`"/Date(...)/"`) ger HTTP 500.

## MATCHi-integration

STK speglar bokningar från Sundsvalls kommuns bokningssystem (Actor
Smartbook) till MATCHi, där klubbens medlemmar bokar banor.

```
┌────────────────────┐   ┌─────────────────────┐   ┌──────────────────┐
│ Actor Smartbook    │──▶│ Go API / sync       │──▶│ MATCHi           │
│ (kommunens system) │   │ + PostgreSQL/Neon   │   │ (banor + bokning)│
└────────────────────┘   └─────────────────────┘   └──────────────────┘
```

### Endpoints

| Endpoint                    | Beskrivning                                          |
| --------------------------- | ---------------------------------------------------- |
| `GET /matchi/slots`         | Lediga och bokade slotter per bana och dag           |
| `GET /matchi/bookings`      | Skrivläsande jämförelse: kommunbokningar som även är bokade i MATCHi |
| `POST /matchi/bookings`     | Boka en bana                                         |
| `POST /matchi/bookings/move`| Flytta en bokning                                    |
| `POST /matchi/bookings/cancel` | Avboka en bokning; kommunbokningar markeras manuellt avbokade |
| `POST /matchi/bookings/link`| Boka en kommunbokning i MATCHi och spara kopplingen  |
| `GET /bookings`             | Lokal spegel av synkade bokningar                    |
| `GET/POST /court-mappings`  | Koppling kommunresurs ↔ MATCHi-bana                   |
| `POST /sync`                | Kör en synkronisering manuellt                       |

### Anläggningen i MATCHi

MATCHi-kontot som används är **Baldershallen** (`facility id 531`), så
schemat som läses via `/facility/booking/index` gäller den anläggningen.
Anläggningen behöver alltså inte väljas i klienten - sessionen är redan
kopplad till den.

### Inloggning

MATCHi saknar officiellt admin-API, så klienten loggar in via Keycloak och
använder MATCHis egna formulär (`/facility/booking/...`). Sessionen återanvänds
i 30 minuter.

**Kontot kräver engångskod (2FA).** Efter lösenordet svarar Keycloak med
`login-otp.ftl`, och klienten räknar då fram koden ur `MATCHI_TOTP_SECRET`
(RFC 6238, SHA-1, 6 siffror, 30 s) och postar den till sidans `loginAction`.
Utan hemligheten avbryts inloggningen med ett tydligt fel i stället för att
skicka fel lösenord upprepade gånger.

Keycloaks `session_code` kan innehålla tecken som `_` och `.`. Klienten fångar
därför parametervärdena med en generell teckenklass - en strikt alfanumerisk
klass kapar värdet och gör att inloggningen intermittent misslyckas.

### Avbokning och återbetalning

MATCHis avbokningsformulär erbjuder tre val för `refundOption`:

| Värde | Betydelse |
| ----- | --------- |
| `FULL_REFUND` | Avboka och ge full återbetalning |
| `CUSTOMER_PAYS_FEE` | Full återbetalning, men kunden betalar serviceavgift |
| `NO_REFUND` | Avboka utan återbetalning |

`matchi.Cancel(ctx, slotIDs, refund)` använder `FULL_REFUND` när `refund` är
satt och `NO_REFUND` annars. `sendNotification` är alltid `false` - medlemmen
kontaktas manuellt.

### Manuell avbokning via stk

`/bookings` har knappen **"Avboka i MATCHi"** i detaljvyn för alla bokade
block. Avbokas en kommunbokning skickar klienten även med `appointment_id`
och `matchi_court_id` till `POST /matchi/bookings/cancel`. Efter att
MATCHi-avbokningen lyckats sätter API:t `bookings.status = manually_cancelled`
och loggar `manually_cancelled` i `change_log` med den inloggade användaren.
Personalens mejl (samma SMTP-inställningar som konfliktnotiserna) får ett
meddelande om avbokningen.

Spärren gäller **bara den avbokade tiden** (samma start- och sluttid):

- Synkroniseringen hoppar över raden så länge kommunens tid är oförändrad
  (både i ändringsloopen och i den dagliga avstämningen).
- Flyttar kommunen bokningen till en ny tid synkas den nya tiden normalt och
  statusen blir `synced` igen.
- Raden får ligga kvar även om kommunbokningen försvinner; `handleOrphans`
  hoppar över den.
- I `/bookings` visas bokningen som ett gult streckat block med etiketten
  **"Manuellt avbokad"** (detaljvyn visar typen). Knappen **"Boka i MATCHi"**
  finns kvar och bokar tillbaka tiden.

Avbokningar som görs **direkt i MATCHis eget gränssnitt** upptäcks av den
dagliga avstämningen: när en synkad bokning saknas i MATCHi markeras den som
`manually_cancelled` (samma spärr som en avbokning via stk), loggas som
`manually_cancelled` i `change_log` och personalen får ett mejl. Bokningen
visas som **"Manuellt avbokad"** och bokas inte tillbaka vid kommande
synkroniseringar. Ändringsloopen varje 15 min läser inte MATCHi för
oförändrade bokningar, så upptäckten sker vid den dagliga avstämningen.

### Tidsnormalisering

Starttid avrundas **nedåt** till närmaste halvtimme och sluttid **uppåt**, så
att en bokning aldrig blir kortare än den kommunala bokningen.

### Dagsvyn på `/bookings`

`/bookings` visar **ett dygn i taget** och **en rad per bana**: välj datum
med ‹ ›, datumfältet eller "Idag". Schemat läses från MATCHi
(`GET /matchi/slots?date=`) och kommunens bokningar från Actor Smartbook för
samma dygn.

| Färg | Betyder |
| ---- | ------- |
| Grön | Kommunbokning som är speglad i MATCHi (`bookings.status = synced`) |
| Gul (streckad) | Kommunbokning som ännu **inte** är bokad i MATCHi (etiketten visar **Manuellt avbokad** om den avbokats via stk) |
| Grå | Medlemsbokning - etiketten är kundens namn |
| Röd | Konflikt: medlemmens bokning ligger i vägen för en kommunbokning |
| Vit | Ledig tid |

Etiketten visar **bara kundens namn** - tiden syns på tidsaxeln och i
verktygstipset. Ett klick på ett block öppnar en detaljvy med bana, tid, typ,
MATCHi-boknings-id, kommunens beskrivning och aktivitet. Escape eller klick
utanför stänger vyn. Detaljvyn för en gul kommunbokning har knappen
**"Boka i MATCHi"**; bara kommunbokningar med en koppling i `court_mappings`,
som ligger i framtiden och som inte har en konflikt kan bokas därifrån.

Kommunbokningarna kopplas till schemat på två sätt:

1. **Exakt** - blockets `booking_id` finns i `bookings.matchi_booking_id`
   (bokningen är skapad av synkroniseringen eller "Boka i MATCHi").
2. **Täckning** - blocket överlappar en kommunbokning på samma mappade bana
   (`court_mappings`). Det gör att kommunens bokningar syns även innan
   synkroniseringen hunnit spara dem, t.ex. i dev där sync går i dry run.

Konflikter matchas mot `conflicts.member_booking_id`, eftersom en konflikt
inte har något `matchi_booking_id` (ingenting bokades).

Bannamnen jämförs normaliserade (`courtKey`): utan skiftläge, extra blanksteg
och en avslutande parentes. MATCHi kallar t.ex. sin sal för `Coworking` medan
kopplingen säger `Coworking (Endast klubben)`, och utan normaliseringen skulle
de bokningarna aldrig matchas mot schemat.

En kommunbokning räknas som **bokad** om `bookings` har en `synced`-rad för
den vars `matchi_booking_id` finns i dygnets schema, eller om en bokad tid på
den mappade banan överlappar den. Det är samma test som avgör om blocket blir
grönt eller gult, så dagsvyn och schemat kan inte säga olika saker.

Kommunbokningar som **inte** är bokade i MATCHi ritas som **gula, streckade
block** på sin banas rad i schemat (och på en egen rad när resursen saknar
koppling i `court_mappings`). Det finns alltså ingen lista under schemat -
allt syns i dagsvyn. Är bokningen manuellt avbokad via stk står
**"Manuellt avbokad"** i etiketten och i detaljvyns typfält; knappen
**"Boka i MATCHi"** kan boka tillbaka den.

> **Perioden:** kommunens API kräver `to > from`, så dygnet hämtas som
> `[datum 00:00, nästa dygn 00:00)`. Ett anrop med `from == to` ger HTTP 400.

> **Kostnad:** schemat är en stor HTML-sida (~5 s kallt, cachas i 90 s), så
> det läses bara när användaren väljer dygn - inte i en pollning.

`GET /matchi/bookings?from=&to=` finns kvar som **diagnostik**: den läser
MATCHis schema och listar de kommunbokningar som överlappar en bokad slot.
Endpointen är strikt skrivläsande.

### Konflikter

När synkroniseringen ska boka en kommunbokning och MATCHi-tiden redan är
tagen av någon annan returnerar `matchi.Book` en `*matchi.ErrSlotTaken` med
de bokade slotterna. Bokningen sparas då i `bookings` med:

| Fält | Innehåll |
| ---- | -------- |
| `status` | `conflict` |
| `start_time` / `end_time` | kommunens önskade tid |
| `last_error` | vem som ligger i vägen, t.ex. `tiden är bokad i MATCHi på 1. Idrottshall: 18:00-19:00 Anna S. (bokning 4711)` |

**Ingenting avbokas.** Kommunen har förtur, men en medlems bokning får bara
avbokas efter att en anställd godkänt en lösning - och medlemmen kontaktas
alltid manuellt.

En olöst konflikt läses inte om mot MATCHi: så länge kommunens tid är
oförändrad räknas den bara i `conflicts` i synkrapporten. Flyttar kommunen
bokningen prövas den igen.

#### Konfliktkön

Varje konflikt sparas också i tabellen `conflicts` med medlemmens bokning,
ett förslag och en status (`proposed`, `executed`, `notified`, `rejected`,
`resolved`, `failed`).

| Endpoint                        | Beskrivning                                      |
| ------------------------------- | ------------------------------------------------ |
| `GET /conflicts?status=proposed`| kön av konflikter som väntar på beslut            |
| `POST /conflicts/{id}/approve`  | avboka medlemmen, boka kommunen, boka om medlemmen|
| `POST /conflicts/{id}/reject`   | avvisa - ingenting ändras i MATCHi                |
| `POST /conflicts/{id}/notified` | kvittera att medlemmen är kontaktad               |

Förslaget räknas fram ur dygnsschemat som redan lästes (det följer med i
`ErrSlotTaken`), så ingen extra MATCHi-läsning behövs. Reglerna:

1. **Förkorta** på samma bana, om den del som blir kvar är minst 60 min.
2. **Flytta till annan mappad bana** samma tid.
3. **Flytta till annan tid** på samma bana samma dag.
4. Annars `none` - personalen får meddela att tiden inte kan användas.

Ingen lösning får ge kortare speltid än 60 minuter.

Vid godkännande (`ApproveConflict`):

1. schemat läses om och medlemmens bokning avbokas med `FULL_REFUND`
2. kommunens tid bokas
3. medlemmen bokas om enligt förslaget (kräver `member_customer_id`, som
   läses ur MATCHis bokningsformulär när konflikten skapas)

Misslyckas kommunens bokning försöker servern lägga tillbaka medlemmens tid
och markerar konflikten `failed`. Misslyckas bara ombokningen av medlemmen
behålls kommunens bokning (den har förtur) och felet sparas på konflikten.

> **Dev:** `SYNC_DRY_RUN=true` gör att godkännande svarar `409` - ingenting
> skrivs i det skarpa MATCHi-kontot.

#### Mejlnotis

Nya konflikter mejlas till `info@baldershallen.se` via Stalwart i cluster1
(implicit TLS på port 465 - port 587 svarar inte i klustret). Avsändaren är
Stalwart-kontot `simon@simonbrundin.com` med `Reply-To: info@baldershallen.se`.
Certifikatet är självsignerat, därav `MAIL_INSECURE_TLS=true`. Mejlet skickas
en gång per ny konflikt; misslyckas det står `notified_at` tomt och nästa
synk skickar om.

Samma mejluppsättning används för att meddela när en kommunbokning avbokas
manuellt via stk och när den dagliga avstämningen upptäcker att en
kommunbokning avbokats direkt i MATCHi.

### Bokning av en enskild kommunbokning i MATCHi

`POST /matchi/bookings/link` bokar en tid i MATCHi för **en** bokning i det
kommunala systemet och sparar kopplingen mellan dem (i `bookings`, samma tabell
som synkroniseringen använder).

Body:

```json
{
  "appointment_id": 339289,
  "start": "2026-11-07T10:00:00+01:00",
  "end": "2026-11-07T11:30:00+01:00",
  "matchi_court_id": 12486
}
```

Serveraten hämtar bokningen från det kommunala systemet i ett smalt fönster
runtiden och använder **kommunens** tider - klientens tider används bara för
att hitta bokningen. Tiden avrundas till hela och halva timmar, precis som
vid synkroniseringen.

> **Kund:** bokningen görs på `MATCHI_LINK_CUSTOMER_ID` (default `7067`),
> alltså medlemskunden - inte på personalens kund (`matchi.staff_customer_id`,
> "BAB ströbokning", 4129789) som synkroniseringen använder för nya bokningar.

På `/bookings` visas en knapp "Boka i MATCHi" på de bokningar som inte är
bokade i MATCHi, har en koppling i `court_mappings` och ligger i framtiden.
Efter bokningen laddas dygnet om, så raden blir grön direkt.

> **Cache:** schemat från MATCHi cachas i 90 sekunder. Efter en bokning
> töms cachen (`occupancy.Service.Invalidate`), annars skulle den nya
> bokningen synas först efter att cachen gått ut.

> **Tidsgräns:** MATCHis schemasidor är stora, så både jämförelsen och
> bokningen kan ta uppemot en minut. nginx i `src/nuxt/Dockerfile` har därför
> `proxy_read_timeout 180s`.

### Synkronisering

`cmd/sync` körs av två cronjobbs (Europe/Stockholm):

| CronJob | Schema | Vad den gör |
| ------- | ------ | ----------- |
| `matchi-sync` | `*/15 * * * *` | **Ändringsloopen.** Hämtar kommunens bokningar, diffar mot `bookings` och rör bara bokningar som är nya, ändrade eller väntar på retry - MATCHi läses bara för dem. |
| `matchi-verify` | `0 3 * * *` | **Daglig avstämning** över **sex månader** (`SYNC_DAYS=183`). `SYNC_VERIFY_ALL=true` läser om MATCHi även för oförändrade bokningar, så drift (t.ex. en bokning som tagits bort direkt i MATCHi) upptäcks; en bokning som saknas i MATCHi markeras då som manuellt avbokad. |

Väntade MATCHi-konflikter (tiden är redan bokad, ingen slot i schemat eller
schemaavvikelse) hamnar i rapportens `warnings` och gör inte att cronjobbet
misslyckas. Bara tekniska fel (nätverk, inloggning, databas) hamnar i `errors`
och ger exit 1. Färdiga jobb städas efter ett dygn
(`ttlSecondsAfterFinished`).

Uppdelningen är det som gör 15-minutersloopen billig: i normalfallet blir det
noll MATCHi-läsningar, bara ett anrop till kommunens API och en SQL-diff.

Långa perioder hämtas i fönster om högst 31 dygn, eftersom kommunens API
avvisar längre perioder, och varje dygnsschema läses **en gång per körning**
(`Syncer.schedule` cachar per datum i stället för per bokning).

> **Databas:** `cmd/sync` använder `DATABASE_URL_UNPOOLED` när den finns.
> Neon:s poolade endpoint (PgBouncer) gav sporadiska
> `unnamed prepared statement does not exist` vid en sexmånaderskörning med
> tusentals uppslag; den direkta anslutningen gick igenom rent.

Dev delar MATCHi-konto med prod, så dev-overlayn sätter `SYNC_DRY_RUN=true`
både på cronjobbet och på `go-api` (för manuella `POST /sync`). En dry run
bokar, flyttar och avbokar ingenting och skriver inget i databasen - den
skriver bara rapporten, med `"dry_run": true`. Utan dry run skulle devs
nästan tomma databas göra att varje kommunbokning sågs som ny och bokades i
det skarpa MATCHi-kontot.

Synkroniseringen är idempotent:

| Läge i databasen | Läge i MATCHi          | Åtgärd                |
| ---------------- | --------------------- | --------------------- |
| saknas           | -                     | bokas                 |
| finns            | rätt tid              | lämnas orörd           |
| finns            | manuellt avbokad, samma tid | lämnas orörd     |
| finns samt synkad | annan tid             | flyttas tillbaka       |
| finns samt synkad | saknas                | markeras manuellt avbokad (loggas `manually_cancelled` och mejlas) |

En bokning identifieras med `kommun_appointment_id` + `matchi_court_id`, så
flera resurser kan peka på samma MATCHi-bana.

> **Orphan-policy:** `SYNC_REMOVE_ORPHANS` är `false` som standard, eftersom en
> bokning kan döljas i det kommunala systemet. Sätts den till `true` avbokas
> bokningar som inte syns i Actor Smartbook.

### Secrets

MATCHi-inloggningen ligger krypterad i `environments/prod/secrets/go-api-secrets.enc.yaml`
(SOPS + age) och dekrypteras av Flux (`spec.decryption.provider: sops`).

Dev-miljön har ingen Flux, så hemligheterna dekrypteras lokalt:

```bash
bash environments/dev/secrets/sync-matchi-env.sh   # skriver environments/dev/secrets/matchi.env
```

`matchi.env` gitignoras och används av kustomizes `secretGenerator` för att
skapa `go-api-secrets` i dev. Samma mönster som `db/neon.env`.

> **Viktigt:** hemlighetsreferenserna är `optional: true`, så podden startar
> även i miljöer utan secret. Klienten vägrar dessutom logga in med ett
> krypterat värde (`ENC[...]`) - annars skulle ogiltiga inloggningsförsök
> riskera att Keycloak låser kontot.

> **Flux:** kustomize-controller måste kunna dekryptera SOPS-filer
> (`spec.decryption.provider: sops`), annars appliceras krypterade värden.

## Kör lokalt

### Go API

```bash
# Kör direkt med go run
cd src/go && go run ./cmd/api

# Eller bygg och kör
cd src/go && go build -o api ./cmd/api && ./api
```

### Go CLI (lokalt kompilerad)

CLI-verktyg kompileras lokalt (ej i Docker):

```bash
# Kompilera CLI
cd src/go && go build -o cli ./cmd/cli

# Kör CLI
./cli tui    # Interaktiv TUI
./cli get    # Visa räknare
./cli inc    # Öka
./cli dec    # Minska
./cli reset  # Återställ
```

### Nuxt dev server

```bash
cd src/nuxt && bun run dev
```

### PostgreSQL (om lokal)

```bash
docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=secret postgres:16
```

### Docker

```bash
# Bygg och kör Go API
cd src/go && docker build -t repo-api . && docker run -p 8080:8080 repo-api

# Bygg och kör Nuxt SPA
cd src/nuxt && docker build -t repo-spa . && docker run -p 3000:80 repo-spa
```

### Med docker-compose (framtida)

```yaml
services:
  api:
    build: src/go
    ports:
      - "8080:8080"
    environment:
      - DATABASE_URL=postgres://user:pass@db:5432/mydb

  spa:
    build: src/nuxt
    ports:
      - "3000:80"
    environment:
      - NUXT_PUBLIC_API_BASE=http://api:8080

  db:
    image: postgres:16
```

## Rust API (`src/rust`)

Alternativt backendimplementation i Rust, byggd med det etablerade
REST-stacket **Axum + Tokio + tower-http + utoipa (OpenAPI) + Scalar UI**.

### Struktur

| Fil                    | Syfte                                                            |
| ---------------------- | ---------------------------------------------------------------- |
| `src/main.rs`          | Entry point: bind, graceful shutdown (SIGINT/SIGTERM), healthcheck |
| `src/lib.rs`           | `build_app()` – bygger router + OpenAPI + Scalar-routes           |
| `src/config.rs`        | `PORT`, `APP_VERSION`, `API_HOST`, `CORS_ORIGINS`                |
| `src/openapi.rs`       | OpenAPI-metadata (title, version, tags, `servers` från `API_HOST`)|
| `src/docs.rs`          | Scalar UI (HTML)                                                 |
| `src/routes/*.rs`      | Endpoints med `#[utoipa::path]`-annotationer                     |

### Konventioner

- **Code-first OpenAPI**: `utoipa` genererar specen ur `#[utoipa::path]`.
  Ingen genererad fil ska committeras och specen kan inte avvika från koden.
- **En `.routes(routes!(...))` per path** i `src/lib.rs`. Flera handlers i
  samma `routes!(a, b)` ger "Overlapping method route" i Axum.
- **Scalar serveras från `/docs`** och läser specen från `/docs/openapi.json`
  – samma URL:er som Go-API:t.
- Env-variabler: `PORT` (default 8080), `APP_VERSION`, `API_HOST`, `CORS_ORIGINS`, `RUST_LOG`.
- `cargo clippy --all-targets -- -D warnings` ska vara rent innan commit.

### Kommandon

```bash
cd src/rust
cargo run       # starta API:t
cargo test      # integrationstester
cargo fmt
```

### Kubernetes

| Fil                                            | Syfte                                                      |
| ---------------------------------------------- | ---------------------------------------------------------- |
| `environments/base/rust-api-deployment.yaml`  | Deployment, image `rust-api:latest`, httpGet-probe `/health` |
| `environments/base/rust-api-service.yaml`    | ClusterIP-service `rust-api-service`                        |
| `environments/dev/Tiltfile`                   | `docker_build("rust-api", "../../src/rust")` + port-forward  |

Base-overlayn (`environments/base`) refereras av `dev`, `pr` och `prod`, så
deploymenten finns i alla miljöer. Tilt bygger imagen och patchar
image-referensen automatiskt.

## Lunchsida (statisk, GitHub Pages)

Sidan `/lunch` visar lunchmenyn för Hovet Restaurang & Café (kommunens
lunchkö) och är byggd som en **ren statisk sajt** utan backend.

```
matochmat.se ──▶ scripts/fetch-lunch.ts ──▶ app/data/lunch.json ──▶ /lunch
```

### Datalager

Menyn publiceras veckovis av matochmat.se och hämtas från deras REST-API:

```
GET https://www.matochmat.se/rest/v3/menus?restaurant=<id>&week=<ISO-vecka>&year=<år>
```

Svaret innehåller veckans rätter per vardag (`mandag`..`sondag`). Skriptet
räknar ut vilka ISO-veckor som behövs för perioden (måndagen i aktuell
ISO-vecka + `LUNCH_DAYS` dagar, default 7 = hela veckan) och skriver
resultatet till `src/nuxt/app/data/lunch.json`.

```bash
cd src/nuxt && bun run fetch:lunch
```

| Variabel               | Default | Beskrivning                       |
| ---------------------- | ------- | --------------------------------- |
| `LUNCH_RESTAURANT_ID`  | `729`   | Restaurangens id på matochmat.se  |
| `LUNCH_DAYS`           | `7`     | Antal dagar i menyn (hela veckan) |
| `LUNCH_OUTPUT`         | `app/data/lunch.json` | Sökväg till JSON-filen |

### Utseende

Sidan är designad efter Hovets skärmmockup (1080x1920) av lunchmenyn.
Geometrin är uppmätt med OCR och pixelanalys, och `scripts/compare-mockup.sh`
renderar den byggda sidan i headless Chromium och jämför positioner och
bredder mot mockupen:

```bash
cd src/nuxt && ./scripts/compare-mockup.sh
```

#### Skärm i formatet 1080x1920

Sidan är en kanvas av **exakt 1080x1920 px**. Hela veckan får plats på
en enda skärm, i två kolumner (`buildWeekLayout` i `useLunchMenu.ts`):

- vänster kolumn: måndag–torsdag
- höger kolumn: fredag–söndag
- längst ner i högra kolumnen, under söndag (x=570, y~1117): veckans soppa
  och veckans vegetariska rätt

Lunchbuffén visas inte - den filtreras bort redan i
`scripts/fetch-lunch.ts`. Soppan och den vegetariska rätten plockas bort
ur dagarna av `buildWeekLayout` och visas i stället en gång under söndag.

Varje skärm har samma uppbyggnad som mockupen:

- rubrik "Lunchmeny" + veckonummer ("V45") högst upp
- dagar i två kolumner (vänsterkant x=100 respektive x=570)
- Hovets logotyp nederst till höger

På smalare skärmar skalas hela kanvasen ner med `zoom`
(`min(1, viewport / 1080)`) så att layouten alltid är den uppmätta.

#### Logotyp

`src/nuxt/public/images/hovet-logo.png` är Hovets logotyp, exporterad ur
mockupens sidfot. Bilden placeras i samma nedre högra hörn som i mockupen
(högerkant x=972, botten y=1868) men i 60 % skala (240x113 px), så att
ordmärket inte dominerar sidfoten. `mix-blend-mode: multiply` tar bort den
vita bakgrunden. Sökvägen byggs av `runtimeConfig.app.baseURL` så att den
fungerar under GitHub Pages `baseURL`.

#### Typografi och mått

Referensmått (mockupen):

| Element            | x     | y    | bredd | höjd |
| ------------------ | ----- | ---- | ----- | ---- |
| "Lunchmeny"        | 282   | 88   | 360   | 80   |
| "V45"              | 680   | 88   | 120   | 62   |
| Dagrubrik (vänster)| 102   | 242  | 136   | 30   |
| Dagrubrik (höger)  | 572   | 243  | 136   | 30   |
| Veckans soppa      | 570   | 1248 | -     | -    |
| Linje under rubrik | 183   | 284  | 740   | 2    |
| Rättnamn           | 183   | 301  | 98    | 15   |
| Logotyptext "HOVET"| 574   | 1694 | 398   | 96   |

Strukturen i mockupen är: dagrubrik → tunn linje (2 px, grå `#767477`)
under rubriken → rätter → 19 px till nästa dagrubrik. Textkolumnen är 740 px
bred och börjar vid x=183. Rätter som har ett pris får en prickledning från
namnet till kolumnens högerkant (i mockupen visas bara prickarna - själva
priset saknas i bilden). Rätter med taggar (t.ex. "Vegetarisk") får en liten
ljusgrå rad indrad 18 px under beskrivningen. I sidfoten finns två tunna
svarta linjer (180 px): en ovanför logotyptexten (högerjusterad) och en
under undertxten (vänsterjusterad).

Sidan använder två självhostade fonter från `src/nuxt/public/fonts/`:

- **Inter** (variabel) - brödtext och beskrivningar
- **Archivo** (variabel, `wdth`-axeln används) - rubriker och logotyptext

`@font-face` deklareras i `nuxt.config.ts` eftersom `baseURL` behöver ingå i
sökvägen (t.ex. `/stk/fonts/...` på GitHub Pages).

### Statisk byggning

`nuxt.config.ts` läser `NUXT_PAGES_BUILD` och `NUXT_APP_BASE_URL`:

- `NUXT_PAGES_BUILD=true` → SSR + prerender av `/` och `/lunch`, statisk output
  i `.output/public`
- `NUXT_APP_BASE_URL` → sökvägen sajten ligger under (t.ex. `/stk/` för
  GitHub Pages-projektsajt)

```bash
cd src/nuxt && NUXT_PAGES_BUILD=true NUXT_APP_BASE_URL=/stk/ \
  node node_modules/nuxt/bin/nuxt.mjs generate
```

> `bun run generate` fungerar inte - bun kopierar bin istället för symlänkar
> i `node_modules/.bin`, vilket ger `ERR_MODULE_NOT_FOUND`. Kör alltid
> Nuxt-CLI:t via `node node_modules/nuxt/bin/nuxt.mjs`.

`.github/workflows/pages.yaml` kör detta och publicerar till GitHub Pages.
Schemaläggningen är avstängd (2026-12-15) - varken GitHub Actions
`schedule` eller pxe-cronjobbet (`workflow_dispatch`) kör längre, eftersom
lunchsidan också serveras live på https://stk.simonbrundin.com/lunch.
Workflowet körs bara på push (`src/nuxt/**` eller workflow-filen) eller
manuell `workflow_dispatch`.
Sidans data bäddas in i den prerenderade HTML:en (första visningen
fungerar utan API-anrop). `/lunch` hämtar dessutom den aktuella veckan i
webbläsaren, se "Hämta menyn i webbläsaren" nedan.

> **GitHub Pages** måste ha "Source: GitHub Actions" inställt i
> repoinställningarna, annars deploy-steget misslyckas.

### Hämta menyn i webbläsaren

Den gamla startskärmen (Hovet-menyn med "Hämta ny meny") är borttagen. I
appen är **Bokningar (`/bookings`) förstasidan** - `/` omdirigeras dit. I
GitHub Pages-byggningen, där bara `/lunch` publiceras statiskt, omdirigeras
`/` i stället till `/lunch`.

`/lunch` hämtar den aktuella veckan direkt från matochmat.se i webbläsaren.
API:t skickar `access-control-allow-origin: *`, så det fungerar även på den
statiska sajten utan backend.

Hämtningslogiken ligger i `src/nuxt/app/utils/lunchSource.ts` och används av
både byggskriptet (`scripts/fetch-lunch.ts`) och webbläsaren
(`app/composables/useLiveLunchMenu.ts`), så att båda tolkar API:t lika.

Även `/lunch` hämtar den aktuella veckan i webbläsaren med samma composable
(och uppdaterar när sidan visas igen samt var 10:e minut), så att sidan
alltid visar rätt vecka - även SPA:n i klustret, vars inbyggda `lunch.json`
bara byggs om vid deploy. Byggtidens meny används bara om den hör till
samma ISO-vecka.

Att **publicera** menyn (bygga om den statiska sajten) görs av
GitHub Actions. Körningen sker automatiskt varje morgon kl. 06:00
(svensk tid) och kan även startas manuellt från Actions-fliken.

## Ändringslogg och inställningar

### `change_log`

Append-only logg över **faktiska förändringar** (inte varje kontroll). Varje
rad har `run_id` (grupperar en synkkörning), `actor` (`sync` eller
`ui:<användare>`), `action`, `before`/`after` som JSON och en läsbar
`detail`.

| action | När |
| ------ | --- |
| `created` | bokningen skapades i MATCHi |
| `adopted` | bokningen fanns redan och adopterades |
| `moved` | bokningen flyttades till kommunens tid |
| `comment_updated` | kommentaren speglades från kommunen |
| `conflict_opened` / `conflict_resolved` | ärendet öppnades/stängdes |
| `orphan_cancelled` | bokning som försvunnit ur kommunen avbokades |
| `manually_cancelled` | kommunbokning avbokades manuellt via stk eller direkt i MATCHi |
| `restored` | (tidigare) kommunbokning saknades i MATCHi och återbokades |
| `approved` / `rejected` / `notified` | personalens beslut |
| `setting_changed` | en inställning ändrades |

Förkontrollen (`SYNC_PREFLIGHT`) skriver aldrig i loggen.

### `settings`

Policy som kan ändras utan deploy. Defaultvärden finns i koden, värdena
läses en gång per synkkörning och **varje ändring loggas** i `change_log`.

| Nyckel | Standard | Betydelse |
| ------ | -------- | --------- |
| `sync.organization_filter` | tomt | regex för vilka organisationer som speglas |
| `sync.days` | `21` | hur många dygn ändringsloopen speglar |
| `verify.days` | `183` | hur många dygn den dagliga avstämningen täcker |
| `sync.remove_orphans` | `false` | avboka bokningar som försvunnit ur kommunen |
| `sync.update_comments` | `false` | spegla kommunens beskrivning till MATCHis kommentar |
| `matchi.staff_customer_id` | `4129789` | kund för bokningar som skapas och för att känna igen personalens bokningar ("BAB ströbokning") |

### Behörighet och inloggning

Gatewayen autentiserar med Zitadel (`SecurityPolicy stk-oidc`). Ändrande
endpoints kräver dessutom rollen `admin` i Zitadels projekt `stk`:

| Variabel | Prod | Dev |
| -------- | ---- | --- |
| `AUTH_REQUIRED` | `true` | `false` (ingen gateway) |
| `OIDC_USERINFO_URL` | `https://auth.simonbrundin.com/oidc/v1/userinfo` | tom |
| `OIDC_ADMIN_ROLE` | `admin` | `admin` |

Access-token kommer som `Authorization: Bearer` (`forwardAccessToken` i
SecurityPolicy), rollerna läses ur Zitadels userinfo (claim
`urn:zitadel:iam:org:project:roles`) och cachas i en minut. Saknas token
nekas anropet - kontrollen faller stängt.

`GET /me` returnerar användare och roller, så att gränssnittet kan visa dem.
"Logga ut" är en vanlig länk till gatewayens `/logout`.

**Publik sida:** `/lunch` är undantagen från OIDC. I
`environments/prod/httproute-lunch.yaml` finns en egen HTTPRoute `lunch`
(utan SecurityPolicy) med mer specifika matchningar än `app`-rutten: Exact
`/lunch` och `/lunch/`, PathPrefix `/_nuxt`, `/fonts`, `/images` samt Exact
`/favicon.ico`. De statiska filerna måste vara publika, annars laddar inte
SPA:n. Resten av appen, `/api` och `/oauth2/callback` ligger kvar bakom
`stk-oidc`.

> **Zitadel-appen måste tillåta adressen efter utloggning.** Envoy skickar
> `post_logout_redirect_uri=https://stk.simonbrundin.com/` (roten, inte
> `/logout`). Zitadel svarar `invalid_request: post_logout_redirect_uri
> invalid` om adressen inte finns i appens `postLogoutRedirectUris`. Appen
> `stk` (client `403951390277242529`) har därför både `/logout` och `/`.

**Gränsen mot miljövariabler:** anslutningar och hemligheter ligger kvar i
miljövariabler, och säkerhetsbrytarna `SYNC_DRY_RUN`, `MAIL_ENABLED` och
`SYNC_PREFLIGHT` likaså — de ska gå att slå av utan att först skriva i
databasen. Inställningstabellen är bara för affärspolicy.

## Namespace

Alla miljöer kör i namespace **`stk`** (dev-overlayn, prod-overlayn och PR-
överlägg sätter det). Base-overlayn har ingen egen namespace-rad - den ärvs
från overlayn, och `environments/base/namespace.yaml` skapar `stk`.

> **Historik:** repot skapades från en mall och hette `repo-template` i
> modulnamn, namespace, image-namn och databasresurser. 2026-12-14 döptes
> allt till `stk`: Go-modulen är `github.com/simonbrundin/stk`, dev och prod
> kör namespace `stk`, images heter `stk-*` och databasresurserna `stk-db*`.
> Undantaget är Flux-kustomizationen `repo-template-previews` i
> infrastruktur-repot, som ägs av det repot.

## CI/CD och GitOps

| Workflow                            | Trigger            | Vad den gör                                                                 |
| ----------------------------------- | ------------------ | -------------------------------------------------------------------------- |
| `.github/workflows/ci.yaml`         | push till `main`   | Bygger och pushar `nuxt-app`, `go-api`, `rust-api` till GHCR, sätter image-taggarna i `environments/prod/kustomization.yaml` och committar |
| `.github/workflows/pr-preview.yaml` | PR öppnad/uppdaterad | Bygger samma images med taggen `pr-<NUM>-<sha>` och skapar overlayn `environments/pr/<NUM>/` (base + images + egen HTTPRoute) |
| `.github/workflows/pr-preview.yaml` | PR stängd          | Tar bort overlayn och uppdaterar `environments/pr/kustomization.yaml`       |
| `.github/workflows/pages.yaml`      | push/manuell       | Hämtar lunchmenyn, bygger statisk sajt och publicerar `/lunch` på GitHub Pages |

### Veckovis lunchdeploy (cronjob på pxe) - AVSTÄNGD

Schemaläggningen är avstängd sedan 2026-12-15: lunchsidan serveras nu
också live på https://stk.simonbrundin.com/lunch, så inga automatiska
Pages-byggen behövs. Både pxe-crontab-raden (utkommenterad) och workflowets
`schedule` (`0 5 * * *`) är borttagna. Workflowet körs bara på push eller
manuell `workflow_dispatch`.

| Del                        | Plats                                          |
| -------------------------- | ---------------------------------------------- |
| Skript                     | `scripts/trigger-lunch-deploy.sh` (i repot)     |
| Installering på pxe        | `~/bin/trigger-lunch-deploy.sh`                 |
| Token                      | `~/.config/stk/github-token` (0600, PAT)        |
| Cronentry (avstängd)       | `# 0 4 * * 1 /home/simon/bin/trigger-lunch-deploy.sh >> /home/simon/log/lunch-deploy.log 2>&1` |

Skriptet POST:ar till
`/repos/simonbrundin/stk/actions/workflows/pages.yaml/dispatches` med
`ref=main`. Token behöver behörigheten **Actions: read and write** på
repot. Loggen i `~/log/lunch-deploy.log` visar resultatet av varje körning
(HTTP 204 = ok).

### Image-namn

| Komponent | Image i GHCR                                     | Image i `environments/base` |
| --------- | ------------------------------------------------ | --------------------------- |
| SPA       | `ghcr.io/simonbrundin/stk-nuxt-app`    | `nuxt-app:latest`          |
| Go API    | `ghcr.io/simonbrundin/stk-go-api`      | `go-api:latest`            |
| Rust API  | `ghcr.io/simonbrundin/stk-rust-api`    | `rust-api:latest`          |

### Regler

- **Base-overlayn ska alltid använda `:latest`-namn** utan registry-prefix –
  det är så Tilt matchar `docker_build()`-resurserna och substituerar imagen
  mot den lokala registryn. GHCR-namnen sätts i `prod`/`pr` via kustomizes
  `images:`.
- **Image-taggar ändras bara av CI** (`environments/prod/kustomization.yaml`
  och `environments/pr/<NUM>/`). Handredigering riskerar att Git och kluster
  glider isär.
- **GitOps-princip**: GitHub Actions bygger och committar, Flux deployar.
  Workflows får aldrig applicera direkt mot klustret.
- En ny komponent (t.ex. ny tjänst) kräver: `docker_build()` i Tiltfile,
  deployment + service i `environments/base`, och en rad i `images:`-listan i
  `environments/prod/kustomization.yaml` + i PR-workflowens matrix.

## Databas

### Arkitektur

```
┌─────────────────────────────────────────────────────────────┐
│                     Kubernetes Cluster                        │
│                                                             │
│   ┌─────────────┐       ┌─────────────┐                    │
│   │   CNPG      │──────▶│  PostgreSQL │                    │
│   │  Operator   │       │   Cluster   │                    │
│   └─────────────┘       └─────────────┘                    │
│         │                                                 │
│         ▼                                                 │
│   ┌─────────────┐       ┌─────────────┐                    │
│   │    Atlas    │──────▶│  Database   │                    │
│   │  Operator   │       │   Schema    │                    │
│   └─────────────┘       └─────────────┘                    │
└─────────────────────────────────────────────────────────────┘
```

### Stack

| Komponent          | Teknología | Syfte                         |
| ------------------ | ---------- | ----------------------------- |
| **CNPG**           | Operator   | PostgreSQL cluster management |
| **Atlas Operator** | Operator   | Schema migration/deklarativ   |

### Schema-hantering

Schema definieras deklarativt i:

- `environments/base/db/schema.sql` - SQL-definitionsfil
- `environments/base/db/atlas-schema.yaml` - Atlas CRD

Atlas Operator reconcilerar databasen mot det definierade schemat.

### Lägga till/en ändra schema

1. **Redigera schema.sql** i `environments/base/db/`
2. **Uppdatera atlas-schema.yaml** med nya SQL:en
3. **Applicera ändringar** - Atlas planerar och kör migreringar

### CNPG Credentials

CNPG skapar automatiskt:

- Secret: `stk-db-app-user` (app-användare)
- Secret: `stk-db-superuser` (superuser)
- Service: `stk-db-rw` (read-write)

### Connection String

```
postgres://app:<password>@stk-db-rw.default.svc.cluster.local:5432/app
```

### Dev-miljön: Neon i stället för CNPG

I `environments/dev` finns **ingen Postgres i klustret** - dev pratar mot
Neon (Lakebase Postgres). CNPG-klustret `stk-db` är borttaget ur
dev-overlayn.

| Resurs                | Vad det är                                             |
| --------------------- | ------------------------------------------------------ |
| `environments/dev/db/neon.env` | Anslutningssträngar (gitignoras)                |
| Secret `stk-db-neon` | Genereras av kustomize ur `neon.env`           |
| `environments/dev/db/sync-neon-env.sh` | Genererar pgAdmin-värden ur `neon.env` |
| Job `db-seeds`        | Kör `seeds.sql` mot Neon (bara dev)                    |

Nycklarna i `neon.env`:

| Nyckel                  | Endpoint             | Används av                   |
| ----------------------- | -------------------- | ---------------------------- |
| `DATABASE_URL`          | poolad (`-pooler`)   | Go API:t (via `DATABASE_URL`) |
| `DATABASE_URL_UNPOOLED` | direkt               | psql, migrationer            |
| `uri`                   | direkt               | Atlas Operator               |

Atlas Operator deployar en egen dev-databas-pod i klustret och diffar
schemat mot Neon - ingen extra databas behövs på Neon.

Neon-projektet **STK** har en branch, `dev` - den används bara av
dev-miljön (prod kör CNPG i klustret), så branchnamnet säger inget om
produktionsdata.

Atlas applicerar bara `schema.sql`. `seeds.sql` ligger i ConfigMap:en
`stk-db-schema` och körs av Jobben `db-seeds`
(`environments/dev/db/seeds-job.yaml`), som väntar tills Atlas skapat
tabellerna. Seeds är idempotenta. Prod-overlayn tar bort `seeds.sql` ur
ConfigMap:en och har ingen Job.

Se `environments/dev/db/README.md` för hur man byter databas.

## Mermaid ER-diagram (databas)

```mermaid
erDiagram
    users {
        bigint id PK
        varchar email
        varchar name
        varchar password
        timestamptz created_at
        timestamptz updated_at
    }

    audit_log {
        bigint id PK
        bigint user_id FK
        varchar action
        varchar entity_type
        bigint entity_id
        jsonb details
        inet ip_address
        timestamptz created_at
    }

    users ||--o{ audit_log : "has"
```

## Mermaid Arkitektur-diagram

```mermaid
flowchart LR
    Browser["🌐 Browser"]
    Nuxt["📱 Nuxt SPA<br/>(nginx)"]
    API["⚙️ Go API<br/>(Gin)"]
    DB["🗄️ PostgreSQL"]

    Browser -->|HTTP| Nuxt
    Nuxt -->|fetch| API
    API -->|SQL| DB
```

## Beslut

| Beslut                    | Motivering                                                                |
| ------------------------- | ------------------------------------------------------------------------- |
| **Nuxt SPA (ej SSR)**     | SEO oviktigt, enklare arkitektur, mindre image, enklare att byta frontend |
| **Go API**                | Snabb, enkel distribution, bra för REST, all affärslogik här              |
| **CLI lokalt kompilerad** | Enklare än Docker, inget extra image, snabb iteration                     |
| **Separerade containers** | Skalas oberoende, ren separation, frontend-backend oberoende              |
| **nginx för SPA**         | Minimal image (63MB), bra för statiska filer                              |
| **distroless för Go**     | Minimal image (17MB), säkert                                              |

### Varför SPA?

- **Enklare byta frontend** - Nuxt/Vue kan bytas ut mot React/Svelte utan att ändra API
- **Backend logik i Go** - All affärslogik, databashantering och API-endpoints är i Go
- **Löst kopplade komponenter** - Frontend och backend utvecklas och deployas separat
- **Mindre Docker-image** - nginx:alpine (63MB) istället för Node-runtime (280MB)

## Utökning

### Lägga till en ny tabell (steg-för-steg)

#### 1. Lägg till databasschema

Skapa eller uppdatera tabell i `environments/base/db/schema.sql`:

```sql
CREATE TABLE IF NOT EXISTS tasks (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT REFERENCES users(id) ON DELETE CASCADE,
    title       VARCHAR(255) NOT NULL,
    description TEXT,
    status      VARCHAR(50) NOT NULL DEFAULT 'pending',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tasks_user_id ON tasks(user_id);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);
```

#### 2. Uppdatera Atlas CRD

Kopiera SQL till `environments/base/db/atlas-schema.yaml` (eller låt kustomize generera automatiskt).

#### 3. Skapa model och repository

```go
// src/go/internal/tasks/model.go
package tasks

type Task struct {
    ID          int64     `json:"id"`
    UserID      int64     `json:"user_id"`
    Title       string    `json:"title"`
    Description string    `json:"description,omitempty"`
    Status      string    `json:"status"`
    CreatedAt   time.Time `json:"created_at"`
    UpdatedAt   time.Time `json:"updated_at"`
}

// src/go/internal/tasks/repository.go
package tasks

type Repository interface {
    Create(task *Task) error
    GetByID(id int64) (*Task, error)
    ListByUserID(userID int64) ([]*Task, error)
    Update(task *Task) error
    Delete(id int64) error
}
```

#### 4. Skapa handler med OpenAPI-anmärkningar

```go
// src/go/internal/tasks/handlers.go
package tasks

import (
    "net/http"
    "strconv"

    "github.com/gin-gonic/gin"
)

// ListTasks godoc
// @Summary      Lista alla uppgifter
// @Description  Returnerar alla uppgifter för en användare
// @Tags         tasks
// @Accept       json
// @Produce      json
// @Param        user_id query    int      false "Användar-ID"
// @Param        status  query    string   false "Filtrera på status"
// @Success      200     {array}  Task
// @Failure      400     {object} ErrorResponse
// @Failure      500     {object} ErrorResponse
// @Router       /tasks [get]
func ListTasks(repo Repository) gin.HandlerFunc {
    return func(c *gin.Context) {
        userIDStr := c.Query("user_id")
        if userIDStr == "" {
            c.JSON(http.StatusBadRequest, gin.H{"error": "user_id required"})
            return
        }
        userID, err := strconv.ParseInt(userIDStr, 10, 64)
        if err != nil {
            c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user_id"})
            return
        }

        tasks, err := repo.ListByUserID(userID)
        if err != nil {
            c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
            return
        }

        c.JSON(http.StatusOK, tasks)
    }
}

// GetTask godoc
// @Summary      Hämta en uppgift
// @Description  Returnerar en specifik uppgift
// @Tags         tasks
// @Accept       json
// @Produce      json
// @Param        id     path      int  true "Uppgifts-ID"
// @Success      200    {object}  Task
// @Failure      404    {object}  ErrorResponse
// @Failure      500    {object}  ErrorResponse
// @Router       /tasks/{id} [get]
func GetTask(repo Repository) gin.HandlerFunc {
    return func(c *gin.Context) {
        id, err := strconv.ParseInt(c.Param("id"), 10, 64)
        if err != nil {
            c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
            return
        }

        task, err := repo.GetByID(id)
        if err != nil {
            c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
            return
        }

        c.JSON(http.StatusOK, task)
    }
}

// CreateTask godoc
// @Summary      Skapa ny uppgift
// @Description  Skapar en ny uppgift
// @Tags         tasks
// @Accept       json
// @Produce      json
// @Param        body   body      CreateTaskRequest true "Uppgiftsdata"
// @Success      201    {object}  Task
// @Failure      400    {object}  ErrorResponse
// @Failure      500    {object}  ErrorResponse
// @Router       /tasks [post]
func CreateTask(repo Repository) gin.HandlerFunc {
    return func(c *gin.Context) {
        var req CreateTaskRequest
        if err := c.ShouldBindJSON(&req); err != nil {
            c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
            return
        }

        task := &Task{
            UserID:      req.UserID,
            Title:       req.Title,
            Description: req.Description,
            Status:      "pending",
        }

        if err := repo.Create(task); err != nil {
            c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
            return
        }

        c.JSON(http.StatusCreated, task)
    }
}

// Request/Response modeller
type CreateTaskRequest struct {
    UserID      int64  `json:"user_id" binding:"required"`
    Title       string `json:"title" binding:"required,min=1,max=255"`
    Description string `json:"description"`
}

type ErrorResponse struct {
    Error string `json:"error"`
}
```

#### 5. Registrera route i main.go

```go
import (
    "project/internal/tasks"
)

func main() {
    r := gin.Default()

    // ... Scalar UI setup

    // Tasks routes
    taskRepo := tasks.NewPostgresRepository(db)
    taskHandlers := tasks.NewHandlers(taskRepo)

    r.GET("/tasks", taskHandlers.ListTasks)
    r.GET("/tasks/:id", taskHandlers.GetTask)
    r.POST("/tasks", taskHandlers.CreateTask)

    r.Run(":8080")
}
```

#### 6. Generera OpenAPI-spec

```bash
cd src/go && swag init -g cmd/api/main.go -o cmd/api/docs --parseFuncBody
```

#### 7. Verifiera

1. Starta API: `cd src/go && go run ./cmd/api`
2. Öppna Scalar UI: `http://localhost:8080/docs/`
3. Verifiera att `/tasks`-endpoints syns under "tasks"-tag
4. Testa endpoints med "Try it out"-funktionen

### Schema-migrering med Atlas

Atlas Operator hanterar schema-migreringar automatiskt:

```yaml
# I environments/base/atlas-schema.yaml
spec:
  schema:
    sql: |
      CREATE TABLE new_table (...);
```

Vid apply:

1. Atlas jämför önskat schema med faktiskt
2. Genererar och kör nödvändiga ALTER-statements
3. Destructiva ändringar blockeras av policy (review: ERROR)

### Lägga till en ny sida

1. Skapa `.vue`-fil i `src/nuxt/app/pages/`
2. Lägg till i `src/nuxt/app/app.vue` navigation
3. Automatisk routing via file-based routing
