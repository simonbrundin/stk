package matchi

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"
)

// TestSurveyBookingDetails skriver ut MATCHis uppgifter om en bokning.
//
// MATCHI_SURVEY_SLOT=<slot-id> go test ./internal/matchi -run TestSurveyBookingDetails -v
func TestSurveyBookingDetails(t *testing.T) {
	slot := os.Getenv("MATCHI_SURVEY_SLOT")
	if slot == "" {
		t.Skip("sätt MATCHI_SURVEY_SLOT")
	}

	client := NewClient(os.Getenv("MATCHI_BASE_URL"), os.Getenv("MATCHI_USERNAME"),
		os.Getenv("MATCHI_PASSWORD"), 90*time.Second, nil)
	client.SetTOTPSecret(os.Getenv("MATCHI_TOTP_SECRET"))

	ctx := context.Background()
	if err := client.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}

	details, err := client.BookingDetails(ctx, slot)
	if err != nil {
		t.Fatalf("BookingDetails: %v", err)
	}

	t.Logf("bokning=%s kund=%d typ=%s kommentar=%q slot=%s", details.BookingID, details.CustomerID, details.Type, details.Comment, details.SlotID)
}

// TestSurveyBookingForm dumpar formuläret för en bokning till /tmp/form.html.
func TestSurveyBookingForm(t *testing.T) {
	slot := os.Getenv("MATCHI_SURVEY_SLOT")
	if slot == "" {
		t.Skip("sätt MATCHI_SURVEY_SLOT")
	}

	client := NewClient(os.Getenv("MATCHI_BASE_URL"), os.Getenv("MATCHI_USERNAME"),
		os.Getenv("MATCHI_PASSWORD"), 90*time.Second, nil)
	client.SetTOTPSecret(os.Getenv("MATCHI_TOTP_SECRET"))

	ctx := context.Background()
	if err := client.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}

	path := "/facility/booking/bookingForm/s" + slot
	query := url.Values{"slotId": {slot}, "returnUrl": {client.baseURL + "/facility/booking/list"}}
	_, body, err := client.get(ctx, path, query)
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	if err := os.WriteFile("/tmp/form.html", []byte(body), 0o600); err != nil {
		t.Fatalf("skriv: %v", err)
	}

	t.Logf("sparade %d byte till /tmp/form.html", len(body))
}
