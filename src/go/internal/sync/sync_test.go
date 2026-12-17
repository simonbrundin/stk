package sync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/simonbrundin/stk/internal/actorsmartbook"
	"github.com/simonbrundin/stk/internal/matchi"
	"github.com/simonbrundin/stk/internal/notify"
	"github.com/simonbrundin/stk/internal/store"
)

// fakeKommun är en stub för det kommunala bokningssystemet.
type fakeKommun struct {
	appointments []actorsmartbook.Appointment

	// windows sparar perioderna som efterfrågades.
	windows [][2]time.Time

	// onWindow kan svara per period i stället för med appointments.
	onWindow func(from, to time.Time) []actorsmartbook.Appointment
}

func (f *fakeKommun) GetAppointments(_ context.Context, from, to time.Time) ([]actorsmartbook.Appointment, error) {
	f.windows = append(f.windows, [2]time.Time{from, to})

	if f.onWindow != nil {
		return f.onWindow(from, to), nil
	}

	return f.appointments, nil
}

// fakeMatchi är en stub för MATCHi.
type fakeMatchi struct {
	booked []matchi.BookRequest
	moved  []matchi.MoveRequest
	cancel []string
	slots  []matchi.Slot

	// refunded sparar refund-flaggan för varje avbokning.
	refunded []bool

	// failNext gör att nästa Book misslyckas.
	failNext bool

	// closed gör att schemat svarar att anläggningen är stängd.
	closed bool

	// memberCustomerID är kund-id:t som BookingDetails svarar med.
	memberCustomerID int64

	// detailsCalls räknar hur många gånger BookingDetails anropades.
	detailsCalls int

	// comments sparar uppdaterade kommentarer.
	comments []string

	// flagCalls sparar EnsureBookingFlags-anrop.
	flagCalls []string

	// bookingComment är kommentaren BookingDetails svarar med.
	bookingComment string

	// taken gör att Book misslyckas med ErrSlotTaken.
	taken *matchi.ErrSlotTaken

	// bookErr gör att Book misslyckas med det angivna felet.
	bookErr error

	// moveErr gör att Move misslyckas med det angivna felet.
	moveErr error

	// cancelErr gör att Cancel misslyckas med det angivna felet.
	cancelErr error

	// scheduleCalls räknar hur många gånger schemat lästes.
	scheduleCalls int
}

func (f *fakeMatchi) Schedule(context.Context, time.Time) (*matchi.Schedule, error) {
	f.scheduleCalls++

	if f.closed {
		return nil, matchi.ErrNoSlots
	}

	return &matchi.Schedule{Slots: f.slots}, nil
}

func (f *fakeMatchi) Book(_ context.Context, req matchi.BookRequest) (*matchi.BookingResult, error) {
	f.booked = append(f.booked, req)

	if f.closed {
		return nil, matchi.ErrNoSlots
	}

	if f.taken != nil {
		return nil, f.taken
	}

	if f.bookErr != nil {
		return nil, f.bookErr
	}

	if f.failNext {
		f.failNext = false

		return nil, errors.New("matchi: bokningen misslyckades: upptagen")
	}

	slot := matchi.Slot{
		CourtName: req.CourtName,
		SlotID:    "slot-1",
		BookingID: "999",
		Start:     req.Start,
		End:       req.End,
	}
	f.slots = append(f.slots, slot)

	return &matchi.BookingResult{
		SlotID:    slot.SlotID,
		SlotIDs:   []string{slot.SlotID},
		BookingID: slot.BookingID,
		Start:     req.Start,
		End:       req.End,
		CourtName: req.CourtName,
	}, nil
}

func (f *fakeMatchi) Move(_ context.Context, req matchi.MoveRequest) (*matchi.BookingResult, error) {
	f.moved = append(f.moved, req)

	if f.moveErr != nil {
		return nil, f.moveErr
	}

	for i := range f.slots {
		if f.slots[i].SlotID != req.SlotID {
			continue
		}
		f.slots[i].SlotID = "slot-2"
		f.slots[i].Start = req.Start
		f.slots[i].End = req.End
	}

	return &matchi.BookingResult{
		SlotID:    "slot-2",
		SlotIDs:   []string{"slot-2"},
		BookingID: "999",
		Start:     req.Start,
		End:       req.End,
	}, nil
}

func (f *fakeMatchi) Cancel(_ context.Context, slotIDs []string, refund bool) error {
	f.cancel = append(f.cancel, slotIDs...)
	f.refunded = append(f.refunded, refund)

	return f.cancelErr
}

func (f *fakeMatchi) InvalidateSession() {}

func (f *fakeMatchi) EnsureBookingFlags(_ context.Context, slotID string, customerID int64, show bool) (bool, error) {
	f.flagCalls = append(f.flagCalls, fmt.Sprintf("%s:%d:%t", slotID, customerID, show))

	return true, nil
}

func (f *fakeMatchi) UpdateBookingComment(_ context.Context, slotID, comment string) error {
	f.comments = append(f.comments, slotID+"="+comment)

	return nil
}

func (f *fakeMatchi) BookingDetails(_ context.Context, slotID string) (*matchi.BookingDetails, error) {
	f.detailsCalls++

	return &matchi.BookingDetails{
		BookingID:  "4711",
		CustomerID: f.memberCustomerID,
		Type:       "DEFAULT",
		SlotID:     slotID,
		Comment:    f.bookingComment,
	}, nil
}

// fakeStore är en minnesbaserad store.
type fakeStore struct {
	mappings  []store.CourtMapping
	bookings  map[[2]int64]store.Booking
	conflicts map[[2]int64]store.Conflict
	settings  map[string]string
	changes   []store.Change
	nextID    int64
}

func newFakeStore(mappings []store.CourtMapping) *fakeStore {
	return &fakeStore{
		mappings:  mappings,
		bookings:  map[[2]int64]store.Booking{},
		conflicts: map[[2]int64]store.Conflict{},
		settings:  map[string]string{},
	}
}

func (f *fakeStore) UpsertConflict(_ context.Context, conflict store.Conflict) (store.Conflict, bool, error) {
	key := [2]int64{conflict.KommunAppointmentID, conflict.MatchiCourtID}

	if existing, ok := f.conflicts[key]; ok {
		if existing.Status != store.ConflictProposed {
			return existing, false, nil
		}

		conflict.ID = existing.ID
		conflict.Status = existing.Status
		f.conflicts[key] = conflict

		return conflict, false, nil
	}

	f.nextID++
	conflict.ID = f.nextID
	conflict.Status = store.ConflictProposed
	f.conflicts[key] = conflict

	return conflict, true, nil
}

func (f *fakeStore) FindConflict(_ context.Context, appointmentID, courtID int64) (*store.Conflict, error) {
	conflict, ok := f.conflicts[[2]int64{appointmentID, courtID}]
	if !ok {
		return nil, nil
	}

	return &conflict, nil
}

func (f *fakeStore) ListConflicts(_ context.Context, status string) ([]store.Conflict, error) {
	conflicts := []store.Conflict{}
	for _, conflict := range f.conflicts {
		if status == "" || conflict.Status == status {
			conflicts = append(conflicts, conflict)
		}
	}

	return conflicts, nil
}

func (f *fakeStore) GetSettings(context.Context) (map[string]string, error) {
	return f.settings, nil
}

func (f *fakeStore) ListSettingRows(context.Context) ([]store.SettingRow, error) {
	rows := []store.SettingRow{}
	for key, value := range f.settings {
		rows = append(rows, store.SettingRow{Key: key, Value: value, UpdatedBy: "test"})
	}

	return rows, nil
}

func (f *fakeStore) SetBookingOrphanSince(_ context.Context, appointmentID, courtID int64, when time.Time) error {
	key := [2]int64{appointmentID, courtID}
	booking := f.bookings[key]
	if booking.OrphanSince == nil {
		booking.OrphanSince = &when
		f.bookings[key] = booking
	}

	return nil
}

func (f *fakeStore) ClearBookingOrphanSince(_ context.Context, appointmentID, courtID int64) error {
	key := [2]int64{appointmentID, courtID}
	booking := f.bookings[key]
	booking.OrphanSince = nil
	f.bookings[key] = booking

	return nil
}

