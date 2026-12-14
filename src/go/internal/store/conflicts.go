package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Status för en konflikt.
const (
	// ConflictProposed väntar på att en anställd godkänner ett förslag.
	ConflictProposed = "proposed"

	// ConflictRejected betyder att personalen avvisat förslaget.
	ConflictRejected = "rejected"

	// ConflictExecuted betyder att avbokning och ombokning är genomförd.
	ConflictExecuted = "executed"

	// ConflictNotified betyder att medlemmen är kontaktad.
	ConflictNotified = "notified"

	// ConflictResolved betyder att konflikten försvann av sig själv,
	// t.ex. genom att medlemmen avbokade själv.
	ConflictResolved = "resolved"

	// ConflictFailed betyder att utförandet misslyckades och kräver en
	// människa.
	ConflictFailed = "failed"
)

// Conflict är en bokning där kommunen behöver en tid som redan är bokad i
// MATCHi. Kommunen har förtur, men medlemmen får bara flyttas efter att en
// anställd godkänt förslaget.
type Conflict struct {
	// @Description	Konfliktens id
	// @Example		12
	ID int64 `json:"id"`

	// @Description	Id i det kommunala bokningssystemet
	// @Example		351930
	KommunAppointmentID int64 `json:"kommun_appointment_id"`

	// @Description	Resursens id i det kommunala bokningssystemet
	// @Example		628
	KommunResourceID int64 `json:"kommun_resource_id"`

	// @Description	MATCHis id för banan eller salen
	// @Example		11344
	MatchiCourtID int64 `json:"matchi_court_id"`

	// @Description	MATCHis namn för banan eller salen
	// @Example		1. Idrottshall
	MatchiCourtName string `json:"matchi_court_name"`

	// @Description	Kommunens önskade starttid
	// @Example		2026-11-06T18:00:00+01:00
	DesiredStart time.Time `json:"desired_start"`

	// @Description	Kommunens önskade sluttid
	// @Example		2026-11-06T19:30:00+01:00
	DesiredEnd time.Time `json:"desired_end"`

	// @Description	Medlemmens boknings-id i MATCHi
	// @Example		112291396
	MemberBookingID string `json:"member_booking_id,omitempty"`

	// @Description	Medlemmens slot-id:n i MATCHi
	// @Example		["4a66b2f0-3177-4c9c-a7a5-3a54e44a9737"]
	MemberSlotIDs []string `json:"member_slot_ids,omitempty"`

	// @Description	Medlemmens starttid
	// @Example		2026-11-06T18:00:00+01:00
	MemberStart time.Time `json:"member_start"`

	// @Description	Medlemmens sluttid
	// @Example		2026-11-06T20:00:00+01:00
	MemberEnd time.Time `json:"member_end"`

	// @Description	Det schemat visar om medlemmens bokning, t.ex. namn
	// @Example		Anna S.
	MemberTitle string `json:"member_title,omitempty"`

	// @Description	Medlemmens kund-id i MATCHi, om det gick att läsa
	// @Example		4129789
	MemberCustomerID int64 `json:"member_customer_id,omitempty"`

	// @Description	Medlemmens bokningstyp i MATCHi
	// @Example		DEFAULT
	MemberType string `json:"member_type,omitempty"`

	// @Description	Förslag på hur medlemmen kan flyttas
	Recommendation Recommendation `json:"recommendation"`

	// @Description	Konfliktens status: proposed, executed, notified, rejected, resolved eller failed
	// @Example		proposed
	Status string `json:"status"`

	// @Description	Vem som godkände förslaget
	// @Example		anna
	ApprovedBy string `json:"approved_by,omitempty"`

	// @Description	Tidpunkten då personalen meddelades
	NotifiedAt *time.Time `json:"notified_at,omitempty"`

	// @Description	Tidpunkten då avbokningen genomfördes
	ExecutedAt *time.Time `json:"executed_at,omitempty"`

	// @Description	Fel som uppstod vid utförandet
	LastError string `json:"last_error,omitempty"`

	// @Description	Tidpunkten när konflikten skapades
	CreatedAt time.Time `json:"created_at"`

	// @Description	Tidpunkten när konflikten senast ändrades
	UpdatedAt time.Time `json:"updated_at"`
}

