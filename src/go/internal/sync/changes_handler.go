package sync

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/simonbrundin/stk/internal/store"
)

// ListChanges godoc
// @Summary		Lista ändringar
// @Description	Returnerar de senaste raderna ur ändringsloggen, nyast först.
// @Tags			changes
// @Produce		json
// @Param			limit	query	int	false	"Antal rader (1-500)"	default(100)
// @Success		200	{array}	store.Change
// @Failure		500	{object}	ErrorResponse
// @Router			/changes [get]
func ListChanges(db Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := 100
		if value := strings.TrimSpace(c.Query("limit")); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed <= 0 {
				c.JSON(http.StatusBadRequest, ErrorResponse{Error: "limit måste vara ett positiva heltal"})
				return
			}
			limit = parsed
		}

		changes, err := db.ListChanges(c.Request.Context(), limit)
		if err != nil {
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}

		c.JSON(http.StatusOK, changes)
	}
}

// actorFrom avgör vem som gjorde ändringen.
//
// Gatewayen sätter X-Forwarded-User efter OIDC-inloggningen, så i prod
// behövs inget namn i formuläret. Fältet används bara som reserv (t.ex. i
// dev, där ingen inloggning finns).
func actorFrom(c *gin.Context, fallback string) string {
	for _, header := range []string{"X-Forwarded-User", "X-Auth-Request-User"} {
		if value := strings.TrimSpace(c.GetHeader(header)); value != "" {
			return "ui:" + value
		}
	}

	if trimmed := strings.TrimSpace(fallback); trimmed != "" {
		if strings.HasPrefix(trimmed, "ui:") {
			return trimmed
		}

		return "ui:" + trimmed
	}

	return "ui"
}

// settingsStore säkerställer att store.Change används i swagger.
var _ = store.Change{}
