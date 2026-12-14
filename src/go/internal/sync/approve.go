package sync

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/simonbrundin/stk/internal/matchi"
	"github.com/simonbrundin/stk/internal/store"
)

// ErrConflictNotFound betyder att konflikten inte finns.
var ErrConflictNotFound = errors.New("sync: konflikten finns inte")

// ErrConflictHandled betyder att konflikten redan är hanterad.
var ErrConflictHandled = errors.New("sync: konflikten är redan hanterad")

// ErrDryRun betyder att synkroniseringen är en torrkörning.
var ErrDryRun = errors.New("sync: torrkörning - ingen avbokning görs")

// ApproveConflict utför det godkända förslaget för en konflikt.
//
// Ordningen är viktig: medlemmens bokning avbokas först när kommunens tid är
// verifierad, och kommunens bokning görs innan medlemmen bokas om. Kommunen
// har alltid förtur - går ombokningen av medlemmen inte att göra sparas det
// som ett fel på konflikten i stället för att kommunens bokning rullas tillbaka.
func (s *Syncer) ApproveConflict(ctx context.Context, id int64, approvedBy string) (*store.Conflict, error) {
	if s.config.DryRun {
		return nil, ErrDryRun
	}

	conflict, err := s.store.GetConflict(ctx, id)
	if err != nil {
		return nil, err
	}
	if conflict == nil {
		return nil, ErrConflictNotFound
	}
	if conflict.Status != store.ConflictProposed {
		return nil, ErrConflictHandled
	}

	recommendation := conflict.Recommendation

	schedule, err := s.matchiClient.Schedule(ctx, conflict.DesiredStart)
	if err != nil {
		return nil, fmt.Errorf("sync: läsa schemat: %w", err)
	}

	// Medlemmen kan redan ha avbokat själv - då behövs ingen avbokning.
	if conflictsWithMember(schedule, conflict.MatchiCourtName, conflict.DesiredStart, conflict.DesiredEnd) {
		if err := s.matchiClient.Cancel(ctx, conflict.MemberSlotIDs, true); err != nil {
			return s.failConflict(ctx, conflict, fmt.Errorf("avboka medlemmens bokning: %w", err))
		}
	}

	if err := s.bookKommunBooking(ctx, conflict); err != nil {
		// Kommunens bokning gick inte igenom. Försök lägga tillbaka medlemmens
		// bokning på den tid den hade, så att ingen blir utan tid.
		s.restoreMemberBooking(ctx, conflict)

		return s.failConflict(ctx, conflict, fmt.Errorf("boka kommunens tid: %w", err))
	}

	// Medlemmen bokas om enligt förslaget, om förslaget pekar ut en tid.
	if err := s.rebookMember(ctx, conflict, recommendation); err != nil {
		conflict.LastError = fmt.Sprintf("kommunens tid är bokad, men medlemmen kunde inte bokas om automatiskt: %v", err)
	}

	now := time.Now()
	conflict.Status = store.ConflictExecuted
	conflict.ApprovedBy = approvedBy
	conflict.ExecutedAt = &now

	if err := s.store.UpdateConflict(ctx, *conflict); err != nil {
		return nil, err
	}

	if s.invalidateCache != nil {
		s.invalidateCache()
	}

	return conflict, nil
}

// RejectConflict markerar att personalen avvisat förslaget.
func (s *Syncer) RejectConflict(ctx context.Context, id int64, approvedBy string) (*store.Conflict, error) {
	return s.setConflictStatus(ctx, id, store.ConflictRejected, approvedBy)
}

// MarkConflictNotified markerar att medlemmen är kontaktad.
func (s *Syncer) MarkConflictNotified(ctx context.Context, id int64) (*store.Conflict, error) {
	conflict, err := s.setConflictStatus(ctx, id, store.ConflictNotified, "")
	if err != nil {
		return nil, err
	}

	if err := s.store.MarkConflictNotified(ctx, id); err != nil {
		return nil, err
	}

	return conflict, nil
}

