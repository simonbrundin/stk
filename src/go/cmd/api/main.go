package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	// Tidszonsdatabasen bäddas in i binären så att Europe/Stockholm alltid
	// finns, oberoende av vad basimageen innehåller.
	_ "time/tzdata"

	openapiui "github.com/PeterTakahashi/gin-openapi/openapiui"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"github.com/simonbrundin/stk/internal/actorsmartbook"
	"github.com/simonbrundin/stk/internal/auth"
	"github.com/simonbrundin/stk/internal/mailer"
	"github.com/simonbrundin/stk/internal/matchi"
	"github.com/simonbrundin/stk/internal/notify"
	"github.com/simonbrundin/stk/internal/occupancy"
	"github.com/simonbrundin/stk/internal/store"
	"github.com/simonbrundin/stk/internal/sync"
)

// @title			STK API
// @version			1.0
// @description		API för Sundsvalls Tennisklubb
// @BasePath		/

func getDocsPath() string {
	if path := os.Getenv("DOCS_PATH"); path != "" {
		return path
	}
	return "./cmd/api/docs/swagger.json"
}

// readSwaggerSpec reads and returns the swagger spec
func readSwaggerSpec() ([]byte, error) {
	return os.ReadFile(getDocsPath())
}

// envInt läser ett heltal ur en miljövariabel, med fallback.
func envInt(name string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		log.Printf("miljövariabelen %s har ogiltigt värde %q, använder %d", name, value, fallback)
		return fallback
	}

	return parsed
}

// withHost modifies the swagger spec to use the correct host
func withHost(specJSON []byte, host string) ([]byte, error) {
	var spec map[string]interface{}
	if err := json.Unmarshal(specJSON, &spec); err != nil {
		return nil, err
	}
	// If host is empty, remove the host field (uses relative URLs)
	if host == "" {
		delete(spec, "host")
	} else {
		spec["host"] = host
	}
	return json.Marshal(spec)
}

// requireAdmin avvisar ändringar från anropare utan administratörsroll.
func requireAdmin(admin *auth.Admin) gin.HandlerFunc {
	return func(c *gin.Context) {
		allowed, reason := admin.Allowed(c.Request.Context(), requestToken(c))
		if !allowed {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "behörighet saknas: " + reason})
			return
		}

		c.Next()
	}
}

// requestToken plockar ut access-token ur anropet.
//
// Gatewayen skickar den som Authorization: Bearer; X-Access-Token läses som
// reserv.
func requestToken(c *gin.Context) string {
	if token := c.GetHeader("X-Access-Token"); token != "" {
		return token
	}

	if header := c.GetHeader("Authorization"); strings.HasPrefix(header, "Bearer ") {
		return strings.TrimPrefix(header, "Bearer ")
	}

	return ""
}

// envString läser en miljövariabel med fallback.
func envString(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}

	return fallback
}

// conflictNotifier bygger notisen som mejlar personalen om nya konflikter.
//
// Noll returneras när SMTP inte är konfigurerat, så att API:t kan köras utan
// mejl i utvecklingsmiljöer.
func conflictNotifier() sync.Notifier {
	// Mejlen är opt-in: de skickas bara när MAIL_ENABLED=true, så att
	// konfliktdetekteringen kan verifieras utan att personalen får post.
	if os.Getenv("MAIL_ENABLED") != "true" {
		return nil
	}

	m := mailer.New(mailer.Config{
		Addr:        os.Getenv("MAIL_SMTP_ADDR"),
		Username:    os.Getenv("MAIL_USERNAME"),
		Password:    os.Getenv("MAIL_PASSWORD"),
		From:        os.Getenv("MAIL_FROM"),
		ReplyTo:     os.Getenv("MAIL_REPLY_TO"),
		To:          splitList(os.Getenv("MAIL_TO")),
		InsecureTLS: os.Getenv("MAIL_INSECURE_TLS") == "true",
	})
	if !m.Enabled() {
		return nil
	}

	return &notify.EmailNotifier{
		Mailer:  m,
		BaseURL: os.Getenv("MAIL_BASE_URL"),
	}
}

