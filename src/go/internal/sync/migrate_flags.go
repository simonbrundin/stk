package sync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/simonbrundin/stk/internal/matchi"
	"github.com/simonbrundin/stk/internal/store"
)

// migrateWorkers är hur många bokningar som uppdateras samtidigt.
const migrateWorkers = 2

// MigrationResult sammanfattar en flaggmigrering.
type MigrationResult struct {
	Total     int `json:"total"`
	Checked   int `json:"checked"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	Errors    int `json:"errors"`
}

// ensureFlagsWithRetry uppdaterar en bokning och loggar in igen om sessionen
// hunnit gå ut under den långa körningen.
func (s *Syncer) ensureFlagsWithRetry(ctx context.Context, slotID string) (bool, error) {
	var lastErr error

	for attempt := 1; attempt <= 5; attempt++ {
		changed, err := s.matchiClient.EnsureBookingFlags(ctx, slotID, s.config.StaffCustomerID, true)
		if err == nil {
			return changed, nil
		}

		lastErr = err
		if !errors.Is(err, matchi.ErrUnauthenticated) {
			return false, err
		}

		s.matchiClient.InvalidateSession()
		time.Sleep(time.Duration(attempt) * 300 * time.Millisecond)
	}

	return false, lastErr
}

// MigrateBookingFlags ser till att alla synkade bokningar har personalens kund
// och "Visa kommentar som bokningsinformation" påslaget.
func (s *Syncer) MigrateBookingFlags(ctx context.Context) (*MigrationResult, error) {
	from := time.Now().AddDate(-1, 0, 0)
	to := time.Now().AddDate(2, 0, 0)

	bookings, err := s.store.ListBookingsInRange(ctx, from, to)
	if err != nil {
		return nil, err
	}

	targets := make([]store.Booking, 0, len(bookings))
	for _, booking := range bookings {
		if booking.Status != StatusSynced || booking.MatchiSlotID == "" {
			continue
		}
		targets = append(targets, booking)
	}

	result := &MigrationResult{Total: len(targets)}
	log.Printf("migrering: %d bokningar att kontrollera", len(targets))

	jobs := make(chan store.Booking)
	var (
		wg        sync.WaitGroup
		checked   int64
		updated   int64
		unchanged int64
		failed    int64
	)

	for i := 0; i < migrateWorkers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for booking := range jobs {
				slotID := strings.Split(booking.MatchiSlotID, ",")[0]

				changed, err := s.ensureFlagsWithRetry(ctx, slotID)
				atomic.AddInt64(&checked, 1)

				if err != nil {
					atomic.AddInt64(&failed, 1)
					log.Printf("migrering: bokning %d (%s) misslyckades: %v", booking.KommunAppointmentID, slotID, err)
					continue
				}

				if changed {
					atomic.AddInt64(&updated, 1)
					s.logChange(ctx, store.Change{
						Action:              "flags_updated",
						KommunAppointmentID: booking.KommunAppointmentID,
						MatchiCourtID:       booking.MatchiCourtID,
						MatchiBookingID:     booking.MatchiBookingID,
						MatchiSlotID:        slotID,
						Detail:              fmt.Sprintf("kund=%d och showComment=true", s.config.StaffCustomerID),
					})
				} else {
					atomic.AddInt64(&unchanged, 1)
				}

				if n := atomic.LoadInt64(&checked); n%100 == 0 {
					log.Printf("migrering: %d/%d kontrollerade (uppdaterade %d)", n, len(targets), atomic.LoadInt64(&updated))
				}
			}
		}()
	}

	for _, booking := range targets {
		jobs <- booking
	}
	close(jobs)
	wg.Wait()

	result.Checked = int(checked)
	result.Updated = int(updated)
	result.Unchanged = int(unchanged)
	result.Errors = int(failed)

	return result, nil
}
