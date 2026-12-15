package matchi

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestSurveyUpdateOne uppdaterar en bokning och läser sedan ett annat formulär
// för att se om sessionen håller efter en POST.
func TestSurveyUpdateOne(t *testing.T) {
	slot := os.Getenv("MATCHI_SURVEY_SLOT")
	other := os.Getenv("MATCHI_SURVEY_OTHER")
	if slot == "" || other == "" {
		t.Skip("sätt MATCHI_SURVEY_SLOT och MATCHI_SURVEY_OTHER")
	}

	client := NewClient(os.Getenv("MATCHI_BASE_URL"), os.Getenv("MATCHI_USERNAME"),
		os.Getenv("MATCHI_PASSWORD"), 90*time.Second, nil)
	client.SetTOTPSecret(os.Getenv("MATCHI_TOTP_SECRET"))

	ctx := context.Background()

	// Ingen Login() här - EnsureBookingFlags ska själv logga in.
	changed, err := client.EnsureBookingFlags(ctx, slot, 4129789, true)
	t.Logf("uppdatera %s: changed=%t err=%v", slot[:8], changed, err)

	fields, err := client.bookingFormFields(ctx, other)
	if err != nil {
		t.Logf("form efter POST misslyckades: %v", err)
	} else {
		t.Logf("form efter POST ok: id=%s kund=%s", fields.Get("id"), fields.Get("customerId"))
	}
}
