package sync

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/simonbrundin/stk/internal/matchi"
	"github.com/simonbrundin/stk/internal/store"
)

// MinSlotMinutes är den kortaste speltid som får föreslås för en medlem.
const MinSlotMinutes = 60

// Förslagets typer och struktur ägs av store, så att de kan sparas och
// dokumenteras tillsammans med konflikten.
const (
	// KindShorten betyder att medlemmen kan behålla en del av sin tid.
	KindShorten = store.KindShorten

	// KindOtherCourt betyder att medlemmen kan flyttas till en annan bana.
	KindOtherCourt = store.KindOtherCourt

	// KindMoveTime betyder att medlemmen kan flyttas till en annan tid.
	KindMoveTime = store.KindMoveTime

	// KindNone betyder att ingen ledig tid hittades.
	KindNone = store.KindNone
)

// Recommendation är ett förslag på hur en medlems bokning kan räddas.
type Recommendation = store.Recommendation

// recommendInput beskriver konflikten som förslaget gäller.
type recommendInput struct {
	// Schedule är dygnsschemat som lästes innan bokningen försöktes.
	Schedule *matchi.Schedule

	// DesiredCourt är banan kommunen vill boka.
	DesiredCourt string

	// DesiredStart och DesiredEnd är kommunens tid.
	DesiredStart time.Time
	DesiredEnd   time.Time

	// MemberStart och MemberEnd är medlemmens bokning som ligger i vägen.
	MemberStart time.Time
	MemberEnd   time.Time

	// OtherCourts är övriga mappade banor som medlemmen kan flyttas till.
	OtherCourts []string
}

// Recommend föreslår hur medlemmens bokning kan räddas.
//
// Kommunen har alltid förtur, så förslaget handlar om var medlemmen kan spela
// i stället. Ingen lösning får ge kortare speltid än MinSlotMinutes.
func Recommend(in recommendInput) Recommendation {
	var options []Recommendation

	if option, ok := shortenOption(in); ok {
		options = append(options, option)
	}

	options = append(options, otherCourtOptions(in)...)

	if option, ok := moveTimeOption(in); ok {
		options = append(options, option)
	}

	if len(options) == 0 {
		return Recommendation{
			Kind:    KindNone,
			Start:   in.MemberStart,
			End:     in.MemberEnd,
			Summary: "Ingen ledig tid hittades - meddela att tiden inte kan användas.",
		}
	}

	primary := options[0]
	primary.Alternatives = options[1:]

	return primary
}

// shortenOption föreslår den del av medlemmens tid som inte krockar med
// kommunens bokning.
func shortenOption(in recommendInput) (Recommendation, bool) {
	candidates := [][2]time.Time{
		{in.MemberStart, earlier(in.MemberEnd, in.DesiredStart)},
		{later(in.MemberStart, in.DesiredEnd), in.MemberEnd},
	}

	var best *Recommendation
	for _, candidate := range candidates {
		start, end := candidate[0], candidate[1]

		if end.Sub(start) < MinSlotMinutes*time.Minute {
			continue
		}

		option := Recommendation{
			Kind:      KindShorten,
			CourtName: in.DesiredCourt,
			Start:     start,
			End:       end,
			Summary: fmt.Sprintf("Medlemmen kan spela %s-%s på samma bana.",
				start.Format("15:04"), end.Format("15:04")),
		}

		if best == nil || option.End.Sub(option.Start) > best.End.Sub(best.Start) {
			best = &option
		}
	}

	if best == nil {
		return Recommendation{}, false
	}

	return *best, true
}

// otherCourtOptions föreslår andra banor som är lediga under medlemmens tid.
func otherCourtOptions(in recommendInput) []Recommendation {
	var options []Recommendation

	for _, court := range sortedCourts(in.OtherCourts) {
		if strings.EqualFold(court, in.DesiredCourt) {
			continue
		}

		if !spansFree(in.Schedule, court, in.MemberStart, in.MemberEnd) {
			continue
		}

		options = append(options, Recommendation{
			Kind:      KindOtherCourt,
			CourtName: court,
			Start:     in.MemberStart,
			End:       in.MemberEnd,
			Summary: fmt.Sprintf("Flytta medlemmen till %s %s-%s.",
				court, in.MemberStart.Format("15:04"), in.MemberEnd.Format("15:04")),
		})
	}

	return options
}

// moveTimeOption föreslår en annan tid på samma bana samma dag.
func moveTimeOption(in recommendInput) (Recommendation, bool) {
	duration := in.MemberEnd.Sub(in.MemberStart)
	if duration < MinSlotMinutes*time.Minute {
		return Recommendation{}, false
	}

	dayStart := time.Date(in.MemberStart.Year(), in.MemberStart.Month(), in.MemberStart.Day(),
		0, 0, 0, 0, in.MemberStart.Location())

	var best *Recommendation

	// Kandidaterna är halvtimmesstarter under dygnet, närmast medlemmens tid
	// först.
	for offset := 0; offset < 24*60; offset += 30 {
		start := dayStart.Add(time.Duration(offset) * time.Minute)
		end := start.Add(duration)

		if overlapsRange(start, end, in.DesiredStart, in.DesiredEnd) {
			continue
		}

		if !spansFree(in.Schedule, in.DesiredCourt, start, end) {
			continue
		}

		option := Recommendation{
			Kind:      KindMoveTime,
			CourtName: in.DesiredCourt,
			Start:     start,
			End:       end,
			Summary: fmt.Sprintf("Flytta medlemmen till %s-%s på samma bana.",
				start.Format("15:04"), end.Format("15:04")),
		}

		if best == nil || distance(start, in.MemberStart) < distance(best.Start, in.MemberStart) ||
			(distance(start, in.MemberStart) == distance(best.Start, in.MemberStart) && start.After(best.Start)) {
			best = &option
		}
	}

	if best == nil {
		return Recommendation{}, false
	}

	return *best, true
}

// spansFree avgör om hela intervallet är ledigt och bokatbart på en bana.
func spansFree(schedule *matchi.Schedule, court string, start, end time.Time) bool {
	if schedule == nil {
		return false
	}

	var covered time.Duration

	for _, slot := range schedule.Slots {
		if !strings.EqualFold(slot.CourtName, court) {
			continue
		}
		if !overlapsRange(slot.Start, slot.End, start, end) {
			continue
		}
		if !slot.Free || !slot.Bookable {
			return false
		}

		from := later(slot.Start, start)
		to := earlier(slot.End, end)
		if to.After(from) {
			covered += to.Sub(from)
		}
	}

	return covered >= end.Sub(start)
}

// overlapsRange avgör om två intervall överlappar varandra.
func overlapsRange(aStart, aEnd, bStart, bEnd time.Time) bool {
	return aStart.Before(bEnd) && aEnd.After(bStart)
}

// sortedCourts returnerar banorna i stabil ordning.
func sortedCourts(courts []string) []string {
	unique := map[string]bool{}
	names := make([]string, 0, len(courts))

	for _, court := range courts {
		if court == "" || unique[court] {
			continue
		}
		unique[court] = true
		names = append(names, court)
	}

	sort.Strings(names)

	return names
}

// earlier returnerar den tidigaste av två tidpunkter.
func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}

	return b
}

// later returnerar den senaste av två tidpunkter.
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

// distance returnerar avståndet mellan två tidpunkter.
func distance(a, b time.Time) time.Duration {
	if a.After(b) {
		return a.Sub(b)
	}

	return b.Sub(a)
}
