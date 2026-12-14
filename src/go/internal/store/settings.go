package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// GetSettings returnerar alla inställningar som en karta.
func (s *Store) GetSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, fmt.Errorf("store: get settings: %w", err)
	}
	defer rows.Close()

	settings := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("store: scan setting: %w", err)
		}
		settings[key] = value
	}

	return settings, rows.Err()
}

// SettingRow är en inställning med metadata.
type SettingRow struct {
	Key       string
	Value     string
	UpdatedAt time.Time
	UpdatedBy string
}

// ListSettingRows returnerar alla inställningar med metadata.
func (s *Store) ListSettingRows(ctx context.Context) ([]SettingRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value, updated_at, updated_by FROM settings ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("store: list settings: %w", err)
	}
	defer rows.Close()

	settings := []SettingRow{}
	for rows.Next() {
		var row SettingRow
		if err := rows.Scan(&row.Key, &row.Value, &row.UpdatedAt, &row.UpdatedBy); err != nil {
			return nil, fmt.Errorf("store: scan setting: %w", err)
		}
		settings = append(settings, row)
	}

	return settings, rows.Err()
}

// UpsertSetting skapar eller ändrar en inställning och loggar ändringen.
func (s *Store) UpsertSetting(ctx context.Context, key, value, actor string) error {
	previous, err := s.settingValue(ctx, key)
	if err != nil {
		return err
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value, updated_by)
		VALUES ($1, $2, $3)
		ON CONFLICT (key)
		DO UPDATE SET value = EXCLUDED.value,
		              updated_by = EXCLUDED.updated_by,
		              updated_at = NOW()`, key, value, actor)
	if err != nil {
		return fmt.Errorf("store: upsert setting: %w", err)
	}

	before, _ := jsonValue(map[string]string{"value": previous})
	after, _ := jsonValue(map[string]string{"value": value})

	return s.LogChange(ctx, Change{
		Actor:  actor,
		Action: ActionSettingChanged,
		Before: before,
		After:  after,
		Detail: "inställningen " + key + " ändrades",
	})
}

// settingValue läser en inställning, eller tom sträng.
func (s *Store) settingValue(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = $1`, key).Scan(&value)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return "", nil
		}
		return "", fmt.Errorf("store: get setting %s: %w", key, err)
	}

	return value, nil
}

// jsonValue kodar ett värde till JSON.
func jsonValue(value any) ([]byte, error) {
	return json.Marshal(value)
}
