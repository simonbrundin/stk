package sync

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/simonbrundin/stk/internal/store"
)

// SettingDefinition beskriver en inställning som får ändras via API:t.
type SettingDefinition struct {
	// @Description	Nyckeln som används i databasen
	// @Example		sync.days
	Key string `json:"key"`

	// @Description	Värdet som används nu
	// @Example		21
	Value string `json:"value"`

	// @Description	Värdet som används när raden saknas
	// @Example		21
	Default string `json:"default"`

	// @Description	Typ av värde: int, bool, text eller regex
	// @Example		int
	Type string `json:"type"`

	// @Description	Vad inställningen styr
	// @Example		Hur många dygn ändringsloopen speglar
	Description string `json:"description"`

	// @Description	När inställningen ändrades senast
	// @Example		2026-12-14T18:00:00Z
	UpdatedAt *time.Time `json:"updated_at,omitempty"`

	// @Description	Vem som ändrade inställningen senast
	// @Example		anna
	UpdatedBy string `json:"updated_by,omitempty"`
}

// settingsRegistry är de inställningar som får ändras via API:t.
func settingsRegistry() []SettingDefinition {
	return []SettingDefinition{
		{
			Key:         "sync.organization_filter",
			Default:     "",
			Type:        "regex",
			Description: "Reguljärt uttryck som filtrerar vilka organisationer som speglas (tomt = alla)",
		},
		{
			Key:         "sync.days",
			Default:     strconv.Itoa(DefaultDays),
			Type:        "int",
			Description: "Hur många dygn ändringsloopen speglar",
		},
		{
			Key:         "verify.days",
			Default:     strconv.Itoa(DefaultVerifyDays),
			Type:        "int",
			Description: "Hur många dygn den dagliga avstämningen täcker",
		},
		{
			Key:         "sync.remove_orphans",
			Default:     "false",
			Type:        "bool",
			Description: "Avboka bokningar som försvunnit ur kommunens system",
		},
		{
			Key:         "sync.update_comments",
			Default:     "false",
			Type:        "bool",
			Description: "Spegla kommunens beskrivning till MATCHis kommentar",
		},
		{
			Key:         "matchi.staff_customer_id",
			Default:     strconv.FormatInt(DefaultStaffCustomerID, 10),
			Type:        "int",
			Description: "MATCHis kund-id för personalens egna bokningar (BAB ströbokning)",
		},
	}
}

// ListSettings godoc
// @Summary		Lista inställningar
// @Description	Returnerar alla inställningar med nuvarande värde, standardvärde och metadata.
// @Tags			settings
// @Produce		json
// @Success		200	{array}	SettingDefinition
// @Failure		500	{object}	ErrorResponse
// @Router			/settings [get]
func ListSettings(db Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		settings, err := listSettings(c, db)
		if err != nil {
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}

		c.JSON(http.StatusOK, settings)
	}
}

// UpdateSetting godoc
// @Summary		Ändra en inställning
// @Description	Validerar och sparar en inställning. Ändringen loggas i ändringsloggen.
// @Tags			settings
// @Accept			json
// @Produce		json
// @Param			key		path	string			true	"Inställningens nyckel"
// @Param			body	body	settingRequest	true	"Nytt värde"
// @Success		200	{object}	SettingDefinition
// @Failure		400	{object}	ErrorResponse
// @Failure		404	{object}	ErrorResponse
// @Failure		500	{object}	ErrorResponse
// @Router			/settings/{key} [put]
func UpdateSetting(db Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.Param("key")

		var req settingRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, ErrorResponse{Error: err.Error()})
			return
		}

		definition, ok := findSetting(key)
		if !ok {
			c.JSON(http.StatusNotFound, ErrorResponse{Error: fmt.Sprintf("okänd inställning %q", key)})
			return
		}

		value, err := validateSetting(definition, req.Value)
		if err != nil {
			c.JSON(http.StatusBadRequest, ErrorResponse{Error: err.Error()})
			return
		}

		if err := db.UpsertSetting(c.Request.Context(), key, value, actorFrom(c, req.UpdatedBy)); err != nil {
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}

		settings, err := listSettings(c, db)
		if err != nil {
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}

		for _, setting := range settings {
			if setting.Key == key {
				c.JSON(http.StatusOK, setting)
				return
			}
		}

		c.JSON(http.StatusOK, definition)
	}
}

// settingRequest är body för att ändra en inställning.
type settingRequest struct {
	// @Description	Nytt värde
	// @Example		21
	Value string `json:"value"`

	// @Description	Vem som ändrar
	// @Example		anna
	UpdatedBy string `json:"updated_by"`
}

// listSettings slår ihop registret med sparade värden.
func listSettings(c *gin.Context, db Store) ([]SettingDefinition, error) {
	rows, err := db.ListSettingRows(c.Request.Context())
	if err != nil {
		return nil, err
	}

	byKey := map[string]store.SettingRow{}
	for _, row := range rows {
		byKey[row.Key] = row
	}

	settings := settingsRegistry()
	for i := range settings {
		settings[i].Value = settings[i].Default

		if row, ok := byKey[settings[i].Key]; ok {
			settings[i].Value = row.Value
			updatedAt := row.UpdatedAt
			settings[i].UpdatedAt = &updatedAt
			settings[i].UpdatedBy = row.UpdatedBy
		}
	}

	return settings, nil
}

// findSetting hittar en definition i registret.
func findSetting(key string) (SettingDefinition, bool) {
	for _, definition := range settingsRegistry() {
		if definition.Key == key {
			return definition, true
		}
	}

	return SettingDefinition{}, false
}

// validateSetting normaliserar och kontrollerar ett värde.
func validateSetting(definition SettingDefinition, value string) (string, error) {
	trimmed := strings.TrimSpace(value)

	switch definition.Type {
	case "int":
		parsed, err := strconv.Atoi(trimmed)
		if err != nil {
			return "", fmt.Errorf("%s måste vara ett heltal", definition.Key)
		}
		if (definition.Key == "sync.days" || definition.Key == "verify.days") && (parsed < 1 || parsed > 183) {
			return "", fmt.Errorf("%s måste vara mellan 1 och 183", definition.Key)
		}
		if parsed <= 0 {
			return "", fmt.Errorf("%s måste vara större än 0", definition.Key)
		}

		return strconv.Itoa(parsed), nil
	case "bool":
		if trimmed != "true" && trimmed != "false" {
			return "", fmt.Errorf("%s måste vara true eller false", definition.Key)
		}

		return trimmed, nil
	case "regex":
		if trimmed == "" {
			return "", nil
		}
		if _, err := regexp.Compile(trimmed); err != nil {
			return "", fmt.Errorf("%s är inte ett giltigt reguljärt uttryck: %v", definition.Key, err)
		}

		return trimmed, nil
	default:
		return trimmed, nil
	}
}
