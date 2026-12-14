package sync

import (
	"testing"
	"time"

	"github.com/simonbrundin/stk/internal/matchi"
)

// scheduleFor bygger ett dygnsschema där angivna intervall är bokade.
func scheduleFor(day time.Time, courts []string, busy map[string][][2]int) *matchi.Schedule {
	slots := []matchi.Slot{}

	for _, court := range courts {
		for offset := 0; offset < 24*60; offset += 30 {
			start := day.Add(time.Duration(offset) * time.Minute)
			end := start.Add(30 * time.Minute)

			slot := matchi.Slot{
				CourtName: court,
				SlotID:    court + start.Format("1504"),
				Start:     start,
				End:       end,
				Free:      true,
				Bookable:  true,
			}

			for _, booked := range busy[court] {
				if overlapsRange(start, end, day.Add(time.Duration(booked[0])*time.Minute), day.Add(time.Duration(booked[1])*time.Minute)) {
					slot.Free = false
					slot.BookingID = "4711"
					slot.Title = "Anna S."
				}
			}

			slots = append(slots, slot)
		}
	}

	return &matchi.Schedule{Slots: slots}
}

func TestRecommendShortensWhenRemainderIsLongEnough(t *testing.T) {
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	recommendation := Recommend(recommendInput{
		Schedule:     scheduleFor(day, []string{"1. Idrottshall"}, nil),
		DesiredCourt: "1. Idrottshall",
		DesiredStart: at(19),
		DesiredEnd:   at(20),
		MemberStart:  at(17),
		MemberEnd:    at(20),
	})

	if recommendation.Kind != KindShorten {
		t.Fatalf("kind = %q, vill ha %q", recommendation.Kind, KindShorten)
	}

	if !recommendation.Start.Equal(at(17)) || !recommendation.End.Equal(at(19)) {
		t.Errorf("förslag = %s-%s, vill ha 17:00-19:00",
			recommendation.Start.Format("15:04"), recommendation.End.Format("15:04"))
	}
}

func TestRecommendNeverSuggestsLessThanAnHour(t *testing.T) {
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	// Medlemmen har 18:00-20:00 och kommunen tar 18:00-19:30. Kvar blir
	// 30 minuter, vilket är för kort - då ska ingen förkortning föreslås.
	// Resten av dygnet är upptaget, så det finns ingen annan tid heller.
	recommendation := Recommend(recommendInput{
		Schedule: scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
			"1. Idrottshall": {{0, 18 * 60}, {20 * 60, 24 * 60}},
		}),
		DesiredCourt: "1. Idrottshall",
		DesiredStart: at(18),
		DesiredEnd:   at(19).Add(30 * time.Minute),
		MemberStart:  at(18),
		MemberEnd:    at(20),
	})

	if recommendation.Kind == KindShorten {
		t.Fatalf("förkortning till %s-%s är kortare än en timme",
			recommendation.Start.Format("15:04"), recommendation.End.Format("15:04"))
	}

	if recommendation.Kind != KindNone {
		t.Errorf("kind = %q, vill ha %q", recommendation.Kind, KindNone)
	}
}

func TestRecommendMovesToAnotherCourt(t *testing.T) {
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	recommendation := Recommend(recommendInput{
		Schedule: scheduleFor(day, []string{"1. Idrottshall", "2. Idrottshall"}, map[string][][2]int{
			"1. Idrottshall": {{18 * 60, 20 * 60}},
		}),
		DesiredCourt: "1. Idrottshall",
		DesiredStart: at(18),
		DesiredEnd:   at(19).Add(30 * time.Minute),
		MemberStart:  at(18),
		MemberEnd:    at(20),
		OtherCourts:  []string{"2. Idrottshall"},
	})

	if recommendation.Kind != KindOtherCourt {
		t.Fatalf("kind = %q, vill ha %q", recommendation.Kind, KindOtherCourt)
	}

	if recommendation.CourtName != "2. Idrottshall" {
		t.Errorf("bana = %q", recommendation.CourtName)
	}

	if !recommendation.Start.Equal(at(18)) || !recommendation.End.Equal(at(20)) {
		t.Errorf("förslaget ändrade tiden: %s-%s",
			recommendation.Start.Format("15:04"), recommendation.End.Format("15:04"))
	}
}

func TestRecommendMovesToAnotherTime(t *testing.T) {
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	// Enda banan är upptagen 18:00-20:00 men ledig 20:00-22:00.
	recommendation := Recommend(recommendInput{
		Schedule: scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
			"1. Idrottshall": {{18 * 60, 20 * 60}},
		}),
		DesiredCourt: "1. Idrottshall",
		DesiredStart: at(18),
		DesiredEnd:   at(19).Add(30 * time.Minute),
		MemberStart:  at(18),
		MemberEnd:    at(20),
	})

	if recommendation.Kind != KindMoveTime {
		t.Fatalf("kind = %q, vill ha %q", recommendation.Kind, KindMoveTime)
	}

	if !recommendation.Start.Equal(at(20)) || !recommendation.End.Equal(at(22)) {
		t.Errorf("förslag = %s-%s, vill ha 20:00-22:00",
			recommendation.Start.Format("15:04"), recommendation.End.Format("15:04"))
	}
}

func TestRecommendReportsWhenNothingIsFree(t *testing.T) {
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	recommendation := Recommend(recommendInput{
		Schedule: scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
			"1. Idrottshall": {{0, 24 * 60}},
		}),
		DesiredCourt: "1. Idrottshall",
		DesiredStart: at(18),
		DesiredEnd:   at(19).Add(30 * time.Minute),
		MemberStart:  at(18),
		MemberEnd:    at(20),
	})

	if recommendation.Kind != KindNone {
		t.Fatalf("kind = %q, vill ha %q", recommendation.Kind, KindNone)
	}

	if recommendation.Summary == "" {
		t.Error("förslaget saknar beskrivning")
	}
}
