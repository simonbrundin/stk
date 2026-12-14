package mailer

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBuildMessage(t *testing.T) {
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

	message := buildMessage(Config{
		From:    "Baldershallen <bokning@example.com>",
		ReplyTo: "info@example.com",
		To:      []string{"info@example.com"},
	}, "Konflikt: kommunbokning", "Hej!\nDet finns en konflikt.", now)

	for _, want := range []string{
		"From: Baldershallen <bokning@example.com>\r\n",
		"To: info@example.com\r\n",
		"Reply-To: info@example.com\r\n",
		"Subject: Konflikt: kommunbokning\r\n",
		"Content-Type: text/plain; charset=UTF-8\r\n",
		"Hej!\r\nDet finns en konflikt.",
	} {
		if !strings.Contains(message, want) {
			t.Errorf("meddelandet saknar %q", want)
		}
	}

	if strings.Contains(message, "\n\n\n") {
		t.Error("meddelandet har trasiga radbrytningar")
	}
}

func TestEnabledRequiresConfiguration(t *testing.T) {
	if New(Config{}).Enabled() {
		t.Error("tom konfiguration ska inte vara aktiverad")
	}

	complete := New(Config{Addr: "localhost:587", From: "a@example.com", To: []string{"b@example.com"}})
	if !complete.Enabled() {
		t.Error("fullständig konfiguration ska vara aktiverad")
	}
}

// TestSendRealEmail skickar ett riktigt mejl mot Stalwart. Används för att
// verifiera SMTP-vägen manuellt:
//
//	MAIL_SURVEY=1 MAIL_SMTP_ADDR=10.10.10.103:465 \
//	  MAIL_USERNAME=... MAIL_PASSWORD=... MAIL_FROM=... MAIL_TO=... \
//	  MAIL_INSECURE_TLS=true go test ./internal/mailer -run TestSendRealEmail -v
func TestSendRealEmail(t *testing.T) {
	if os.Getenv("MAIL_SURVEY") == "" {
		t.Skip("sätt MAIL_SURVEY=1 för att skicka ett riktigt mejl")
	}

	config := Config{
		Addr:        os.Getenv("MAIL_SMTP_ADDR"),
		Username:    os.Getenv("MAIL_USERNAME"),
		Password:    os.Getenv("MAIL_PASSWORD"),
		From:        os.Getenv("MAIL_FROM"),
		ReplyTo:     os.Getenv("MAIL_REPLY_TO"),
		To:          splitAddresses(os.Getenv("MAIL_TO")),
		InsecureTLS: os.Getenv("MAIL_INSECURE_TLS") == "true",
	}

	mailer := New(config)
	if !mailer.Enabled() {
		t.Fatal("mailern är inte konfigurerad")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := mailer.Send(ctx, "Test av mejlnotisen från STK",
		"Det här är ett test av mejlnotisen för konflikter. Ignorera mejlet.\n"); err != nil {
		t.Fatalf("Send: %v", err)
	}

	t.Logf("mejl skickat till %v", config.To)
}

// splitAddresses delar en kommaseparerad adresslista.
func splitAddresses(value string) []string {
	parts := strings.Split(value, ",")
	addresses := make([]string, 0, len(parts))

	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			addresses = append(addresses, trimmed)
		}
	}

	return addresses
}

func TestEnvelopeAddress(t *testing.T) {
	if got := envelopeAddress("Baldershallen <bokning@example.com>"); got != "bokning@example.com" {
		t.Errorf("adress = %q", got)
	}

	if got := envelopeAddress("info@example.com"); got != "info@example.com" {
		t.Errorf("adress = %q", got)
	}
}