func (f *fakeStore) CleanupChangeLog(_ context.Context, before time.Time) (int64, error) {
	kept := f.changes[:0]
	var deleted int64
	for _, change := range f.changes {
		if change.CreatedAt.Before(before) {
			deleted++
			continue
		}
		kept = append(kept, change)
	}
	f.changes = kept

	return deleted, nil
}

func (f *fakeStore) ListChanges(_ context.Context, limit int) ([]store.Change, error) {
	changes := append([]store.Change(nil), f.changes...)
	for i, j := 0, len(changes)-1; i < j; i, j = i+1, j-1 {
		changes[i], changes[j] = changes[j], changes[i]
	}
	if limit > 0 && len(changes) > limit {
		changes = changes[:limit]
	}

	return changes, nil
}

func (f *fakeStore) UpsertSetting(_ context.Context, key, value, actor string) error {
	f.settings[key] = value

	return f.LogChange(context.Background(), store.Change{Actor: actor, Action: store.ActionSettingChanged, Detail: key})
}

func (f *fakeStore) LogChange(_ context.Context, change store.Change) error {
	// Databasen sätter created_at automatiskt.
	if change.CreatedAt.IsZero() {
		change.CreatedAt = time.Now()
	}

	f.changes = append(f.changes, change)

	return nil
}

func (f *fakeStore) ListUnnotifiedConflicts(context.Context) ([]store.Conflict, error) {
	conflicts := []store.Conflict{}
	for _, conflict := range f.conflicts {
		if conflict.Status == store.ConflictProposed && conflict.NotifiedAt == nil {
			conflicts = append(conflicts, conflict)
		}
	}

	return conflicts, nil
}

func (f *fakeStore) GetConflict(_ context.Context, id int64) (*store.Conflict, error) {
	for _, conflict := range f.conflicts {
		if conflict.ID == id {
			found := conflict

			return &found, nil
		}
	}

	return nil, nil
}

func (f *fakeStore) UpdateConflict(_ context.Context, conflict store.Conflict) error {
	key := [2]int64{conflict.KommunAppointmentID, conflict.MatchiCourtID}
	f.conflicts[key] = conflict

	return nil
}

func (f *fakeStore) MarkConflictNotified(_ context.Context, id int64) error {
	for key, conflict := range f.conflicts {
		if conflict.ID == id {
			now := time.Now()
			conflict.NotifiedAt = &now
			f.conflicts[key] = conflict
		}
	}

	return nil
}

func (f *fakeStore) ListCourtMappings(context.Context) ([]store.CourtMapping, error) {
	return f.mappings, nil
}

func (f *fakeStore) UpsertCourtMapping(_ context.Context, mapping store.CourtMapping) error {
	f.mappings = append(f.mappings, mapping)

	return nil
}

func (f *fakeStore) FindBooking(_ context.Context, kommunAppointmentID, matchiCourtID int64) (*store.Booking, error) {
	booking, ok := f.bookings[[2]int64{kommunAppointmentID, matchiCourtID}]
	if !ok {
		return nil, nil
	}

	return &booking, nil
}

func (f *fakeStore) UpsertBooking(_ context.Context, booking store.Booking) error {
	f.bookings[[2]int64{booking.KommunAppointmentID, booking.MatchiCourtID}] = booking

	return nil
}

func (f *fakeStore) DeleteBooking(_ context.Context, kommunAppointmentID, matchiCourtID int64) error {
	delete(f.bookings, [2]int64{kommunAppointmentID, matchiCourtID})

	return nil
}

func (f *fakeStore) SetBookingStatus(_ context.Context, kommunAppointmentID, matchiCourtID int64, status string) error {
	key := [2]int64{kommunAppointmentID, matchiCourtID}
	booking, ok := f.bookings[key]
	if !ok {
		return nil
	}

	booking.Status = status
	f.bookings[key] = booking

	return nil
}

func (f *fakeStore) ListBookingsInRange(_ context.Context, from, to time.Time) ([]store.Booking, error) {
	bookings := []store.Booking{}
	for _, booking := range f.bookings {
		if booking.StartTime.Before(to) && booking.EndTime.After(from) {
			bookings = append(bookings, booking)
		}
	}

	return bookings, nil
}

func testMapping() store.CourtMapping {
	return store.CourtMapping{
		KommunResourceID:   628,
		KommunResourceName: "Baldershallen 1",
		MatchiCourtID:      11344,
		MatchiCourtName:    "1. Idrottshall",
	}
}

func testAppointment(id int64, resourceID int64, start, end time.Time, description string) actorsmartbook.Appointment {
	// Det kommunala API:t levererar resursen i ämnet, inte i Resources.
	name := "Baldershallen 1"
	if resourceID != 628 {
		name = "Baldershallen 5"
	}

	return actorsmartbook.Appointment{
		ID:          id,
		Description: description,
		Subject:     "11:00 - 13:00 " + name,
		Location:    name,
		Start:       start,
		End:         end,
	}
}

func TestSyncCreatesBookings(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Created != 1 {
		t.Fatalf("created = %d, vill ha 1", report.Created)
	}

	if len(matchiClient.booked) != 1 {
		t.Fatalf("bokat %d gånger, vill ha 1", len(matchiClient.booked))
	}

	if matchiClient.booked[0].CourtName != "1. Idrottshall" {
		t.Errorf("court = %q", matchiClient.booked[0].CourtName)
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bookingen sparades inte: %v", err)
	}

	if !booking.StartTime.Equal(start) {
		t.Errorf("start = %s, vill ha %s", booking.StartTime, start)
	}
}

func TestSyncMarksConflictWhenSlotTaken(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 18, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 19, 30, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := conflictMatchi(start)
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Conflicts != 1 {
		t.Fatalf("conflicts = %d, vill ha 1", report.Conflicts)
	}

	if report.Created != 0 {
		t.Errorf("created = %d, en konflikt skapar ingen bokning", report.Created)
	}

	if len(report.Errors) != 0 {
		t.Errorf("en konflikt är inget tekniskt fel: %v", report.Errors)
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("konflikten sparades inte: %v", err)
	}

	if booking.Status != StatusConflict {
		t.Errorf("status = %q, vill ha %q", booking.Status, StatusConflict)
	}

	// Beskrivningen ska slå ihop halvtimmeslotterna till medlemmens bokning.
	for _, want := range []string{"4711", "Anna S.", "18:00-19:00"} {
		if !strings.Contains(booking.LastError, want) {
			t.Errorf("last_error = %q, saknar %q", booking.LastError, want)
		}
	}

	if booking.MatchiBookingID != "" || booking.MatchiSlotID != "" {
		t.Errorf("konflikten ska inte kopplas till en MATCHi-bokning: %+v", booking)
	}
}

func TestSyncDoesNotRetryOpenConflict(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 18, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 19, 30, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := conflictMatchi(start)
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	if _, err := syncer.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Andra körningen ska inte försöka boka om, men läser schemat en gång för
	// att se om personalen lagt in bokningen för hand.
	matchiClient.scheduleCalls = 0
	matchiClient.booked = nil

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Conflicts != 1 {
		t.Errorf("conflicts = %d, vill ha 1", report.Conflicts)
	}

	if matchiClient.scheduleCalls > 1 {
		t.Errorf("schemat lästes %d gånger, vill ha högst 1", matchiClient.scheduleCalls)
	}

	if len(matchiClient.booked) != 0 {
		t.Errorf("bokade %d gånger, vill ha 0", len(matchiClient.booked))
	}
}

func TestSyncRetriesConflictWhenTimeChanges(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 18, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 19, 30, 0, 0, loc)
	newStart := time.Date(2026, 11, 6, 20, 0, 0, 0, loc)
	newEnd := time.Date(2026, 11, 6, 21, 30, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := conflictMatchi(start)
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	if _, err := syncer.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Kommunen har flyttat bokningen, så konflikten ska prövas på nytt.
	kommun.appointments = []actorsmartbook.Appointment{
		testAppointment(1, 628, newStart, newEnd, "Sundsvalls Tennisklubb"),
	}

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Conflicts != 1 {
		t.Errorf("conflicts = %d, vill ha 1", report.Conflicts)
	}

	if len(matchiClient.booked) != 2 {
		t.Fatalf("bokade %d gånger, vill ha 2", len(matchiClient.booked))
	}

	if !matchiClient.booked[1].Start.Equal(newStart) {
		t.Errorf("start = %s, vill ha %s", matchiClient.booked[1].Start, newStart)
	}
}

