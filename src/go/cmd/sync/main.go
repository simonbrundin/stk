// Command sync speglar bokningar från det kommunala bokningssystemet till
// MATCHi och avslutas med status 0 om allt gick bra.
//
// Programmet används av cronjobbet i klustret:
//
//	sync
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	// Tidszonsdatabasen bäddas in i binären så att Europe/Stockholm alltid
	// finns, oberoende av vad basimageen innehåller.
	_ "time/tzdata"

	"github.com/simonbrundin/stk/internal/actorsmartbook"
	"github.com/simonbrundin/stk/internal/mailer"
	"github.com/simonbrundin/stk/internal/matchi"
	"github.com/simonbrundin/stk/internal/notify"
	"github.com/simonbrundin/stk/internal/store"
	"github.com/simonbrundin/stk/internal/sync"
)

// conflictNotifier bygger notisen som mejlar personalen om nya konflikter.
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
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "sync: %v\n", err)
		os.Exit(1)
	}
}

// run utför en synkronisering.
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Långa avstämningar gör många frågor. Neon:s poolade endpoint
	// (PgBouncer) kan då svara "unnamed prepared statement does not exist",
	// så den direkta anslutningen används när den finns.
	dsn := os.Getenv("DATABASE_URL_UNPOOLED")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		return fmt.Errorf("DATABASE_URL saknas")
	}

	db, err := store.Open(dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	schemaCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	if err := db.EnsureSchema(schemaCtx); err != nil {
		return err
	}

	kommunClient := actorsmartbook.NewClient(
		os.Getenv("ACTORSMARTBOOK_BASE_URL"),
		os.Getenv("ACTORSMARTBOOK_RESOURCE_FILTER"),
		actorsmartbook.DefaultTimeout,
		nil,
	)

	matchiClient := matchi.NewClient(
		os.Getenv("MATCHI_BASE_URL"),
		os.Getenv("MATCHI_USERNAME"),
		os.Getenv("MATCHI_PASSWORD"),
		matchi.DefaultTimeout,
		nil,
	)
	matchiClient.SetTOTPSecret(os.Getenv("MATCHI_TOTP_SECRET"))

	syncer := sync.New(kommunClient, matchiClient, db, sync.Config{
		Days:               envInt("SYNC_DAYS", sync.DefaultDays),
		CustomerID:         int64(envInt("MATCHI_CUSTOMER_ID", 0)),
		OrganizationFilter: os.Getenv("SYNC_ORGANIZATION_FILTER"),
		RemoveOrphans:      os.Getenv("SYNC_REMOVE_ORPHANS") == "true",
		DryRun:             os.Getenv("SYNC_DRY_RUN") == "true",
		VerifyAll:          os.Getenv("SYNC_VERIFY_ALL") == "true",
		Preflight:          os.Getenv("SYNC_PREFLIGHT") == "true",
		StaffCustomerID:    int64(envInt("MATCHI_STAFF_CUSTOMER_ID", int(sync.DefaultStaffCustomerID))),
		UpdateComments:     os.Getenv("SYNC_UPDATE_COMMENTS") == "true",
		Notifier:           conflictNotifier(),
	}, kommunClient.Location())

	if os.Getenv("SYNC_MIGRATE_FLAGS") == "true" {
		result, err := syncer.MigrateBookingFlags(ctx)
		if err != nil {
			return err
		}

		encoded, err := json.Marshal(result)
		if err != nil {
			return err
		}

		fmt.Println(string(encoded))

		if result.Errors > 0 {
			return fmt.Errorf("%d bokningar kunde inte uppdateras", result.Errors)
		}

		return nil
	}

	report, err := syncer.Run(ctx)
	if err != nil {
		return err
	}

	encoded, err := json.Marshal(report)
	if err != nil {
		return err
	}

	fmt.Println(string(encoded))

	if len(report.Errors) > 0 {
		return fmt.Errorf("%d bokningar kunde inte synkroniseras", len(report.Errors))
	}

	return nil
}

// envInt läser ett heltal ur en miljövariabel, med fallback.
func envInt(name string, fallback int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}

	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		fmt.Fprintf(os.Stderr, "sync: miljövariabelen %s har ogiltigt värde %q\n", name, value)
		return fallback
	}

	return parsed
}
