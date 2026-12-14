package store

import "time"

// Typer av förslag för en konflikt.
const (
	// KindShorten betyder att medlemmen kan behålla en del av sin tid.
	KindShorten = "shorten_same_court"

	// KindOtherCourt betyder att medlemmen kan flyttas till en annan bana.
	KindOtherCourt = "move_other_court"

	// KindMoveTime betyder att medlemmen kan flyttas till en annan tid.
	KindMoveTime = "move_time"

	// KindNone betyder att ingen ledig tid hittades.
	KindNone = "none"
)

// Recommendation är ett förslag på hur en medlems bokning kan räddas när
// kommunen behöver tiden.
type Recommendation struct {
	// @Description	Typ av förslag: shorten_same_court, move_other_court, move_time eller none
	// @Example		move_other_court
	Kind string `json:"kind"`

	// @Description	Banan eller salen som medlemmen kan flyttas till
	// @Example		2. Idrottshall
	CourtName string `json:"court_name,omitempty"`

	// @Description	Förslagets starttid
	// @Example		2026-11-06T18:00:00+01:00
	Start time.Time `json:"start"`

	// @Description	Förslagets sluttid
	// @Example		2026-11-06T20:00:00+01:00
	End time.Time `json:"end"`

	// @Description	Kort beskrivning som personalen kan läsa
	// @Example		Flytta medlemmen till 2. Idrottshall 18:00-20:00.
	Summary string `json:"summary"`

	// @Description	Övriga förslag, i fallande ordning
	Alternatives []Recommendation `json:"alternatives,omitempty"`
}