// conflictMatchi returnerar en stub där medlemmen Anna S. har 18:00-19:00.
func conflictMatchi(start time.Time) *fakeMatchi {
	slotStart := time.Date(start.Year(), start.Month(), start.Day(), 18, 0, 0, 0, start.Location())
	slotEnd := slotStart.Add(time.Hour)

	memberSlots := []matchi.Slot{
		{
			CourtName: "1. Idrottshall", SlotID: "slot-a", BookingID: "4711", Title: "Anna S.",
			Start: slotStart, End: slotStart.Add(30 * time.Minute),
		},
		{
			CourtName: "1. Idrottshall", SlotID: "slot-b", BookingID: "4711", Title: "Anna S.",
			Start: slotStart.Add(30 * time.Minute), End: slotEnd,
		},
	}

	return &fakeMatchi{
		slots: memberSlots,
		taken: &matchi.ErrSlotTaken{
			CourtName: "1. Idrottshall",
			Slots:     memberSlots,
			Schedule:  &matchi.Schedule{Slots: memberSlots},
		},
	}
}

func TestSyncMovesChangedBookings(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)
	newStart := time.Date(2026, 11, 6, 12, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, newStart, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{slots: []matchi.Slot{
		{
			CourtName: "1. Idrottshall",
			SlotID:    "slot-1",
			BookingID: "999",
			Start:     start,
			End:       end,
		},
	}}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-1",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Moved != 1 {
		t.Fatalf("moved = %d, vill ha 1", report.Moved)
	}

	if len(matchiClient.moved) != 1 {
		t.Fatalf("flyttade %d gånger, vill ha 1", len(matchiClient.moved))
	}

	if !matchiClient.moved[0].Start.Equal(newStart) {
		t.Errorf("start = %s, vill ha %s", matchiClient.moved[0].Start, newStart)
	}
}

func TestSyncLeavesUnchangedBookings(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{slots: []matchi.Slot{
		{
			CourtName: "1. Idrottshall",
			SlotID:    "slot-1",
			BookingID: "999",
			Start:     start,
			End:       end,
		},
	}}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-1",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Unchanged != 1 {
		t.Fatalf("unchanged = %d, vill ha 1", report.Unchanged)
	}

	if len(matchiClient.booked) != 0 || len(matchiClient.moved) != 0 {
		t.Fatal("oförändrade bokningar ska inte ändras i MATCHi")
	}
}

func TestSyncMovesBackManuallyMovedBookings(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)
	movedStart := time.Date(2026, 11, 6, 14, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}

	// Bokningen har flyttats direkt i MATCHi och ligger därför inte på den
	// tid som det kommunala systemet anger.
	matchiClient := &fakeMatchi{slots: []matchi.Slot{
		{
			CourtName: "1. Idrottshall",
			SlotID:    "slot-9",
			BookingID: "999",
			Start:     movedStart,
			End:       movedStart.Add(2 * time.Hour),
		},
	}}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-9",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Moved != 1 {
		t.Fatalf("moved = %d, vill ha 1", report.Moved)
	}

	if len(matchiClient.moved) != 1 {
		t.Fatalf("flyttade %d gånger, vill ha 1", len(matchiClient.moved))
	}

	if !matchiClient.moved[0].Start.Equal(start) {
		t.Errorf("start = %s, vill ha %s", matchiClient.moved[0].Start, start)
	}
}

func TestSyncMovesBackConflictIsWarning(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)
	movedStart := time.Date(2026, 11, 6, 14, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{
		slots: []matchi.Slot{{
			CourtName: "1. Idrottshall",
			SlotID:    "slot-9",
			BookingID: "999",
			Start:     movedStart,
			End:       movedStart.Add(2 * time.Hour),
		}},
		moveErr: &matchi.ErrSlotTaken{
			CourtName: "1. Idrottshall",
			Slots: []matchi.Slot{{
				CourtName: "1. Idrottshall",
				SlotID:    "slot-8",
				BookingID: "4711",
				Start:     start,
				End:       start.Add(2 * time.Hour),
				Title:     "Anna S.",
			}},
		},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-9",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(report.Errors) != 0 {
		t.Fatalf("en väntad MATCHi-konflikt ska inte vara ett tekniskt fel: %v", report.Errors)
	}

	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "kunde inte flytta") {
		t.Fatalf("warnings = %v, vill ha ett flytt-meddelande", report.Warnings)
	}

	if report.Moved != 0 {
		t.Errorf("moved = %d, vill ha 0", report.Moved)
	}
}

func TestSyncBookScheduleMismatchIsWarning(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{
		bookErr: fmt.Errorf("%w: schemat har 25 fria slotter, förväntade 27", matchi.ErrScheduleMismatch),
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(report.Errors) != 0 {
		t.Fatalf("en schemavvikelse ska inte vara ett tekniskt fel: %v", report.Errors)
	}

	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "kunde inte boka") {
		t.Fatalf("warnings = %v, vill ha ett boknings-meddelande", report.Warnings)
	}

	if report.Created != 0 {
		t.Errorf("created = %d, vill ha 0", report.Created)
	}
}

func TestSyncBookTechnicalErrorIsError(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{
		bookErr: errors.New("matchi: bokningen misslyckades: upptagen"),
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(report.Errors) != 1 {
		t.Fatalf("errors = %v, vill ha ett tekniskt fel", report.Errors)
	}

	if len(report.Warnings) != 0 {
		t.Errorf("warnings = %v, vill ha 0", report.Warnings)
	}
}

func TestSyncSkipsUnmappedResources(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 999, start, end, "Någon annan"),
	}}
	matchiClient := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Skipped != 1 {
		t.Fatalf("skipped = %d, vill ha 1", report.Skipped)
	}

	if len(matchiClient.booked) != 0 {
		t.Fatal("ej mappade resurser ska inte bokas i MATCHi")
	}
}

func TestSyncAppliesOrganizationFilter(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Ortvikens Pingisklubb"),
	}}
	matchiClient := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{
		Days:               21,
		CustomerID:         1660773,
		OrganizationFilter: "Tennisklubb",
	}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Skipped != 1 {
		t.Fatalf("skipped = %d, vill ha 1", report.Skipped)
	}

	if len(matchiClient.booked) != 0 {
		t.Fatal("bokningar som filtreras bort ska inte bokas i MATCHi")
	}
}

func TestSyncNormalizesTimes(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 5, 0, 0, loc)
	end := time.Date(2026, 11, 6, 12, 50, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	if _, err := syncer.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(matchiClient.booked) != 1 {
		t.Fatalf("bokat %d gånger, vill ha 1", len(matchiClient.booked))
	}

	booked := matchiClient.booked[0]

	if want := time.Date(2026, 11, 6, 11, 0, 0, 0, loc); !booked.Start.Equal(want) {
		t.Errorf("start = %s, vill ha %s", booked.Start, want)
	}

	if want := time.Date(2026, 11, 6, 13, 0, 0, 0, loc); !booked.End.Equal(want) {
		t.Errorf("slut = %s, vill ha %s", booked.End, want)
	}
}

