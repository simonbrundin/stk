package sync

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/simonbrundin/stk/internal/store"
)

// ListConflicts godoc
// @Summary		Lista konflikter
// @Description	Returnerar de bokningar där kommunen behöver en tid som redan är bokad i MATCHi. Standard är de som väntar på godkännande.
// @Tags			conflicts
// @Produce		json
// @Param			status	query	string	false	"Status att filtrera på, t.ex. proposed"	default(proposed)
// @Success		200	{array}	store.Conflict
// @Failure		500	{object}	ErrorResponse
// @Router			/conflicts [get]
func ListConflicts(db Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		status := c.DefaultQuery("status", store.ConflictProposed)

		conflicts, err := db.ListConflicts(c.Request.Context(), status)
		if err != nil {
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}

		c.JSON(http.StatusOK, conflicts)
	}
}

// decisionRequest är body för godkännande och avvisande.
type decisionRequest struct {
	// @Description	Namnet på den anställda som beslutat
	// @Example		anna
	ApprovedBy string `json:"approved_by"`
}

// ApproveConflict godoc
// @Summary		Godkänn ett konfliktförslag
// @Description	Avbokar medlemmens bokning, bokar kommunens tid och bokar om medlemmen enligt förslaget. Medlemmen meddelas inte automatiskt.
// @Tags			conflicts
// @Accept			json
// @Produce		json
// @Param			id		path	int				true	"Konfliktens id"
// @Param			body	body	decisionRequest	false	"Vem som godkänner"
// @Success		200	{object}	store.Conflict
// @Failure		400	{object}	ErrorResponse
// @Failure		404	{object}	ErrorResponse
// @Failure		409	{object}	ErrorResponse
// @Failure		500	{object}	ErrorResponse
// @Router			/conflicts/{id}/approve [post]
func ApproveConflict(syncer *Syncer) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := conflictID(c)
		if !ok {
			return
		}

		var req decisionRequest
		_ = c.ShouldBindJSON(&req)

		conflict, err := syncer.ApproveConflict(c.Request.Context(), id, actorFrom(c, req.ApprovedBy))
		if err != nil {
			writeConflictError(c, err)
			return
		}

		c.JSON(http.StatusOK, conflict)
	}
}

// RejectConflict godoc
// @Summary		Avvisa ett konfliktförslag
// @Description	Markerar konflikten som avvisad. Ingenting ändras i MATCHi.
// @Tags			conflicts
// @Accept			json
// @Produce		json
// @Param			id		path	int				true	"Konfliktens id"
// @Param			body	body	decisionRequest	false	"Vem som avvisar"
// @Success		200	{object}	store.Conflict
// @Failure		404	{object}	ErrorResponse
// @Failure		409	{object}	ErrorResponse
// @Router			/conflicts/{id}/reject [post]
func RejectConflict(syncer *Syncer) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := conflictID(c)
		if !ok {
			return
		}

		var req decisionRequest
		_ = c.ShouldBindJSON(&req)

		conflict, err := syncer.RejectConflict(c.Request.Context(), id, actorFrom(c, req.ApprovedBy))
		if err != nil {
			writeConflictError(c, err)
			return
		}

		c.JSON(http.StatusOK, conflict)
	}
}

// MarkConflictNotified godoc
// @Summary		Markera att medlemmen är kontaktad
// @Description	Sparar att personalen har meddelat medlemmen om ändringen.
// @Tags			conflicts
// @Produce		json
// @Param			id	path		int	true	"Konfliktens id"
// @Success		200	{object}	store.Conflict
// @Failure		404	{object}	ErrorResponse
// @Failure		409	{object}	ErrorResponse
// @Router			/conflicts/{id}/notified [post]
func MarkConflictNotified(syncer *Syncer) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := conflictID(c)
		if !ok {
			return
		}

		conflict, err := syncer.MarkConflictNotified(c.Request.Context(), id)
		if err != nil {
			writeConflictError(c, err)
			return
		}

		c.JSON(http.StatusOK, conflict)
	}
}

// conflictID läser konfliktens id ur sökvägen.
func conflictID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, ErrorResponse{Error: "ogiltigt konflikt-id"})
		return 0, false
	}

	return id, true
}

// writeConflictError svarar med rätt status för konfliktfel.
func writeConflictError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrConflictNotFound):
		c.JSON(http.StatusNotFound, ErrorResponse{Error: err.Error()})
	case errors.Is(err, ErrConflictHandled), errors.Is(err, ErrDryRun):
		c.JSON(http.StatusConflict, ErrorResponse{Error: err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
	}
}
