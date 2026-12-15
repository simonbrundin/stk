package matchi

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestSurveyManyForms läser bokningsformulär för flera slottar i följd.
func TestSurveyManyForms(t *testing.T) {
	slots := os.Getenv("MATCHI_SURVEY_SLOTS")
	if slots == "" {
		t.Skip("sätt MATCHI_SURVEY_SLOTS")
	}

	client := NewClient(os.Getenv("MATCHI_BASE_URL"), os.Getenv("MATCHI_USERNAME"),
		os.Getenv("MATCHI_PASSWORD"), 90*time.Second, nil)
	client.SetTOTPSecret(os.Getenv("MATCHI_TOTP_SECRET"))

	ctx := context.Background()
	if err := client.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}

	for i, slot := range strings.Split(slots, ",") {
		start := time.Now()
		fields, err := client.bookingFormFields(ctx, slot)
		if err != nil {
			t.Logf("%d %s FEL efter %s: %v", i, slot[:8], time.Since(start).Round(time.Millisecond), err)
			continue
		}
		t.Logf("%d %s OK id=%s efter %s", i, slot[:8], fields.Get("id"), time.Since(start).Round(time.Millisecond))
	}
}
