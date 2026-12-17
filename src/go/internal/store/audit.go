package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Ändringstyper i change_log.
const (
	ActionCreated           = "created"
	ActionAdopted           = "adopted"
	ActionMoved             = "moved"
	ActionCommentUpdated    = "comment_updated"
	ActionConflictOpened    = "conflict_opened"
	ActionConflictResolved  = "conflict_resolved"
	ActionApproved          = "approved"
	ActionRejected          = "rejected"
	ActionNotified          = "notified"
	ActionOrphanCancelled   = "orphan_cancelled"
	ActionManuallyCancelled = "manually_cancelled"
	ActionRestored          = "restored"
	ActionSettingChanged    = "setting_changed"
)

// Change är en rad i ändringsloggen.
//
// Loggen är append-only: den beskriver vad som faktiskt förändrades, av vem
// och med vilka värden före och efter.
type Change struct {
	// @Description	Löpnummer
	// @Example		12
	ID int64 `json:"id,omitempty"`

	// @Description	Tidpunkten för ändringen
	// @Example		2026-12-14T18:00:00Z
	CreatedAt time.Time `json:"created_at"`

	// @Description	Id för synkkörningen som ändringen hör till
	// @Example		a3f1c2
	RunID string `json:"run_id,omitempty"`

	// @Description	Vem som gjorde ändringen: sync, ui:<användare> eller system
	// @Example		sync
	Actor string `json:"actor"`

	// @Description	Vad som hände
	// @Example		adopted
	Action string `json:"action"`

	// @Description	Id i det kommunala bokningssystemet
	// @Example		351930
	KommunAppointmentID int64 `json:"kommun_appointment_id,omitempty"`

	// @Description	MATCHis id för banan eller salen
	// @Example		11344
	MatchiCourtID int64 `json:"matchi_court_id,omitempty"`

	// @Description	MATCHis boknings-id
	// @Example		112291396
	MatchiBookingID string `json:"matchi_booking_id,omitempty"`

	// @Description	MATCHis slot-id
	// @Example		4a66b2f0-3177-4c9c-a7a5-3a54e44a9737
	MatchiSlotID string `json:"matchi_slot_id,omitempty"`

	// @Description	Värdena före ändringen
	Before map[string]any `json:"before,omitempty"`

	// @Description	Värdena efter ändringen
	After map[string]any `json:"after,omitempty"`

	// @Description	Läsbar förklaring
	// @Example		Adopterade personalens ströbokning
	Detail string `json:"detail,omitempty"`

	// @Description	Fel som uppstod
	Error string `json:"error,omitempty"`
}

// LogChange skriver en rad i ändringsloggen.
func (s *Store) LogChange(ctx context.Context, change Change) error {
	before, err := marshalNullable(change.Before)
	if err != nil {
		return fmt.Errorf("store: koda before: %w", err)
	}
	after, err := marshalNullable(change.After)
	if err != nil {
		return fmt.Errorf("store: koda after: %w", err)
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO change_log (run_id, actor, action, kommun_appointment_id, matchi_court_id,
		                        matchi_booking_id, matchi_slot_id, before, after, detail, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		change.RunID, change.Actor, change.Action, change.KommunAppointmentID, change.MatchiCourtID,
		change.MatchiBookingID, change.MatchiSlotID, before, after, change.Detail, change.Error)
	if err != nil {
		return fmt.Errorf("store: log change: %w", err)
	}

	return nil
}

// ListChanges returnerar de senaste ändringarna.
func (s *Store) ListChanges(ctx context.Context, limit int) ([]Change, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, created_at, run_id, actor, action, kommun_appointment_id, matchi_court_id,
		       matchi_booking_id, matchi_slot_id, before, after, detail, error
		FROM change_log
		ORDER BY id DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list changes: %w", err)
	}
	defer rows.Close()

	changes := []Change{}
	for rows.Next() {
		var (
			change Change
			before []byte
			after  []byte
		)

		if err := rows.Scan(
			&change.ID, &change.CreatedAt, &change.RunID, &change.Actor, &change.Action,
			&change.KommunAppointmentID, &change.MatchiCourtID, &change.MatchiBookingID,
			&change.MatchiSlotID, &before, &after, &change.Detail, &change.Error,
		); err != nil {
			return nil, fmt.Errorf("store: scan change: %w", err)
		}

		if len(before) > 0 {
			_ = json.Unmarshal(before, &change.Before)
		}
		if len(after) > 0 {
			_ = json.Unmarshal(after, &change.After)
		}
		changes = append(changes, change)
	}

	return changes, rows.Err()
}

// marshalNullable kodar ett värde till JSON, eller nil.
func marshalNullable(value map[string]any) ([]byte, error) {
	if value == nil {
		return nil, nil
	}

	return json.Marshal(value)
}

// CleanupChangeLog tar bort loggrader äldre än tidpunkten och returnerar
// antalet borttagna rader.
func (s *Store) CleanupChangeLog(ctx context.Context, before time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM change_log WHERE created_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("store: cleanup change_log: %w", err)
	}

	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, nil
	}

	return deleted, nil
}