// TestSyncDryRunMakesNoChanges verifierar att DryRun bara rapporterar vad som
// skulle hända - varken MATCHi eller databasen rörs.
func TestSyncDryRunMakesNoChanges(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	// En bokning som försvunnit ur det kommunala systemet. Den måste ligga
	// inom synkperioden, som räknas från dagens datum.
	orphanStart := time.Now().In(loc).Truncate(time.Hour).Add(24 * time.Hour)
	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 99,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-99",
		StartTime:           orphanStart,
		EndTime:             orphanStart.Add(time.Hour),
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	syncer := New(kommun, matchiClient, db, Config{
		Days:          21,
		CustomerID:    1660773,
		RemoveOrphans: true,
		DryRun:        true,
	}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !report.DryRun {
		t.Error("rapporten markerar inte dry run")
	}

	if report.Created != 1 {
		t.Errorf("created = %d, vill ha 1", report.Created)
	}

	if report.Orphans != 1 {
		t.Errorf("orphans = %d, vill ha 1", report.Orphans)
	}

	if len(matchiClient.booked) != 0 {
		t.Errorf("bokade %d gånger i dry run, vill ha 0", len(matchiClient.booked))
	}

	if len(matchiClient.cancel) != 0 {
		t.Errorf("avbokade %d gånger i dry run, vill ha 0", len(matchiClient.cancel))
	}

	if booking, err := db.FindBooking(context.Background(), 1, 11344); err != nil || booking != nil {
		t.Errorf("dry run skrev en bokning: %v, %v", booking, err)
	}

	if booking, err := db.FindBooking(context.Background(), 99, 11344); err != nil || booking == nil {
		t.Errorf("dry run tog bort en bokning: %v, %v", booking, err)
	}
}

// fakeNotifier samlar sammandragen och aviseringsmejlen som personalen
// meddelats om.
type fakeNotifier struct {
	digests   [][]store.Conflict
	cancelled []notify.BookingCancellation
}

func (f *fakeNotifier) Digest(_ context.Context, conflicts []store.Conflict) error {
	f.digests = append(f.digests, append([]store.Conflict(nil), conflicts...))

	return nil
}

func (f *fakeNotifier) BookingCancelled(_ context.Context, notice notify.BookingCancellation) error {
	f.cancelled = append(f.cancelled, notice)

	return nil
}

func TestSyncCreatesConflictWithRecommendation(t *testing.T) {
	loc := time.UTC
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, loc)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	schedule := scheduleFor(day, []string{"1. Idrottshall", "2. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 20 * 60}},
	})
	memberSlots := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{
		slots:            memberSlots,
		memberCustomerID: 777777, // en medlem, inte personalens kund
		taken: &matchi.ErrSlotTaken{
			CourtName: "1. Idrottshall",
			Slots:     memberSlots,
			Schedule:  schedule,
		},
	}
	db := newFakeStore([]store.CourtMapping{testMapping(), {
		KommunResourceID:   629,
		KommunResourceName: "Baldershallen 2",
		MatchiCourtID:      11345,
		MatchiCourtName:    "2. Idrottshall",
	}})
	notifier := &fakeNotifier{}

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, at(18), at(19).Add(30*time.Minute), "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773, Notifier: notifier}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Conflicts != 1 {
		t.Fatalf("conflicts = %d, vill ha 1", report.Conflicts)
	}

	conflict, err := db.FindConflict(context.Background(), 1, 11344)
	if err != nil || conflict == nil {
		t.Fatalf("konflikten sparades inte: %v", err)
	}

	if conflict.Status != store.ConflictProposed {
		t.Errorf("status = %q, vill ha %q", conflict.Status, store.ConflictProposed)
	}

	if len(conflict.MemberSlotIDs) != 4 {
		t.Errorf("medlemmens slotter = %d, vill ha 4 (18:00-20:00)", len(conflict.MemberSlotIDs))
	}

	if conflict.MemberCustomerID != 777777 {
		t.Errorf("kund-id = %d, vill ha 777777", conflict.MemberCustomerID)
	}

	rec := conflict.Recommendation
	if rec.Kind != KindOtherCourt {
		t.Errorf("förslag = %q, vill ha %q", rec.Kind, KindOtherCourt)
	}

	if rec.CourtName != "2. Idrottshall" {
		t.Errorf("förslagets bana = %q", rec.CourtName)
	}

	if len(notifier.digests) != 1 {
		t.Fatalf("personal meddelades %d gånger, vill ha 1", len(notifier.digests))
	}

	if len(notifier.digests[0]) != 1 || notifier.digests[0][0].ID != conflict.ID {
		t.Errorf("sammandraget gällde %+v, vill ha konflikt %d", notifier.digests[0], conflict.ID)
	}
}

func TestApproveConflictExecutesTheRecommendation(t *testing.T) {
	loc := time.UTC
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, loc)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	schedule := scheduleFor(day, []string{"1. Idrottshall", "2. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 20 * 60}},
	})
	memberSlots := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{slots: memberSlots, memberCustomerID: 4129789}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	conflict := seedConflict(t, db, at(18), at(19).Add(30*time.Minute), memberSlots, 4129789)

	syncer := New(&fakeKommun{}, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	executed, err := syncer.ApproveConflict(context.Background(), conflict.ID, "anna")
	if err != nil {
		t.Fatalf("ApproveConflict: %v", err)
	}

	if executed.Status != store.ConflictExecuted {
		t.Errorf("status = %q, vill ha %q", executed.Status, store.ConflictExecuted)
	}

	if len(matchiClient.cancel) != 4 {
		t.Errorf("avbokade %d slotter, vill ha 4", len(matchiClient.cancel))
	}

	if len(matchiClient.refunded) == 0 || !matchiClient.refunded[0] {
		t.Error("avbokningen ska ge återbetalning")
	}

	if len(matchiClient.booked) != 2 {
		t.Fatalf("bokade %d gånger, vill ha 2 (kommunen + medlemmen)", len(matchiClient.booked))
	}

	kommunBooking := matchiClient.booked[0]
	if !kommunBooking.Start.Equal(at(18)) || kommunBooking.CustomerID != 1660773 {
		t.Errorf("kommunens bokning = %+v", kommunBooking)
	}

	memberBooking := matchiClient.booked[1]
	if memberBooking.CourtName != "2. Idrottshall" || memberBooking.CustomerID != 4129789 {
		t.Errorf("medlemmens ombokning = %+v", memberBooking)
	}
}

func TestApproveConflictRestoresMemberWhenKommunBookingFails(t *testing.T) {
	loc := time.UTC
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, loc)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	schedule := scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 20 * 60}},
	})
	memberSlots := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{slots: memberSlots, memberCustomerID: 4129789, failNext: true}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	conflict := seedConflict(t, db, at(18), at(19).Add(30*time.Minute), memberSlots, 4129789)

	syncer := New(&fakeKommun{}, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	executed, err := syncer.ApproveConflict(context.Background(), conflict.ID, "anna")
	if err != nil {
		t.Fatalf("ApproveConflict: %v", err)
	}

	if executed.Status != store.ConflictFailed {
		t.Errorf("status = %q, vill ha %q", executed.Status, store.ConflictFailed)
	}

	if executed.LastError == "" {
		t.Error("felet sparades inte på konflikten")
	}

	// Medlemmens bokning ska ha försökts läggas tillbaka.
	if len(matchiClient.booked) != 2 {
		t.Fatalf("bokade %d gånger, vill ha 2 (misslyckad kommunbokning + återställning)", len(matchiClient.booked))
	}

	if matchiClient.booked[1].CustomerID != 4129789 {
		t.Errorf("återställningen gällde kund %d", matchiClient.booked[1].CustomerID)
	}
}

// seedConflict lägger in en väntande konflikt med ett förslag.
func seedConflict(t *testing.T, db *fakeStore, start, end time.Time, memberSlots []matchi.Slot, customerID int64) store.Conflict {
	t.Helper()

	slotIDs := make([]string, 0, len(memberSlots))
	for _, slot := range memberSlots {
		slotIDs = append(slotIDs, slot.SlotID)
	}

	recommendation := Recommendation{
		Kind:      KindOtherCourt,
		CourtName: "2. Idrottshall",
		Start:     start,
		End:       memberSlots[len(memberSlots)-1].End,
		Summary:   "Flytta medlemmen till 2. Idrottshall",
	}

	conflict, _, err := db.UpsertConflict(context.Background(), store.Conflict{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiCourtName:     "1. Idrottshall",
		DesiredStart:        start,
		DesiredEnd:          end,
		MemberBookingID:     "4711",
		MemberSlotIDs:       slotIDs,
		MemberStart:         memberSlots[0].Start,
		MemberEnd:           memberSlots[len(memberSlots)-1].End,
		MemberTitle:         "Anna S.",
		MemberCustomerID:    customerID,
		Recommendation:      recommendation,
	})
	if err != nil {
		t.Fatalf("spara konflikt: %v", err)
	}

	return conflict
}

