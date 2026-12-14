package matchi

import (
	"context"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestSurveyCancelForm hämtar MATCHis avbokningsformulär och skriver HTML:en
// till /tmp/cancelform.html. Formuläret avbokar ingenting - det är bara
// steget innan den riktiga avbokningen.
//
// Körs bara när MATCHI_SURVEY är satt:
//
//	MATCHI_SURVEY=1 MATCHI_USERNAME=... MATCHI_PASSWORD=... \
//	  go test ./internal/matchi -run TestSurveyCancelForm -v
func TestSurveyCancelForm(t *testing.T) {
	if os.Getenv("MATCHI_SURVEY") == "" {
		t.Skip("sätt MATCHI_SURVEY=1 för att köra")
	}

	client := NewClient(
		os.Getenv("MATCHI_BASE_URL"),
		os.Getenv("MATCHI_USERNAME"),
		os.Getenv("MATCHI_PASSWORD"),
		90*time.Second,
		nil,
	)
	client.SetTOTPSecret(os.Getenv("MATCHI_TOTP_SECRET"))

	ctx := context.Background()
	if err := client.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}

	slot, day := findBookedSlotForSurvey(t, ctx, client)
	t.Logf("bokad slot: %s %s-%s bana=%q bokning=%q titel=%q",
		day.Format("2006-01-02"), slot.Start.Format("15:04"), slot.End.Format("15:04"),
		slot.CourtName, slot.BookingID, slot.Title)

	_, body, err := client.postForm(ctx, "/facility/booking/cancelForm", url.Values{
		"cancelSlotsData": {slot.SlotID},
		"returnUrl":       {client.baseURL + "/facility/booking/list"},
	})
	if err != nil {
		t.Fatalf("cancelForm: %v", err)
	}

	if err := os.WriteFile("/tmp/cancelform.html", []byte(body), 0o600); err != nil {
		t.Fatalf("skriv fil: %v", err)
	}

	t.Logf("sparade %d byte till /tmp/cancelform.html", len(body))
	if message := errorMessage(body); message != "" {
		t.Logf("MATCHi svarade: %s", message)
	}
}

// findBookedSlotForSurvey letar upp en bokad slot de närmaste två veckorna.
func findBookedSlotForSurvey(t *testing.T, ctx context.Context, client *Client) (Slot, time.Time) {
	t.Helper()

	now := time.Now().In(client.location)
	for offset := 0; offset < 14; offset++ {
		day := now.AddDate(0, 0, offset)
		schedule, err := client.Schedule(ctx, day)
		if err != nil {
			t.Logf("schema %s: %v", day.Format("2006-01-02"), err)
			continue
		}

		for _, slot := range schedule.Slots {
			if slot.Free || slot.BookingID == "" {
				continue
			}

			return slot, day
		}
	}

	t.Skip("hittade ingen bokad slot att undersöka")

	return Slot{}, now
}

// TestSurveyBookingList hämtar MATCHis bokningslista och sparar HTML:en till
// /tmp/bookinglist.html, så att kund-id:n och bokningsrader går att inspektera.
func TestSurveyBookingList(t *testing.T) {
	if os.Getenv("MATCHI_SURVEY") == "" {
		t.Skip("sätt MATCHI_SURVEY=1 för att köra")
	}

	client := NewClient(
		os.Getenv("MATCHI_BASE_URL"),
		os.Getenv("MATCHI_USERNAME"),
		os.Getenv("MATCHI_PASSWORD"),
		90*time.Second,
		nil,
	)
	client.SetTOTPSecret(os.Getenv("MATCHI_TOTP_SECRET"))

	ctx := context.Background()
	if err := client.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}

	_, body, err := client.get(ctx, "/facility/booking/list", nil)
	if err != nil {
		t.Fatalf("bokningslista: %v", err)
	}

	if err := os.WriteFile("/tmp/bookinglist.html", []byte(body), 0o600); err != nil {
		t.Fatalf("skriv fil: %v", err)
	}

	t.Logf("sparade %d byte till /tmp/bookinglist.html", len(body))

	// Bokningsformuläret för en befintlig bokning visar vilken kund den
	// tillhör - det behövs för att kunna boka om åt medlemmen.
	match := regexp.MustCompile(`(/facility/booking/bookingForm/s[0-9a-f-]+\?[^"]+)`).FindStringSubmatch(body)
	if len(match) < 2 {
		t.Skip("hittade ingen bokning att öppna")
	}

	formPath := strings.ReplaceAll(match[1], "&amp;", "&")
	_, formBody, err := client.get(ctx, formPath, nil)
	if err != nil {
		t.Fatalf("bokningsformulär: %v", err)
	}

	if err := os.WriteFile("/tmp/bookingform.html", []byte(formBody), 0o600); err != nil {
		t.Fatalf("skriv fil: %v", err)
	}

	t.Logf("sparade %d byte till /tmp/bookingform.html", len(formBody))
}
