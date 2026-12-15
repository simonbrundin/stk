package matchi

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestSurveySetShowComment sätter showComment på en bokning och läser tillbaka.
func TestSurveySetShowComment(t *testing.T) {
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

	before, err := client.bookingFormFields(ctx, slot)
	if err != nil {
		t.Fatalf("form: %v", err)
	}
	t.Logf("före: id=%s kund=%s kommentar=%q showComment=%q",
		before.Get("id"), before.Get("customerId"), before.Get("comments"), before.Get("showComment"))

	if err := client.SetShowComment(ctx, slot, true); err != nil {
		t.Fatalf("SetShowComment: %v", err)
	}

	after, err := client.bookingFormFields(ctx, slot)
	if err != nil {
		t.Fatalf("form efter: %v", err)
	}
	t.Logf("efter: id=%s kund=%s kommentar=%q showComment=%q",
		after.Get("id"), after.Get("customerId"), after.Get("comments"), after.Get("showComment"))

	if before.Get("id") != after.Get("id") || before.Get("comments") != after.Get("comments") {
		t.Errorf("bokningen ändrades oavsiktligt")
	}
}