func TestSyncSkipsUnchangedBookingsWithoutReadingMatchi(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-1",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
		Status:              StatusSynced,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	// Ändringsloopen: ingen schemaläsning för oförändrade bokningar.
	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Unchanged != 1 {
		t.Errorf("unchanged = %d, vill ha 1", report.Unchanged)
	}

	if matchiClient.scheduleCalls != 0 {
		t.Errorf("schemat lästes %d gånger, vill ha 0", matchiClient.scheduleCalls)
	}

	// Dagliga avstämningen läser om schemat.
	syncer = New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773, VerifyAll: true}, loc)

	if _, err := syncer.Run(context.Background()); err != nil {
		t.Fatalf("Run (verify): %v", err)
	}

	if matchiClient.scheduleCalls == 0 {
		t.Error("den dagliga avstämningen ska läsa schemat")
	}
}

func TestSyncClosesConflictsForGoneAppointments(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(90 * time.Minute)

	memberSlots := []matchi.Slot{{
		CourtName: "1. Idrottshall",
		SlotID:    "slot-a",
		BookingID: "4711",
		Title:     "Anna S.",
		Start:     start,
		End:       start.Add(30 * time.Minute),
	}}

	db := newFakeStore([]store.CourtMapping{testMapping()})
	conflict := seedConflict(t, db, start, end, memberSlots, 4129789)

	// Kommunens API svarar utan bokningen - den är avbokad hos kommunen.
	syncer := New(&fakeKommun{}, &fakeMatchi{}, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.ResolvedConflicts != 1 {
		t.Errorf("stängda konflikter = %d, vill ha 1", report.ResolvedConflicts)
	}

	stored, err := db.GetConflict(context.Background(), conflict.ID)
	if err != nil || stored == nil {
		t.Fatalf("konflikten finns inte: %v", err)
	}

	if stored.Status != store.ConflictResolved {
		t.Errorf("status = %q, vill ha %q", stored.Status, store.ConflictResolved)
	}
}

// TestSyncResolvesConflictWhenBookingSucceeds täcker fallet där medlemmen
// avbokat själv: kommunens bokning går igenom och konflikten stängs.
func TestSyncResolvesConflictWhenBookingSucceeds(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(90 * time.Minute)

	memberSlots := []matchi.Slot{{
		CourtName: "1. Idrottshall",
		SlotID:    "slot-a",
		BookingID: "4711",
		Title:     "Anna S.",
		Start:     start,
		End:       start.Add(30 * time.Minute),
	}}

	db := newFakeStore([]store.CourtMapping{testMapping()})
	conflict := seedConflict(t, db, start, end, memberSlots, 4129789)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, &fakeMatchi{}, db, Config{Days: 21, CustomerID: 1660773}, loc)

	if _, err := syncer.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	stored, err := db.GetConflict(context.Background(), conflict.ID)
	if err != nil || stored == nil {
		t.Fatalf("konflikten finns inte: %v", err)
	}

	if stored.Status != store.ConflictResolved {
		t.Errorf("status = %q, vill ha %q", stored.Status, store.ConflictResolved)
	}
}

func TestFetchAppointmentsSplitsLongPeriods(t *testing.T) {
	loc := time.UTC
	kommun := &fakeKommun{
		onWindow: func(time.Time, time.Time) []actorsmartbook.Appointment {
			// Samma bokning i varje fönster - den ska bara räknas en gång.
			return []actorsmartbook.Appointment{
				testAppointment(1, 999, time.Date(2026, 11, 6, 11, 0, 0, 0, loc), time.Date(2026, 11, 6, 13, 0, 0, 0, loc), "Någon annan"),
			}
		},
	}

	db := newFakeStore([]store.CourtMapping{testMapping()})
	syncer := New(kommun, &fakeMatchi{}, db, Config{Days: 183}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(kommun.windows) != 6 {
		t.Fatalf("antal anrop = %d, vill ha 6 (183 dygn i 31-dygnsfönster)", len(kommun.windows))
	}

	for _, window := range kommun.windows {
		days := window[1].Sub(window[0]).Hours() / 24
		if days > 31 {
			t.Errorf("fönstret är %.0f dygn, max är 31", days)
		}
	}

	if len(report.Errors) != 0 {
		t.Errorf("fel: %v", report.Errors)
	}

	// Bokningen är omappad och räknas en gång, inte en gång per fönster.
	if report.Skipped != 1 {
		t.Errorf("skipped = %d, vill ha 1", report.Skipped)
	}
}

func TestVerifyReadsEachDayOnce(t *testing.T) {
	loc := time.UTC
	first := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	second := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, first, first.Add(time.Hour), "Sundsvalls Tennisklubb"),
		testAppointment(2, 628, second, second.Add(time.Hour), "Sundsvalls Tennisklubb"),
	}}

	matchiClient := &fakeMatchi{slots: []matchi.Slot{
		{CourtName: "1. Idrottshall", SlotID: "slot-1", BookingID: "999", Start: first, End: first.Add(time.Hour)},
		{CourtName: "1. Idrottshall", SlotID: "slot-2", BookingID: "998", Start: second, End: second.Add(time.Hour)},
	}}

	db := newFakeStore([]store.CourtMapping{testMapping()})

	for appointmentID, bookingID := range map[int64]string{1: "999", 2: "998"} {
		start := first
		if appointmentID == 2 {
			start = second
		}

		if err := db.UpsertBooking(context.Background(), store.Booking{
			KommunAppointmentID: appointmentID,
			KommunResourceID:    628,
			MatchiCourtID:       11344,
			MatchiSlotID:        "slot-" + bookingID,
			MatchiBookingID:     bookingID,
			StartTime:           start,
			EndTime:             start.Add(time.Hour),
			Status:              StatusSynced,
		}); err != nil {
			t.Fatalf("UpsertBooking: %v", err)
		}
	}

	// Avstämningen läser om allt, men bara ett schema per dygn.
	syncer := New(kommun, matchiClient, db, Config{Days: 1, VerifyAll: true}, loc)

	if _, err := syncer.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if matchiClient.scheduleCalls != 1 {
		t.Errorf("schemat lästes %d gånger, vill ha 1 för dygnet", matchiClient.scheduleCalls)
	}
}

// TestSyncAdoptsBookingThatAlreadyMatches täcker fallet där personalen redan
// lagt in kommunens bokning för hand i MATCHi: samma bana och exakt samma tid
// ska adopteras i stället för att bli en konflikt.
func TestSyncAdoptsBookingThatAlreadyMatches(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(90 * time.Minute)

	// MATCHi kan ha en egen bokning per halvtimme - täckningen avgör.
	booked := []matchi.Slot{
		{CourtName: "1. Idrottshall", SlotID: "slot-a", BookingID: "777", Title: "BAB ströbokning", Start: start, End: start.Add(30 * time.Minute)},
		{CourtName: "1. Idrottshall", SlotID: "slot-b", BookingID: "778", Title: "BAB ströbokning", Start: start.Add(30 * time.Minute), End: start.Add(60 * time.Minute)},
		{CourtName: "1. Idrottshall", SlotID: "slot-c", BookingID: "779", Title: "BAB ströbokning", Start: start.Add(60 * time.Minute), End: end},
	}

	matchiClient := &fakeMatchi{
		taken: &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: &matchi.Schedule{Slots: booked}},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Adopted != 1 {
		t.Errorf("adopted = %d, vill ha 1", report.Adopted)
	}

	if report.Conflicts != 0 {
		t.Errorf("conflicts = %d, vill ha 0", report.Conflicts)
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bokningen sparades inte: %v", err)
	}

	if booking.Status != StatusSynced {
		t.Errorf("bokningen = %+v", booking)
	}

	if booking.MatchiSlotID != "slot-a,slot-b,slot-c" {
		t.Errorf("slot-id = %q, vill ha alla tre", booking.MatchiSlotID)
	}

	if conflict, _ := db.FindConflict(context.Background(), 1, 11344); conflict != nil {
		t.Errorf("adoptionen ska inte skapa en konflikt: %+v", conflict)
	}
}

// TestSyncDoesNotAdoptWhenCoverageHasAGap kontrollerar att ett glapp mellan
// bokade halvtimmar inte räknas som kommunens bokning.
func TestSyncDoesNotAdoptWhenCoverageHasAGap(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(90 * time.Minute)

	booked := []matchi.Slot{
		{CourtName: "1. Idrottshall", SlotID: "slot-a", BookingID: "777", Start: start, End: start.Add(30 * time.Minute)},
		// 18:30-19:00 är ledig.
		{CourtName: "1. Idrottshall", SlotID: "slot-c", BookingID: "779", Start: start.Add(60 * time.Minute), End: end},
	}

	matchiClient := &fakeMatchi{
		taken: &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: &matchi.Schedule{Slots: booked}},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Adopted != 0 {
		t.Errorf("adopted = %d, vill ha 0", report.Adopted)
	}

	if report.Conflicts != 1 {
		t.Errorf("conflicts = %d, vill ha 1", report.Conflicts)
	}
}