// UpsertConflict skapar eller uppdaterar en konflikt.
//
// Bara konflikter som fortfarande väntar på godkännande uppdateras - en
// konflikt som redan hanterats skrivs aldrig över. created anger om raden
// skapades nu, så att personalen bara meddelas en gång per konflikt.
func (s *Store) UpsertConflict(ctx context.Context, conflict Conflict) (Conflict, bool, error) {
	slotIDs := encodeStringList(conflict.MemberSlotIDs)

	recommendation, err := json.Marshal(conflict.Recommendation)
	if err != nil {
		return Conflict{}, false, fmt.Errorf("store: koda förslag: %w", err)
	}

	row := s.db.QueryRowContext(ctx, `
		INSERT INTO conflicts (kommun_appointment_id, kommun_resource_id, matchi_court_id,
		                       matchi_court_name, desired_start, desired_end, member_booking_id,
		                       member_slot_ids, member_start, member_end, member_title,
		                       member_customer_id, member_type, recommendation, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (kommun_appointment_id, matchi_court_id)
		DO UPDATE SET matchi_court_name  = EXCLUDED.matchi_court_name,
		              desired_start      = EXCLUDED.desired_start,
		              desired_end        = EXCLUDED.desired_end,
		              member_booking_id  = EXCLUDED.member_booking_id,
		              member_slot_ids    = EXCLUDED.member_slot_ids,
		              member_start       = EXCLUDED.member_start,
		              member_end         = EXCLUDED.member_end,
		              member_title       = EXCLUDED.member_title,
		              member_customer_id = EXCLUDED.member_customer_id,
		              member_type        = EXCLUDED.member_type,
		              recommendation     = EXCLUDED.recommendation,
		              updated_at         = NOW()
		WHERE conflicts.status = $16
		RETURNING id, (xmax = 0) AS created`,
		conflict.KommunAppointmentID, conflict.KommunResourceID, conflict.MatchiCourtID,
		conflict.MatchiCourtName, conflict.DesiredStart, conflict.DesiredEnd,
		conflict.MemberBookingID, slotIDs, conflict.MemberStart, conflict.MemberEnd,
		conflict.MemberTitle, conflict.MemberCustomerID, conflict.MemberType,
		recommendation, ConflictProposed, ConflictProposed)

	var id int64
	var created bool

	err = row.Scan(&id, &created)
	if err == sql.ErrNoRows {
		// Konflikten finns redan och är hanterad - lämna den orörd.
		existing, err := s.findConflictByAppointment(ctx, conflict.KommunAppointmentID, conflict.MatchiCourtID)
		if err != nil {
			return Conflict{}, false, err
		}

		return *existing, false, nil
	}
	if err != nil {
		return Conflict{}, false, fmt.Errorf("store: upsert conflict: %w", err)
	}

	conflict.ID = id
	conflict.Status = ConflictProposed

	if created {
		now := time.Now()
		conflict.CreatedAt = now
		conflict.UpdatedAt = now
	}

	return conflict, created, nil
}

// ListConflicts returnerar konflikter med en given status.
//
// Tom status returnerar alla konflikter, nyast först.
func (s *Store) ListConflicts(ctx context.Context, status string) ([]Conflict, error) {
	query := `
		SELECT id, kommun_appointment_id, kommun_resource_id, matchi_court_id, matchi_court_name,
		       desired_start, desired_end, member_booking_id, member_slot_ids, member_start,
		       member_end, member_title, member_customer_id, member_type, recommendation,
		       status, approved_by, notified_at, executed_at, last_error, created_at, updated_at
		FROM conflicts`

	args := []any{}
	if status != "" {
		query += ` WHERE status = $1`
		args = append(args, status)
	}

	query += ` ORDER BY desired_start, id`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list conflicts: %w", err)
	}
	defer rows.Close()

	conflicts := []Conflict{}
	for rows.Next() {
		conflict, err := scanConflict(rows)
		if err != nil {
			return nil, err
		}
		conflicts = append(conflicts, *conflict)
	}

	return conflicts, rows.Err()
}

