package sync

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/simonbrundin/stk/internal/actorsmartbook"
	"github.com/simonbrundin/stk/internal/matchi"
	"github.com/simonbrundin/stk/internal/store"
)

// maxSamples är hur många exempel rapporten visar.
const maxSamples = 20

// preflight beskriver vad en skarp körning skulle göra, utan att skriva
// något i MATCHi eller databasen.
func (s *Syncer) preflight(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, start, end time.Time, courtNames []string, schedules map[string]*matchi.Schedule, ranges map[string][]timeRange, report *Report) {
	existing, err := s.store.FindBooking(ctx, appointment.ID, court.MatchiCourtID)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte läsa bokning %d: %v", appointment.ID, err))
		return
	}

	if existing != nil && existing.Status == StatusSynced &&
		existing.StartTime.Equal(start) && existing.EndTime.Equal(end) {
		report.Unchanged++
		return
	}

	schedule, err := s.schedule(ctx, schedules, start)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte läsa schemat i MATCHi: %v", err))
		return
	}

	state, occupied := classifyRange(schedule, court.MatchiCourtName, start, end, ranges[court.MatchiCourtName])

	switch state {
	case rangeFree:
		report.Created++
	case rangeAdopted:
		report.Adopted++
		if existing != nil && existing.Status == StatusConflict {
			report.ResolvedConflicts++
		}
	case rangeOccupied:
		report.Conflicts++
		if len(report.Samples) < maxSamples {
			report.Samples = append(report.Samples, formatSample(appointment, court, start, end, occupied))
		}
	}
}

// Vilka tillstånd en kommunbokning kan ha i MATCHi.
const (
	rangeFree     = "free"
	rangeAdopted  = "adopted"
	rangeOccupied = "occupied"
)

// classifyRange avgör vad som skulle hända med tiden i MATCHi.
func classifyRange(schedule *matchi.Schedule, court string, start, end time.Time, kommun []timeRange) (string, []matchi.Slot) {
	if spansFree(schedule, court, start, end) {
		return rangeFree, nil
	}

	if _, ok := matchingBookedSlot(schedule, court, start, end, kommun); ok {
		return rangeAdopted, nil
	}

	occupied := make([]matchi.Slot, 0)
	for _, slot := range schedule.Slots {
		if slot.Free || !strings.EqualFold(slot.CourtName, court) {
			continue
		}
		if overlapsRange(slot.Start, slot.End, start, end) {
			occupied = append(occupied, slot)
		}
	}

	return rangeOccupied, occupied
}

// formatSample beskriver en konflikt kort, så att rapporten går att läsa.
func formatSample(appointment actorsmartbook.Appointment, court store.CourtMapping, start, end time.Time, occupied []matchi.Slot) string {
	titles := make([]string, 0, 3)
	seen := map[string]bool{}

	for _, slot := range occupied {
		label := strings.TrimSpace(slot.Title)
		if label == "" {
			label = slot.BookingID
		}
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		titles = append(titles, label)
		if len(titles) == 3 {
			break
		}
	}

	return fmt.Sprintf("%s %s-%s %s: %s",
		start.Format("2006-01-02"),
		start.Format("15:04"),
		end.Format("15:04"),
		court.MatchiCourtName,
		strings.Join(titles, ", "))
}