// TestPreflightDescribesWithoutWriting kontrollerar att förkontrollen
// rapporterar vad som skulle hända utan att skriva något.
func TestPreflightDescribesWithoutWriting(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(90 * time.Minute)

	booked := []matchi.Slot{
		{CourtName: "1. Idrottshall", SlotID: "slot-a", BookingID: "900", Title: "BAB ströbokning", Start: start, End: start.Add(30 * time.Minute)},
		{CourtName: "1. Idrottshall", SlotID: "slot-b", BookingID: "901", Title: "BAB ströbokning", Start: start.Add(30 * time.Minute), End: start.Add(60 * time.Minute)},
	}

	schedule := &matchi.Schedule{Slots: booked}
	matchiClient := &fakeMatchi{taken: &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: schedule}}
	// Schemat som läses i förkontrollen innehåller bara de bokade halvtimmarna.
	matchiClient.slots = booked

	db := newFakeStore([]store.CourtMapping{testMapping()})
	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773, Preflight: true}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !report.Preflight {
		t.Error("rapporten ska markera förkontroll")
	}

	if report.Conflicts != 1 {
		t.Errorf("conflicts = %d, vill ha 1", report.Conflicts)
	}

	if len(report.Samples) != 1 {
		t.Fatalf("exempel = %d, vill ha 1", len(report.Samples))
	}

	if !strings.Contains(report.Samples[0], "1. Idrottshall") {
		t.Errorf("exemplet saknar bana: %q", report.Samples[0])
	}

	if len(matchiClient.booked) != 0 {
		t.Errorf("förkontrollen bokade %d gånger, vill ha 0", len(matchiClient.booked))
	}

	if booking, _ := db.FindBooking(context.Background(), 1, 11344); booking != nil {
		t.Errorf("förkontrollen skrev en bokning: %+v", booking)
	}

	if conflict, _ := db.FindConflict(context.Background(), 1, 11344); conflict != nil {
		t.Errorf("förkontrollen skrev en konflikt: %+v", conflict)
	}
}

// TestPreflightCountsFreeAndAdopted kontrollerar sammanställningen.
func TestPreflightCountsFreeAndAdopted(t *testing.T) {
	loc := time.UTC
	day := time.Date(2026, 11, 6, 0, 0, 0, 0, loc)
	at := func(hour int) time.Time { return day.Add(time.Duration(hour) * time.Hour) }

	// 09:00-10:00 är ledigt, 18:00-19:30 är bokat exakt som kommunen vill.
	schedule := scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 19*60 + 30}},
	})

	matchiClient := &fakeMatchi{slots: schedule.Slots}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, at(9), at(10), "Sundsvalls Tennisklubb"),
		testAppointment(2, 628, at(18), at(19).Add(30*time.Minute), "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773, Preflight: true}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Created != 1 || report.Adopted != 1 || report.Conflicts != 0 {
		t.Errorf("created=%d adopted=%d conflicts=%d, vill ha 1/1/0",
			report.Created, report.Adopted, report.Conflicts)
	}
}

// TestSyncAdoptsAdjacentBookingsInOneBlock täcker personalens vanligaste
// mönster: kommunen har två bokningar efter varandra medan MATCHi har ett
// enda sammanhängande block för samma tid.
func TestSyncAdoptsAdjacentBookingsInOneBlock(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}

	// MATCHi har 18:00-21:00 som ett block.
	schedule := scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 21 * 60}},
	})
	booked := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{
		slots: schedule.Slots,
		taken: &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: schedule},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, at(18, 0), at(19, 30), "Sundsvalls Tennisklubb"),
		testAppointment(2, 628, at(19, 30), at(21, 0), "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Adopted != 2 {
		t.Errorf("adopted = %d, vill ha 2", report.Adopted)
	}

	if report.Conflicts != 0 {
		t.Errorf("conflicts = %d, vill ha 0 (blocket ligger inom kommunens tid)", report.Conflicts)
	}

	first, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || first == nil {
		t.Fatalf("bokning 1 sparades inte: %v", err)
	}

	if len(strings.Split(first.MatchiSlotID, ",")) != 3 {
		t.Errorf("bokning 1 fick slotter %q, vill ha 3", first.MatchiSlotID)
	}

	second, err := db.FindBooking(context.Background(), 2, 11344)
	if err != nil || second == nil {
		t.Fatalf("bokning 2 sparades inte: %v", err)
	}

	if len(strings.Split(second.MatchiSlotID, ",")) != 3 {
		t.Errorf("bokning 2 fick slotter %q, vill ha 3", second.MatchiSlotID)
	}
}

// TestSyncConflictsWhenBlockExtendsBeyondKommunTime ser till att ett block
// som sticker utanför kommunens tid inte adopteras.
func TestSyncConflictsWhenBlockExtendsBeyondKommunTime(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}

	// MATCHi har 18:00-22:00, kommunen bara 18:00-21:00.
	schedule := scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 22 * 60}},
	})
	booked := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{
		slots: schedule.Slots,
		taken: &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: schedule},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, at(18, 0), at(21, 0), "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Adopted != 0 {
		t.Errorf("adopted = %d, vill ha 0", report.Adopted)
	}

	if report.Conflicts != 1 {
		t.Errorf("conflicts = %d, vill ha 1", report.Conflicts)
	}
}

// TestSyncAdoptsStaffBookingThatExtendsBeyondKommunTime täcker personalens
// block som sträcker sig utanför kommunens tid: ligger det på personalens
// kund är det ändå kommunens bokning.
func TestSyncAdoptsStaffBookingThatExtendsBeyondKommunTime(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}

	// MATCHi har 18:00-20:00, kommunen vill 18:00-19:30.
	schedule := scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 20 * 60}},
	})
	booked := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{
		slots:            schedule.Slots,
		memberCustomerID: DefaultStaffCustomerID,
		taken:            &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: schedule},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, at(18, 0), at(19, 30), "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Adopted != 1 {
		t.Errorf("adopted = %d, vill ha 1 (personalkundens block)", report.Adopted)
	}

	if report.Conflicts != 0 {
		t.Errorf("conflicts = %d, vill ha 0", report.Conflicts)
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bokningen sparades inte: %v", err)
	}

	// Bara kommunens tre halvtimmar kopplas, inte blockets sista.
	if len(strings.Split(booking.MatchiSlotID, ",")) != 3 {
		t.Errorf("slotter = %q, vill ha 3", booking.MatchiSlotID)
	}
}

// TestCommentForShortensToOrganization kontrollerar att kommentaren kortas
// till "Synk: <organisation>".
func TestCommentForShortensToOrganization(t *testing.T) {
	tests := []struct {
		name        string
		description string
		location    string
		want        string
	}{
		{
			name:        "organisation och aktivitet",
			description: "Ulno AB/Prolympia   - Skolidrott",
			location:    "Baldershallen 4",
			want:        "Synk: Ulno AB/Prolympia",
		},
		{
			name:        "bara organisation",
			description: "Sundsvalls Tennisklubb",
			location:    "Baldershallen 1",
			want:        "Synk: Sundsvalls Tennisklubb",
		},
		{
			name:     "fallback till plats",
			location: "Baldershallen 1",
			want:     "Synk: Baldershallen 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := commentFor(actorsmartbook.Appointment{
				Description: tt.description,
				Location:    tt.location,
			})
			if got != tt.want {
				t.Errorf("commentFor = %q, vill ha %q", got, tt.want)
			}
		})
	}
}