// splitList delar en kommaseparerad lista och tar bort tomma värden.
func splitList(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))

	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}

	return result
}

func main() {
	r := gin.Default()

	// CORS middleware - only enable if CORS_ORIGINS is set
	// In production with same-origin (nginx proxy), CORS_ORIGINS can be empty
	corsOrigins := os.Getenv("CORS_ORIGINS")
	if corsOrigins != "" {
		corsConfig := cors.Config{
			AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization"},
			ExposeHeaders:    []string{"Content-Length"},
			AllowCredentials: true,
		}
		if corsOrigins == "*" {
			// Development: allow all origins
			corsConfig.AllowAllOrigins = true
		} else {
			// Specific origins
			corsConfig.AllowOrigins = strings.Split(corsOrigins, ",")
		}
		r.Use(cors.New(corsConfig))
	}

	// API documentation with Scalar UI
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
		Title: "STK API",
		Theme: "dark",
	}))

	// @Summary		Health check
	// @Description	Returns the health status of the API
	// @Tags			health
	// @Produce		json
	// @Success		200	{object}	map[string]interface{}
	// @Router		/health [get]
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":    "ok",
			"version":   os.Getenv("APP_VERSION"),
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})
	})

	// @Summary		Hello world
	// @Description	Returns a hello message
	// @Tags			greeting
	// @Produce		json
	// @Success		200	{object}	map[string]string
	// @Router		/hello [get]
	r.GET("/hello", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "Hello, World!"})
	})

	// Actor Smartbook - kommunens bokningssystem
	actorsmartbookClient := actorsmartbook.NewClient(
		os.Getenv("ACTORSMARTBOOK_BASE_URL"),
		os.Getenv("ACTORSMARTBOOK_RESOURCE_FILTER"),
		actorsmartbook.DefaultTimeout,
		nil,
	)
	r.GET("/actorsmartbook/appointments", actorsmartbook.ListAppointments(actorsmartbookClient))

	// MATCHi - anläggningens bokningssystem
	matchiClient := matchi.NewClient(
		os.Getenv("MATCHI_BASE_URL"),
		os.Getenv("MATCHI_USERNAME"),
		os.Getenv("MATCHI_PASSWORD"),
		matchi.DefaultTimeout,
		nil,
	)
	matchiClient.SetTOTPSecret(os.Getenv("MATCHI_TOTP_SECRET"))
	r.GET("/matchi/slots", matchi.ListSlots(matchiClient))
	r.POST("/matchi/bookings", matchi.CreateBooking(matchiClient))
	r.POST("/matchi/bookings/move", matchi.MoveBooking(matchiClient))

	// Behörighet för ändrande endpoints. Gatewayen sätter X-Access-Token;
	// i dev (utan gateway) är kontrollen avstängd.
	admin := auth.New(
		os.Getenv("AUTH_REQUIRED") == "true",
		os.Getenv("OIDC_USERINFO_URL"),
		envString("OIDC_ADMIN_ROLE", "admin"),
	)

	// @Summary		Vem är inloggad
	// @Description	Returnerar användaren och rollerna som access-token ger, så att gränssnittet kan visa dem.
	// @Tags			auth
	// @Produce		json
	// @Success		200	{object}	map[string]interface{}
	// @Router			/me [get]
	r.GET("/me", func(c *gin.Context) {
		roles, authenticated := admin.Roles(c.Request.Context(), requestToken(c))

		c.JSON(http.StatusOK, gin.H{
			"user":          c.GetHeader("X-Forwarded-User"),
			"roles":         roles,
			"authenticated": authenticated,
			"required":      admin.Required,
		})
	})

	// Databas - Neon/PostgreSQL
	var bookingStore *store.Store
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		db, err := store.Open(dsn)
		if err != nil {
			log.Fatalf("kunde inte ansluta till databasen: %v", err)
		}
		defer db.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := db.EnsureSchema(ctx); err != nil {
			cancel()
			log.Fatalf("kunde inte skapa databasschemat: %v", err)
		}
		cancel()

		bookingStore = db

		r.GET("/bookings", sync.ListBookings(db))
		r.GET("/court-mappings", sync.ListCourtMappings(db))
		r.POST("/court-mappings", sync.UpsertCourtMapping(db))

		// Skrivläsande jämförelse mellan kommunens bokningar och MATCHi.
		// Endpointen bokar aldrig något i MATCHi.
		occupancyService := occupancy.New(
			actorsmartbookClient,
			matchiClient,
			db,
			actorsmartbookClient.Location(),
		)
		r.GET("/matchi/bookings", occupancy.ListBooked(occupancyService))

		notifier := conflictNotifier()

		// Synkronisering av kommunens bokningar till MATCHi
		syncer := sync.New(
			actorsmartbookClient,
			matchiClient,
			bookingStore,
			sync.Config{
				Days:               envInt("SYNC_DAYS", sync.DefaultDays),
				CustomerID:         int64(envInt("MATCHI_CUSTOMER_ID", 0)),
				LinkCustomerID:     int64(envInt("MATCHI_LINK_CUSTOMER_ID", int(sync.DefaultLinkCustomerID))),
				OrganizationFilter: os.Getenv("SYNC_ORGANIZATION_FILTER"),
				RemoveOrphans:      os.Getenv("SYNC_REMOVE_ORPHANS") == "true",
				DryRun:             os.Getenv("SYNC_DRY_RUN") == "true",
				VerifyAll:          os.Getenv("SYNC_VERIFY_ALL") == "true",
				Preflight:          os.Getenv("SYNC_PREFLIGHT") == "true",
				StaffCustomerID:    int64(envInt("MATCHI_STAFF_CUSTOMER_ID", int(sync.DefaultStaffCustomerID))),
				UpdateComments:     os.Getenv("SYNC_UPDATE_COMMENTS") == "true",
				Notifier:           notifier,
				InvalidateCache:    occupancyService.Invalidate,
			},
			actorsmartbookClient.Location(),
		)
		r.POST("/sync", sync.RunSync(syncer))

		// Konflikter: kommunens tid är upptagen i MATCHi. Kommunen har förtur,
		// men medlemmen flyttas bara efter att en anställd godkänt förslaget.
		r.GET("/changes", sync.ListChanges(bookingStore))
		r.GET("/settings", sync.ListSettings(bookingStore))
		r.PUT("/settings/:key", requireAdmin(admin), sync.UpdateSetting(bookingStore))

		r.GET("/conflicts", sync.ListConflicts(bookingStore))
		r.POST("/conflicts/:id/approve", requireAdmin(admin), sync.ApproveConflict(syncer))
		r.POST("/conflicts/:id/reject", requireAdmin(admin), sync.RejectConflict(syncer))
		r.POST("/conflicts/:id/notified", requireAdmin(admin), sync.MarkConflictNotified(syncer))

		// Avbokning av en bokning i MATCHi. Avbokas en kommunbokning markeras
		// den som manuellt avbokad i databasen så att synken inte bokar
		// tillbaka den, och personalen meddelas via mejl.
		r.POST("/matchi/bookings/cancel", sync.CancelBooking(matchiClient, bookingStore, notifier, occupancyService.Invalidate))

		// Bokning av en enskild kommunbokning i MATCHi. Cachen töms så att
		// den nya bokningen syns direkt i jämförelsen.
		r.POST("/matchi/bookings/link", sync.LinkBooking(syncer, occupancyService.Invalidate))
	}

	// Get port from environment or use default
	port := os.Getenv("PORT")
	if port == "" || !strings.HasPrefix(port, ":") {
		if port == "" {
			port = "8080"
		}
		port = ":" + port
	}

	r.Run(port)
}