// ListUnnotifiedConflicts returnerar konflikter som väntar på att personalen
// ska meddelas. De kan ha misslyckats vid första försöket, t.ex. på grund av
// rate limit hos mejlservern.
func (s *Store) ListUnnotifiedConflicts(ctx context.Context) ([]Conflict, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, kommun_appointment_id, kommun_resource_id, matchi_court_id, matchi_court_name,
		       desired_start, desired_end, member_booking_id, member_slot_ids, member_start,
		       member_end, member_title, member_customer_id, member_type, recommendation,
		       status, approved_by, notified_at, executed_at, last_error, created_at, updated_at
		FROM conflicts
		WHERE status = $1 AND notified_at IS NULL
		ORDER BY id`, ConflictProposed)
	if err != nil {
		return nil, fmt.Errorf("store: list unnotified conflicts: %w", err)
	}
	defer rows.Close()

	conflicts := []Conflict{}
	for rows.Next() {
		conflict, err := scanConflict(rows)
		if err != nil {
			return nil, err
		}
		conflicts = append(conflicts, *conflict)
	}

	return conflicts, rows.Err()
}

// GetConflict returnerar en konflikt.
func (s *Store) GetConflict(ctx context.Context, id int64) (*Conflict, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, kommun_appointment_id, kommun_resource_id, matchi_court_id, matchi_court_name,
		       desired_start, desired_end, member_booking_id, member_slot_ids, member_start,
		       member_end, member_title, member_customer_id, member_type, recommendation,
		       status, approved_by, notified_at, executed_at, last_error, created_at, updated_at
		FROM conflicts
		WHERE id = $1`, id)

	conflict, err := scanConflict(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return conflict, nil
}

// UpdateConflict skriver konfliktens status, utförare, fel och tidsstämplar.
func (s *Store) UpdateConflict(ctx context.Context, conflict Conflict) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE conflicts
		SET status       = $2,
		    approved_by  = $3,
		    executed_at  = $4,
		    last_error   = $5,
		    updated_at   = NOW()
		WHERE id = $1`,
		conflict.ID, conflict.Status, conflict.ApprovedBy, conflict.ExecutedAt, conflict.LastError)
	if err != nil {
		return fmt.Errorf("store: update conflict: %w", err)
	}

	return nil
}

// MarkConflictNotified sparar att personalen har meddelats.
func (s *Store) MarkConflictNotified(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE conflicts
		SET notified_at = NOW(), updated_at = NOW()
		WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("store: mark conflict notified: %w", err)
	}

	return nil
}

// FindConflict letar upp en konflikt på kommunens bokning.
func (s *Store) FindConflict(ctx context.Context, appointmentID, courtID int64) (*Conflict, error) {
	return s.findConflictByAppointment(ctx, appointmentID, courtID)
}

// findConflictByAppointment letar upp en konflikt på kommunens bokning.
func (s *Store) findConflictByAppointment(ctx context.Context, appointmentID, courtID int64) (*Conflict, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, kommun_appointment_id, kommun_resource_id, matchi_court_id, matchi_court_name,
		       desired_start, desired_end, member_booking_id, member_slot_ids, member_start,
		       member_end, member_title, member_customer_id, member_type, recommendation,
		       status, approved_by, notified_at, executed_at, last_error, created_at, updated_at
		FROM conflicts
		WHERE kommun_appointment_id = $1 AND matchi_court_id = $2`, appointmentID, courtID)

	conflict, err := scanConflict(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return conflict, nil
}

// scanConflict läser en konfliktrad.
func scanConflict(row rowScanner) (*Conflict, error) {
	var (
		conflict          Conflict
		slotIDs           string
		rawRecommendation []byte
		createdAt         time.Time
		updatedAt         time.Time
	)

	if err := row.Scan(
		&conflict.ID,
		&conflict.KommunAppointmentID,
		&conflict.KommunResourceID,
		&conflict.MatchiCourtID,
		&conflict.MatchiCourtName,
		&conflict.DesiredStart,
		&conflict.DesiredEnd,
		&conflict.MemberBookingID,
		&slotIDs,
		&conflict.MemberStart,
		&conflict.MemberEnd,
		&conflict.MemberTitle,
		&conflict.MemberCustomerID,
		&conflict.MemberType,
		&rawRecommendation,
		&conflict.Status,
		&conflict.ApprovedBy,
		&conflict.NotifiedAt,
		&conflict.ExecutedAt,
		&conflict.LastError,
		&createdAt,
		&updatedAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, err
		}

		return nil, fmt.Errorf("store: scan conflict: %w", err)
	}

	conflict.MemberSlotIDs = decodeStringList(slotIDs)

	if len(rawRecommendation) > 0 {
		if err := json.Unmarshal(rawRecommendation, &conflict.Recommendation); err != nil {
			return nil, fmt.Errorf("store: tolka förslag: %w", err)
		}
	}
	conflict.CreatedAt = createdAt
	conflict.UpdatedAt = updatedAt

	return &conflict, nil
}

// encodeStringList gör om en lista till en kommaseparerad sträng.
func encodeStringList(values []string) string {
	return strings.Join(values, ",")
}

// decodeStringList gör om en kommaseparerad sträng till en lista.
func decodeStringList(value string) []string {
	if value == "" {
		return nil
	}

	return strings.Split(value, ",")
}