// TestSyncUpdatesCommentToKommunDescription kontrollerar att kommentaren
// speglas till MATCHi när UPDATE_COMMENTS är på.
func TestSyncUpdatesCommentToKommunDescription(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}

	schedule := scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 19*60 + 30}},
	})
	booked := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{
		slots:            schedule.Slots,
		memberCustomerID: DefaultStaffCustomerID,
		bookingComment:   "Kommun",
		taken:            &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: schedule},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, at(18, 0), at(19, 30), "Bergsåkers Badmintonklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773, UpdateComments: true}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Updated != 1 {
		t.Errorf("updated = %d, vill ha 1", report.Updated)
	}

	if len(matchiClient.comments) != 1 {
		t.Fatalf("kommentarer = %d, vill ha 1", len(matchiClient.comments))
	}

	if !strings.HasSuffix(matchiClient.comments[0], "=Synk: Bergsåkers Badmintonklubb") {
		t.Errorf("kommentar = %q", matchiClient.comments[0])
	}
}

// TestSyncLeavesCommentAloneWhenItAlreadyMatches ser till att en korrekt
// kommentar inte skrivs om.
func TestSyncLeavesCommentAloneWhenItAlreadyMatches(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}

	schedule := scheduleFor(day, []string{"1. Idrottshall"}, map[string][][2]int{
		"1. Idrottshall": {{18 * 60, 19*60 + 30}},
	})
	booked := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{
		slots:            schedule.Slots,
		memberCustomerID: DefaultStaffCustomerID,
		bookingComment:   "Synk: Bergsåkers Badmintonklubb",
		taken:            &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: schedule},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, at(18, 0), at(19, 30), "Bergsåkers Badmintonklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773, UpdateComments: true}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Updated != 0 || len(matchiClient.comments) != 0 {
		t.Errorf("kommentaren skrevs om: updated=%d comments=%v", report.Updated, matchiClient.comments)
	}
}

// TestPreflightReportsUnknownCourtAsError ser till att ett felaktigt bannamn
// i court_mappings blir ett fel - inte en konflikt.
func TestPreflightReportsUnknownCourtAsError(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(90 * time.Minute)

	// Schemat har "1. Idrottshall" men kopplingen säger något annat.
	schedule := scheduleFor(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc),
		[]string{"1. Idrottshall"}, nil)
	matchiClient := &fakeMatchi{slots: schedule.Slots}

	db := newFakeStore([]store.CourtMapping{{
		KommunResourceID:   628,
		KommunResourceName: "Baldershallen 1",
		MatchiCourtID:      11344,
		MatchiCourtName:    "Idrottshall 1",
	}})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773, Preflight: true}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Conflicts != 0 {
		t.Errorf("conflicts = %d, vill ha 0 (felet är ett bannamn, inte en konflikt)", report.Conflicts)
	}

	if len(report.Errors) == 0 {
		t.Error("felaktigt bannamn ska rapporteras som fel")
	}
}

// TestChangeLogRecordsAdoption kontrollerar att adoptionen hamnar i loggen.
func TestChangeLogRecordsAdoption(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(90 * time.Minute)

	schedule := scheduleFor(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc),
		[]string{"1. Idrottshall"}, map[string][][2]int{"1. Idrottshall": {{18 * 60, 19*60 + 30}}})
	booked := bookedSlots(schedule, "1. Idrottshall")

	matchiClient := &fakeMatchi{
		slots:            schedule.Slots,
		memberCustomerID: DefaultStaffCustomerID,
		taken:            &matchi.ErrSlotTaken{CourtName: "1. Idrottshall", Slots: booked, Schedule: schedule},
	}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773}, loc)

	if _, err := syncer.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(db.changes) == 0 {
		t.Fatal("inga rader i ändringsloggen")
	}

	found := false
	for _, change := range db.changes {
		if change.Action == store.ActionAdopted && change.KommunAppointmentID == 1 {
			found = true
			if change.RunID == "" {
				t.Error("loggraden saknar run_id")
			}
			if change.Actor != "sync" {
				t.Errorf("actor = %q, vill ha sync", change.Actor)
			}
		}
	}

	if !found {
		t.Errorf("adoptionen loggades inte: %+v", db.changes)
	}
}

// TestSettingsOverridePolicy kontrollerar att settings-tabellen styr policyn.
func TestSettingsOverridePolicy(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)

	db := newFakeStore([]store.CourtMapping{testMapping()})
	db.settings["sync.days"] = "1"
	db.settings["sync.organization_filter"] = "Sundsvalls Tennisklubb"

	// En bokning som filtreras bort av inställningen.
	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, start.Add(time.Hour), "Någon annan förening"),
	}}

	syncer := New(kommun, &fakeMatchi{}, db, Config{Days: 21, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if days := report.To.Sub(report.From).Hours() / 24; days != 1 {
		t.Errorf("perioden är %.0f dygn, vill ha 1 (från settings)", days)
	}

	if report.Skipped != 1 {
		t.Errorf("skipped = %d, vill ha 1 (organisationsfiltret från settings)", report.Skipped)
	}
}

// TestSyncTreatsClosedDayAsSkipped ser till att en stängd dag inte blir ett fel.
func TestSyncTreatsClosedDayAsSkipped(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)

	matchiClient := &fakeMatchi{closed: true}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, start.Add(time.Hour), "Sundsvalls Tennisklubb"),
	}}

	syncer := New(kommun, matchiClient, db, Config{Days: 1, CustomerID: 1660773}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Closed != 1 {
		t.Errorf("closed = %d, vill ha 1", report.Closed)
	}

	if len(report.Errors) != 0 {
		t.Errorf("stängd dag ska inte ge fel: %v", report.Errors)
	}
}

// TestOrphanNeedsGracePeriod ser till att en bokning inte avbokas första
// gången den saknas i kommunens svar.
func TestOrphanNeedsGracePeriod(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(time.Hour)

	db := newFakeStore([]store.CourtMapping{testMapping()})

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-a",
		MatchiBookingID:     "777",
		StartTime:           start,
		EndTime:             end,
		Status:              StatusSynced,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	matchiClient := &fakeMatchi{}
	syncer := New(&fakeKommun{}, matchiClient, db, Config{Days: 1, CustomerID: 1660773, RemoveOrphans: true}, loc)

	// Första körningen: bokningen saknas, men ska bara markeras.
	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Orphans != 1 {
		t.Errorf("orphans = %d, vill ha 1", report.Orphans)
	}

	if len(matchiClient.cancel) != 0 {
		t.Errorf("avbokade första gången: %v", matchiClient.cancel)
	}

	booking, _ := db.FindBooking(context.Background(), 1, 11344)
	if booking == nil || booking.OrphanSince == nil {
		t.Fatalf("orphan_since sparades inte: %+v", booking)
	}

	// Andra körningen efter karensen: nu ska den avbokas.
	booking.OrphanSince = ptrTime(time.Now().Add(-time.Hour))
	db.bookings[[2]int64{1, 11344}] = *booking

	report, err = syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(matchiClient.cancel) == 0 {
		t.Error("bokningen avbokades inte efter karensen")
	}

	if _, err := db.FindBooking(context.Background(), 1, 11344); err == nil {
		existing, _ := db.FindBooking(context.Background(), 1, 11344)
		if existing != nil {
			t.Errorf("bokningen finns kvar: %+v", existing)
		}
	}
}

// TestOrphanIgnoresFilteredAppointments ser till att organizationsfiltret inte
// gör bokningar till orphans.
func TestOrphanIgnoresFilteredAppointments(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)

	db := newFakeStore([]store.CourtMapping{testMapping()})

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-a",
		MatchiBookingID:     "777",
		StartTime:           start,
		EndTime:             start.Add(time.Hour),
		Status:              StatusSynced,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, start.Add(time.Hour), "Annan förening"),
	}}

	syncer := New(kommun, &fakeMatchi{}, db, Config{
		Days:               1,
		CustomerID:         1660773,
		OrganizationFilter: "Sundsvalls Tennisklubb",
		RemoveOrphans:      true,
	}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Orphans != 0 {
		t.Errorf("orphans = %d, vill ha 0 (organisationsfiltret får inte skapa orphans)", report.Orphans)
	}
}

// ptrTime hjälper orphan-testet.
func ptrTime(value time.Time) *time.Time {
	return &value
}

