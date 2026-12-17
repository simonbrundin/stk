package sync

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/simonbrundin/stk/internal/store"
)

func postCancel(t *testing.T, handler gin.HandlerFunc, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.POST("/matchi/bookings/cancel", handler)

	req := httptest.NewRequest(http.MethodPost, "/matchi/bookings/cancel", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

func seedSyncedBooking(t *testing.T, db *fakeStore, start, end time.Time) {
	t.Helper()

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-1",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
		Status:              StatusSynced,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}
}

func TestCancelBookingMarksKommunBookingManuallyCancelled(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	client := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})
	seedSyncedBooking(t, db, start, end)
	notifier := &fakeNotifier{}

	invalidated := false
	handler := CancelBooking(client, db, notifier, func() { invalidated = true })

	rec := postCancel(t, handler,
		`{"slot_ids":["slot-1"],"refund":true,"appointment_id":1,"matchi_court_id":11344}`,
		map[string]string{"X-Forwarded-User": "anna"})

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, vill ha 204: %s", rec.Code, rec.Body.String())
	}

	if len(client.cancel) != 1 || client.cancel[0] != "slot-1" {
		t.Errorf("avbokade %v, vill ha slot-1", client.cancel)
	}

	if len(client.refunded) != 1 || !client.refunded[0] {
		t.Errorf("refund = %v, vill ha true", client.refunded)
	}

	if !invalidated {
		t.Error("cachen tömdes inte")
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bokningen: %v", err)
	}

	if booking.Status != StatusManuallyCancelled {
		t.Errorf("status = %q, vill ha %q", booking.Status, StatusManuallyCancelled)
	}

	if len(db.changes) != 1 {
		t.Fatalf("ändringsloggen har %d rader, vill ha 1", len(db.changes))
	}

	change := db.changes[0]
	if change.Action != store.ActionManuallyCancelled {
		t.Errorf("action = %q, vill ha %q", change.Action, store.ActionManuallyCancelled)
	}

	if change.Actor != "ui:anna" {
		t.Errorf("actor = %q, vill ha ui:anna", change.Actor)
	}

	if len(notifier.cancelled) != 1 {
		t.Fatalf("mejl skickades %d gånger, vill ha 1", len(notifier.cancelled))
	}

	notice := notifier.cancelled[0]
	if notice.AppointmentID != 1 || notice.CourtName != "1. Idrottshall" || !notice.Start.Equal(start) || !notice.End.Equal(end) {
		t.Errorf("notisen = %+v", notice)
	}

	if notice.Actor != "ui:anna" {
		t.Errorf("notisens avbokare = %q, vill ha ui:anna", notice.Actor)
	}
}

func TestCancelBookingOfMemberDoesNotMarkKommunBooking(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	client := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})
	seedSyncedBooking(t, db, start, end)
	notifier := &fakeNotifier{}

	handler := CancelBooking(client, db, notifier, nil)

	rec := postCancel(t, handler, `{"slot_ids":["slot-1"],"refund":true}`, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, vill ha 204: %s", rec.Code, rec.Body.String())
	}

	if len(client.cancel) != 1 {
		t.Fatalf("avbokade %d gånger, vill ha 1", len(client.cancel))
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bokningen: %v", err)
	}

	if booking.Status != StatusSynced {
		t.Errorf("status = %q, vill ha %q - medlemsavbokning ska inte markera kommunbokningen", booking.Status, StatusSynced)
	}

	if len(db.changes) != 0 {
		t.Errorf("ändringsloggen ändrades: %+v", db.changes)
	}

	if len(notifier.cancelled) != 0 {
		t.Errorf("mejl skickades: %+v", notifier.cancelled)
	}
}

func TestCancelBookingLeavesStatusWhenMatchiFails(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	client := &fakeMatchi{cancelErr: errors.New("matchi: avbokningen misslyckades")}
	db := newFakeStore([]store.CourtMapping{testMapping()})
	seedSyncedBooking(t, db, start, end)
	notifier := &fakeNotifier{}

	handler := CancelBooking(client, db, notifier, nil)

	rec := postCancel(t, handler,
		`{"slot_ids":["slot-1"],"refund":true,"appointment_id":1,"matchi_court_id":11344}`,
		nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, vill ha 502: %s", rec.Code, rec.Body.String())
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bokningen: %v", err)
	}

	if booking.Status != StatusSynced {
		t.Errorf("status = %q, vill ha %q", booking.Status, StatusSynced)
	}

	if len(notifier.cancelled) != 0 {
		t.Errorf("mejl skickades trots misslyckad avbokning: %+v", notifier.cancelled)
	}
}
