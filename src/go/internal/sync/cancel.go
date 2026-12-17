package sync

import (
	"context"
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/simonbrundin/stk/internal/notify"
	"github.com/simonbrundin/stk/internal/store"
)

// MatchiCanceller avbokar bokningar i MATCHi.
type MatchiCanceller interface {
	Cancel(ctx context.Context, slotIDs []string, refund bool) error
}

// CancelBookingStore är databasoperationerna som behövs för att markera en
// manuell avbokning.
type CancelBookingStore interface {
	FindBooking(ctx context.Context, kommunAppointmentID, matchiCourtID int64) (*store.Booking, error)
	SetBookingStatus(ctx context.Context, kommunAppointmentID, matchiCourtID int64, status string) error
	ListCourtMappings(ctx context.Context) ([]store.CourtMapping, error)
	LogChange(ctx context.Context, change store.Change) error
}

// CancellationNotifier meddelar personalen om manuella avbokningar.
type CancellationNotifier interface {
	BookingCancelled(ctx context.Context, notice notify.BookingCancellation) error
}

// CancelRequest är en begäran om att avboka bokningar i MATCHi.
type CancelRequest struct {
	// @Description	MATCHis slot-id:n för bokningarna som ska avbokas
	// @Example		["4a66b2f0-3177-4c9c-a7a5-3a54e44a9737"]
	SlotIDs []string `json:"slot_ids" binding:"required"`

	// @Description	Ge kunden full återbetalning vid avbokningen
	// @Example		true
	Refund bool `json:"refund"`

	// @Description	Kommunbokningens id, när en kommunbokning avbokas
	// @Example		339289
	AppointmentID int64 `json:"appointment_id,omitempty"`

	// @Description	MATCHis id för banan/salen som bokningen ligger på
	// @Example		11344
	MatchiCourtID int64 `json:"matchi_court_id,omitempty"`
}

// CancelBooking godoc
// @Summary		Avboka en bokning i MATCHi
// @Description	Avbokar en bokning utan notis till kunden. Avbokas en kommunbokning markeras den som manuellt avbokad och synkas inte tillbaka, och personalen meddelas via mejl.
// @Tags			matchi
// @Accept			json
// @Produce		json
// @Param			body	body		CancelRequest	true	"Avbokning"
// @Success		204		"No Content"
// @Failure		400		{object}	ErrorResponse
// @Failure		500		{object}	ErrorResponse
// @Failure		502		{object}	ErrorResponse
// @Router			/matchi/bookings/cancel [post]
func CancelBooking(client MatchiCanceller, db CancelBookingStore, notifier CancellationNotifier, invalidate func()) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req CancelRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, ErrorResponse{Error: err.Error()})
			return
		}

		ctx := c.Request.Context()

		if err := client.Cancel(ctx, req.SlotIDs, req.Refund); err != nil {
			c.JSON(http.StatusBadGateway, ErrorResponse{Error: err.Error()})
			return
		}

		if invalidate != nil {
			invalidate()
		}

		if req.AppointmentID > 0 && req.MatchiCourtID > 0 && db != nil {
			if err := markManuallyCancelled(ctx, c, db, notifier, req); err != nil {
				c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
				return
			}
		}

		c.Status(http.StatusNoContent)
	}
}

// markManuallyCancelled markerar en kommunbokning som avbokad i databasen,
// loggar ändringen och meddelar personalen.
func markManuallyCancelled(ctx context.Context, c *gin.Context, db CancelBookingStore, notifier CancellationNotifier, req CancelRequest) error {
	booking, err := db.FindBooking(ctx, req.AppointmentID, req.MatchiCourtID)
	if err != nil {
		return fmt.Errorf("avbokningen gjordes i MATCHi men bokningen kunde inte läsas: %w", err)
	}

	if booking == nil || booking.Status != StatusSynced {
		return nil
	}

	if err := db.SetBookingStatus(ctx, req.AppointmentID, req.MatchiCourtID, StatusManuallyCancelled); err != nil {
		return fmt.Errorf("avbokningen gjordes i MATCHi men kunde inte markeras som manuellt avbokad: %w", err)
	}

	actor := actorFrom(c, "")

	if err := db.LogChange(ctx, store.Change{
		Actor:               actor,
		Action:              store.ActionManuallyCancelled,
		KommunAppointmentID: booking.KommunAppointmentID,
		MatchiCourtID:       booking.MatchiCourtID,
		MatchiBookingID:     booking.MatchiBookingID,
		MatchiSlotID:        booking.MatchiSlotID,
		Before:              map[string]any{"status": booking.Status},
		After:               map[string]any{"status": StatusManuallyCancelled},
		Detail:              "bokningen avbokades manuellt och synkas inte tillbaka",
	}); err != nil {
		log.Printf("sync: kunde inte logga manuell avbokning %d: %v", booking.KommunAppointmentID, err)
	}

	if notifier != nil {
		notice := notify.BookingCancellation{
			AppointmentID: booking.KommunAppointmentID,
			CourtName:     courtNameFor(ctx, db, booking.MatchiCourtID),
			Start:         booking.StartTime,
			End:           booking.EndTime,
			Actor:         actor,
		}

		if err := notifier.BookingCancelled(ctx, notice); err != nil {
			log.Printf("sync: kunde inte skicka mejl om manuell avbokning %d: %v", booking.KommunAppointmentID, err)
		}
	}

	return nil
}

// courtNameFor slår upp MATCHi-banans namn ur kopplingarna.
func courtNameFor(ctx context.Context, db CancelBookingStore, courtID int64) string {
	mappings, err := db.ListCourtMappings(ctx)
	if err == nil {
		for _, mapping := range mappings {
			if mapping.MatchiCourtID == courtID {
				return mapping.MatchiCourtName
			}
		}
	}

	return fmt.Sprintf("bana %d", courtID)
}