// TestNewBookingsUseStaffCustomer ser till att bokningar skapas på personalens
// kund (BAB ströbokning) när ingen annan kund angetts.
func TestNewBookingsUseStaffCustomer(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)

	db := newFakeStore([]store.CourtMapping{testMapping()})
	matchiClient := &fakeMatchi{}
	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, start.Add(time.Hour), "Sundsvalls Tennisklubb"),
	}}

	// ingen CustomerID angiven - ska falla tillbaka på personalens kund
	syncer := New(kommun, matchiClient, db, Config{Days: 1}, loc)

	if _, err := syncer.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(matchiClient.booked) != 1 {
		t.Fatalf("bokade %d gånger, vill ha 1", len(matchiClient.booked))
	}

	if matchiClient.booked[0].CustomerID != DefaultStaffCustomerID {
		t.Errorf("kund = %d, vill ha %d (BAB ströbokning)", matchiClient.booked[0].CustomerID, DefaultStaffCustomerID)
	}
}

func TestSyncSkipsManuallyCancelledBooking(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-1",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
		Status:              StatusManuallyCancelled,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	// Både ändringsloopen och den dagliga avstämningen ska hoppa över den.
	for _, verify := range []bool{false, true} {
		syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773, VerifyAll: verify}, loc)

		report, err := syncer.Run(context.Background())
		if err != nil {
			t.Fatalf("Run (verify=%t): %v", verify, err)
		}

		if report.Skipped != 1 {
			t.Errorf("skipped = %d, vill ha 1 (verify=%t)", report.Skipped, verify)
		}

		if report.Created != 0 || report.Moved != 0 {
			t.Errorf("manuellt avbokad bokning ändrades: created=%d moved=%d (verify=%t)", report.Created, report.Moved, verify)
		}
	}

	if len(matchiClient.booked) != 0 || len(matchiClient.moved) != 0 {
		t.Fatal("en manuellt avbokad bokning ska inte bokas tillbaka")
	}

	if matchiClient.scheduleCalls != 0 {
		t.Errorf("schemat lästes %d gånger, vill ha 0", matchiClient.scheduleCalls)
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bokningen försvann: %v", err)
	}

	if booking.Status != StatusManuallyCancelled {
		t.Errorf("status = %q, vill ha %q", booking.Status, StatusManuallyCancelled)
	}
}

func TestSyncResyncsManuallyCancelledWhenTimeChanges(t *testing.T) {
	loc := time.UTC
	oldStart := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	oldEnd := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)
	newStart := time.Date(2026, 11, 6, 14, 0, 0, 0, loc)
	newEnd := time.Date(2026, 11, 6, 16, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, newStart, newEnd, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{}
	db := newFakeStore([]store.CourtMapping{testMapping()})
	notifier := &fakeNotifier{}

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-1",
		MatchiBookingID:     "999",
		StartTime:           oldStart,
		EndTime:             oldEnd,
		Status:              StatusManuallyCancelled,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	// Kommunen har flyttat bokningen till en ny tid - då gäller inte den
	// manuella avbokningen längre och den nya tiden ska synkas.
	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773, Notifier: notifier}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Created != 1 {
		t.Fatalf("created = %d, vill ha 1", report.Created)
	}

	if len(matchiClient.booked) != 1 || !matchiClient.booked[0].Start.Equal(newStart) {
		t.Fatalf("bokningen = %+v, vill ha start %s", matchiClient.booked, newStart)
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bokningen: %v", err)
	}

	if booking.Status != StatusSynced {
		t.Errorf("status = %q, vill ha %q", booking.Status, StatusSynced)
	}

	if !booking.StartTime.Equal(newStart) || !booking.EndTime.Equal(newEnd) {
		t.Errorf("tid = %s-%s, vill ha %s-%s", booking.StartTime, booking.EndTime, newStart, newEnd)
	}

	if len(notifier.cancelled) != 0 {
		t.Errorf("en flyttad bokning ska inte räknas som avbokad: %+v", notifier.cancelled)
	}
}

func TestSyncOrphanSkipsManuallyCancelledBooking(t *testing.T) {
	loc := time.UTC
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 18, 0, 0, 0, loc)
	end := start.Add(90 * time.Minute)
	orphanSince := now.Add(-time.Hour)

	db := newFakeStore([]store.CourtMapping{testMapping()})
	matchiClient := &fakeMatchi{}

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-1",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
		Status:              StatusManuallyCancelled,
		OrphanSince:         &orphanSince,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	// Kommunens bokning är borta, men den manuellt avbokade raden ska ligga
	// kvar utan att räknas som orphan eller avbokas igen.
	syncer := New(&fakeKommun{}, matchiClient, db, Config{Days: 21, CustomerID: 1660773, RemoveOrphans: true}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Orphans != 0 {
		t.Errorf("orphans = %d, vill ha 0", report.Orphans)
	}

	if len(matchiClient.cancel) != 0 {
		t.Errorf("avbokade %d gånger, vill ha 0", len(matchiClient.cancel))
	}

	if booking, err := db.FindBooking(context.Background(), 1, 11344); err != nil || booking == nil {
		t.Fatalf("bokningen togs bort: %v, %v", booking, err)
	} else if booking.Status != StatusManuallyCancelled {
		t.Errorf("status = %q, vill ha %q", booking.Status, StatusManuallyCancelled)
	}
}

func TestSyncMarksBookingCancelledInMatchi(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 11, 6, 11, 0, 0, 0, loc)
	end := time.Date(2026, 11, 6, 13, 0, 0, 0, loc)

	kommun := &fakeKommun{appointments: []actorsmartbook.Appointment{
		testAppointment(1, 628, start, end, "Sundsvalls Tennisklubb"),
	}}
	matchiClient := &fakeMatchi{} // bokningen saknas i MATCHi
	db := newFakeStore([]store.CourtMapping{testMapping()})
	notifier := &fakeNotifier{}

	if err := db.UpsertBooking(context.Background(), store.Booking{
		KommunAppointmentID: 1,
		KommunResourceID:    628,
		MatchiCourtID:       11344,
		MatchiSlotID:        "slot-1",
		MatchiBookingID:     "999",
		StartTime:           start,
		EndTime:             end,
		Status:              StatusSynced,
	}); err != nil {
		t.Fatalf("UpsertBooking: %v", err)
	}

	// En bokning som avbokats direkt i MATCHi (utan markering via stk)
	// markeras som manuellt avbokad, loggas och meddelas personalen i
	// stället för att bokas tillbaka.
	syncer := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773, VerifyAll: true, Notifier: notifier}, loc)

	report, err := syncer.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if report.Cancelled != 1 {
		t.Fatalf("cancelled = %d, vill ha 1", report.Cancelled)
	}

	if report.Created != 0 || len(matchiClient.booked) != 0 {
		t.Fatalf("bokningen bokades tillbaka: created=%d booked=%d", report.Created, len(matchiClient.booked))
	}

	booking, err := db.FindBooking(context.Background(), 1, 11344)
	if err != nil || booking == nil {
		t.Fatalf("bokningen: %v", err)
	}

	if booking.Status != StatusManuallyCancelled {
		t.Errorf("status = %q, vill ha %q", booking.Status, StatusManuallyCancelled)
	}

	cancelledLog := false
	for _, change := range db.changes {
		if change.Action == store.ActionManuallyCancelled && change.KommunAppointmentID == 1 {
			cancelledLog = true
		}
	}

	if !cancelledLog {
		t.Errorf("ändringsloggen saknar avbokningen: %+v", db.changes)
	}

	if len(notifier.cancelled) != 1 {
		t.Fatalf("personal meddelades %d gånger, vill ha 1", len(notifier.cancelled))
	}

	notice := notifier.cancelled[0]
	if notice.AppointmentID != 1 || notice.CourtName != "1. Idrottshall" || !notice.Start.Equal(start) || !notice.End.Equal(end) {
		t.Errorf("notisen = %+v", notice)
	}

	if !notice.CancelledInMatchi {
		t.Error("notisen anger inte att avbokningen gjorts i MATCHi")
	}

	// Nästa körning, både ändringsloopen och den dagliga avstämningen, ska
	// lämna den manuellt avbokade bokningen orörd.
	for _, verify := range []bool{false, true} {
		next := New(kommun, matchiClient, db, Config{Days: 21, CustomerID: 1660773, VerifyAll: verify}, loc)
		if _, err := next.Run(context.Background()); err != nil {
			t.Fatalf("andra körningen (verify=%t): %v", verify, err)
		}
	}

	if len(matchiClient.booked) != 0 || len(matchiClient.moved) != 0 {
		t.Fatal("en avbokad bokning i MATCHi ska inte bokas tillbaka")
	}
}