// setConflictStatus ändrar status på en konflikt som väntar på hantering.
func (s *Syncer) setConflictStatus(ctx context.Context, id int64, status, approvedBy string) (*store.Conflict, error) {
	conflict, err := s.store.GetConflict(ctx, id)
	if err != nil {
		return nil, err
	}
	if conflict == nil {
		return nil, ErrConflictNotFound
	}
	if conflict.Status != store.ConflictProposed && conflict.Status != store.ConflictExecuted {
		return nil, ErrConflictHandled
	}

	conflict.Status = status
	if approvedBy != "" {
		conflict.ApprovedBy = approvedBy
	}

	if err := s.store.UpdateConflict(ctx, *conflict); err != nil {
		return nil, err
	}

	return conflict, nil
}

// bookKommunBooking bokar kommunens tid i MATCHi.
func (s *Syncer) bookKommunBooking(ctx context.Context, conflict *store.Conflict) error {
	result, err := s.matchiClient.Book(ctx, matchi.BookRequest{
		CourtName:  conflict.MatchiCourtName,
		Start:      conflict.DesiredStart,
		End:        conflict.DesiredEnd,
		CustomerID: s.config.CustomerID,
		Comment:    "Synkad från kommunens bokningssystem",
	})
	if err != nil {
		return err
	}

	return s.store.UpsertBooking(ctx, store.Booking{
		KommunAppointmentID: conflict.KommunAppointmentID,
		KommunResourceID:    conflict.KommunResourceID,
		MatchiCourtID:       conflict.MatchiCourtID,
		MatchiBookingID:     result.BookingID,
		MatchiSlotID:        result.SlotID,
		StartTime:           conflict.DesiredStart,
		EndTime:             conflict.DesiredEnd,
		Status:              StatusSynced,
	})
}

// rebookMember bokar om medlemmen enligt förslaget.
func (s *Syncer) rebookMember(ctx context.Context, conflict *store.Conflict, recommendation Recommendation) error {
	if recommendation.Kind == "" || recommendation.Kind == KindNone {
		return nil
	}

	if conflict.MemberCustomerID == 0 {
		return fmt.Errorf("medlemmens kund-id saknas")
	}

	if recommendation.CourtName == "" {
		return fmt.Errorf("förslaget saknar bana")
	}

	_, err := s.matchiClient.Book(ctx, matchi.BookRequest{
		CourtName:  recommendation.CourtName,
		Start:      recommendation.Start,
		End:        recommendation.End,
		CustomerID: conflict.MemberCustomerID,
		Type:       conflict.MemberType,
		Comment:    "Flyttad av Baldershallen - kommunen har förtur",
	})

	return err
}

// restoreMemberBooking försöker lägga tillbaka medlemmens bokning på den tid
// den hade innan avbokningen.
func (s *Syncer) restoreMemberBooking(ctx context.Context, conflict *store.Conflict) {
	if conflict.MemberCustomerID == 0 {
		return
	}

	_, _ = s.matchiClient.Book(ctx, matchi.BookRequest{
		CourtName:  conflict.MatchiCourtName,
		Start:      conflict.MemberStart,
		End:        conflict.MemberEnd,
		CustomerID: conflict.MemberCustomerID,
		Type:       conflict.MemberType,
		Comment:    "Återställd efter misslyckad kommunbokning",
	})
}

// failConflict sparar att utförandet misslyckades.
func (s *Syncer) failConflict(ctx context.Context, conflict *store.Conflict, cause error) (*store.Conflict, error) {
	conflict.Status = store.ConflictFailed
	conflict.LastError = cause.Error()

	if err := s.store.UpdateConflict(ctx, *conflict); err != nil {
		return nil, err
	}

	if s.invalidateCache != nil {
		s.invalidateCache()
	}

	return conflict, nil
}

// conflictsWithMember avgör om kommunens tid är upptagen på banan.
func conflictsWithMember(schedule *matchi.Schedule, court string, start, end time.Time) bool {
	for _, slot := range schedule.Slots {
		if slot.CourtName != court || slot.Free {
			continue
		}
		if overlapsRange(slot.Start, slot.End, start, end) {
			return true
		}
	}

	return false
}
