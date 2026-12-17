// Package sync speglar bokningar från det kommunala bokningssystemet till
// MATCHi.
//
// Synkroniseringen hämtar ett antal dagar framåt i det kommunala
// bokningssystemet, jämför varje bokning mot det som redan finns i
// databasen och bokar, flyttar eller låter bli i MATCHi beroende på vad som
// har ändrats.
package sync

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	stdsync "sync"
	"time"

	"github.com/simonbrundin/stk/internal/actorsmartbook"
	"github.com/simonbrundin/stk/internal/mapping"
	"github.com/simonbrundin/stk/internal/matchi"
	"github.com/simonbrundin/stk/internal/notify"
	"github.com/simonbrundin/stk/internal/store"
)

// DefaultDays är hur många dagar som synkroniseras som standard.
const DefaultDays = 21

// DefaultVerifyDays är hur många dagar den dagliga avstämningen täcker.
const DefaultVerifyDays = 183

// DefaultLocationName är tidszonen anläggningarna ligger i.
const DefaultLocationName = "Europe/Stockholm"

// DefaultLinkCustomerID är MATCHis kund-id som används för bokningar som
// skapas via "Boka i MATCHi"-knappen.
//
// Synkroniseringen av kommunens bokningar görs på kommunens kund
// ("Kommunbokning"), medan de bokningar som görs manuellt ska hamna på den
// medlemskund som står för bokningen.
const DefaultLinkCustomerID int64 = 7067

// DefaultStaffCustomerID är MATCHis kund för personalens egna bokningar
// ("BAB ströbokning"). Den används för att känna igen bokningar som redan är
// kommunens, även när personalen bokat dem med andra tider.
const DefaultStaffCustomerID int64 = 4129789

// StatusConflict markerar en bokning som inte kunde speglas i MATCHi för att
// tiden redan är bokad av någon annan. Bokningen väntar på att en anställd
// godkänner en lösning och skrivs aldrig över automatiskt.
const StatusConflict = "conflict"

// StatusSynced markerar en bokning som är speglad i MATCHi.
const StatusSynced = "synced"

// StatusManuallyCancelled markerar en bokning som avbokats manuellt via stk.
// Den synkas inte tillbaka så länge kommunens tid är oförändrad.
const StatusManuallyCancelled = "manually_cancelled"

// KommunClient hämtar bokningar från det kommunala bokningssystemet.
type KommunClient interface {
	GetAppointments(ctx context.Context, from, to time.Time) ([]actorsmartbook.Appointment, error)
}

// MatchiClient gör bokningar och flyttningar i MATCHi.
type MatchiClient interface {
	Schedule(ctx context.Context, date time.Time) (*matchi.Schedule, error)
	Book(ctx context.Context, req matchi.BookRequest) (*matchi.BookingResult, error)
	Move(ctx context.Context, req matchi.MoveRequest) (*matchi.BookingResult, error)
	Cancel(ctx context.Context, slotIDs []string, refund bool) error
	BookingDetails(ctx context.Context, slotID string) (*matchi.BookingDetails, error)
	UpdateBookingComment(ctx context.Context, slotID, comment string) error
	EnsureBookingFlags(ctx context.Context, slotID string, customerID int64, show bool) (bool, error)
	InvalidateSession()
}

// Store lagrar kopplingen mellan de båda bokningssystemen.
type Store interface {
	ListCourtMappings(ctx context.Context) ([]store.CourtMapping, error)
	UpsertCourtMapping(ctx context.Context, mapping store.CourtMapping) error
	FindBooking(ctx context.Context, kommunAppointmentID, matchiCourtID int64) (*store.Booking, error)
	UpsertBooking(ctx context.Context, booking store.Booking) error
	DeleteBooking(ctx context.Context, kommunAppointmentID, matchiCourtID int64) error
	ListBookingsInRange(ctx context.Context, from, to time.Time) ([]store.Booking, error)

	UpsertConflict(ctx context.Context, conflict store.Conflict) (store.Conflict, bool, error)
	FindConflict(ctx context.Context, kommunAppointmentID, matchiCourtID int64) (*store.Conflict, error)
	ListConflicts(ctx context.Context, status string) ([]store.Conflict, error)
	ListUnnotifiedConflicts(ctx context.Context) ([]store.Conflict, error)
	GetConflict(ctx context.Context, id int64) (*store.Conflict, error)
	UpdateConflict(ctx context.Context, conflict store.Conflict) error
	MarkConflictNotified(ctx context.Context, id int64) error

	LogChange(ctx context.Context, change store.Change) error
	SetBookingStatus(ctx context.Context, kommunAppointmentID, matchiCourtID int64, status string) error
	GetSettings(ctx context.Context) (map[string]string, error)
	ListSettingRows(ctx context.Context) ([]store.SettingRow, error)
	UpsertSetting(ctx context.Context, key, value, actor string) error
	ListChanges(ctx context.Context, limit int) ([]store.Change, error)
	CleanupChangeLog(ctx context.Context, before time.Time) (int64, error)
	SetBookingOrphanSince(ctx context.Context, kommunAppointmentID, matchiCourtID int64, when time.Time) error
	ClearBookingOrphanSince(ctx context.Context, kommunAppointmentID, matchiCourtID int64) error
}

// Notifier meddelar personalen om nya konflikter och manuella avbokningar.
type Notifier interface {
	Digest(ctx context.Context, conflicts []store.Conflict) error
	BookingCancelled(ctx context.Context, notice notify.BookingCancellation) error
}

// Config styr hur synkroniseringen ska göras.
type Config struct {
	// Days är hur många dagar framåt som synkroniseras.
	Days int

	// CustomerID är MATCHis kund-id som bokningarna görs för.
	CustomerID int64

	// LinkCustomerID är MATCHis kund-id som bokningar skapade via
	// "Boka i MATCHi"-knappen görs för. Noll betyder att
	// DefaultLinkCustomerID används.
	LinkCustomerID int64

	// OrganizationFilter är ett reguljärt uttryck som filtrerar vilka
	// bokningar i det kommunala systemet som ska speglas. Tomt filter
	// innebär att alla bokningar synkroniseras.
	OrganizationFilter string

	// RemoveOrphans avgör om bokningar som försvunnit från det kommunala
	// systemet ska avbokas i MATCHi. Standard är att lämna dem ifred,
	// eftersom en bokning kan döljas i det kommunala systemet.
	RemoveOrphans bool

	// Notifier meddelar personalen när en ny konflikt upptäckts. Noll
	// betyder att ingen notis skickas.
	Notifier Notifier

	// InvalidateCache tömmer eventuella cachar efter att MATCHi ändrats.
	InvalidateCache func()

	// StaffCustomerID är MATCHis kund-id för personalens egna bokningar
	// ("BAB ströbokning"). Bokningar på den kunden adopteras även när
	// blocket sträcker sig utanför kommunens tid.
	StaffCustomerID int64

	// UpdateComments uppdaterar kommentaren i MATCHi så att den speglar
	// kommunens beskrivning. Kunden på bokningen ändras inte.
	UpdateComments bool

	// Preflight beskriver vad en skarp körning skulle göra utan att skriva
	// något i MATCHi eller databasen.
	Preflight bool

	// VerifyAll läser MATCHi-schemat även för bokningar som redan är synkade
	// och oförändrade. Används av den dagliga avstämningen; den täta
	// ändringsloopen hoppar över dem för att spara MATCHi-anrop.
	VerifyAll bool

	// DryRun rapporterar bara vad som skulle göras. Varken MATCHi eller
	// databasen rörs, vilket gör att dev-miljön kan köra synkroniseringen
	// utan att skriva i det skarpa MATCHi-kontot.
	DryRun bool
}

// Syncer speglar bokningar från det kommunala systemet till MATCHi.
type Syncer struct {
	kommun          KommunClient
	matchiClient    MatchiClient
	store           Store
	config          Config
	loc             *time.Location
	invalidateCache func()

	detailsMu stdsync.Mutex
	details   map[string]*matchi.BookingDetails

	// runID identifierar en synkkörning i ändringsloggen.
	runID string
}

// DefaultLocation är tidszonen anläggningarna ligger i.
func DefaultLocation() *time.Location {
	loc, err := time.LoadLocation(DefaultLocationName)
	if err != nil {
		return time.UTC
	}

	return loc
}

// New skapar en synkroniserare.
func New(kommun KommunClient, matchiClient MatchiClient, store Store, config Config, loc *time.Location) *Syncer {
	if config.Days <= 0 {
		config.Days = DefaultDays
	}
	if config.LinkCustomerID <= 0 {
		config.LinkCustomerID = DefaultLinkCustomerID
	}
	if config.StaffCustomerID <= 0 {
		config.StaffCustomerID = DefaultStaffCustomerID
	}
	// Bokningarna görs på personalens kund ("BAB ströbokning") när ingen
	// annan kund angetts.
	if config.CustomerID <= 0 {
		config.CustomerID = config.StaffCustomerID
	}
	if loc == nil {
		loc = DefaultLocation()
	}

	return &Syncer{
		details:         map[string]*matchi.BookingDetails{},
		kommun:          kommun,
		matchiClient:    matchiClient,
		store:           store,
		config:          config,
		loc:             loc,
		invalidateCache: config.InvalidateCache,
	}
}

// Report sammanfattar en synkronisering.
type Report struct {
	// @Description	Periodens början i lokal tid
	// @Example		2026-11-06T00:00:00+01:00
	From time.Time `json:"from"`

	// @Description	Periodens slut i lokal tid
	// @Example		2026-11-27T00:00:00+01:00
	To time.Time `json:"to"`

	// @Description	Antal bokningar som skapades i MATCHi
	// @Example		3
	Created int `json:"created"`

	// @Description	Antal bokningar som flyttades i MATCHi
	// @Example		1
	Moved int `json:"moved"`

	// @Description	Antal bokningar som var oförändrade
	// @Example		42
	Unchanged int `json:"unchanged"`

	// @Description	Antal bokningar i det kommunala systemet som hoppades över
	// @Example		5
	Skipped int `json:"skipped"`

	// @Description	Antal bokningar i databasen som inte längre finns i det kommunala systemet
	// @Example		0
	Orphans int `json:"orphans"`

	// @Description	Antal bokningar som inte kunde speglas i MATCHi för att tiden redan är bokad av någon annan
	// @Example		1
	Conflicts int `json:"conflicts"`

	// @Description	Antal bokningar där kommentaren i MATCHi uppdaterades
	// @Example		0
	Updated int `json:"updated"`

	// @Description	Antal bokningar som redan fanns i MATCHi med exakt rätt tid och därför adopterades
	// @Example		0
	Adopted int `json:"adopted"`

	// @Description	True om körningen bara beskriver vad som skulle göras
	// @Example		false
	Preflight bool `json:"preflight"`

	// @Description	Exempel på konflikter, för avstämning
	// @Example		["2026-12-14 17:00-18:30 1. Idrottshall: BAB ströbokning"]
	Samples []string `json:"samples,omitempty"`

	// @Description	Antal bokningar på dagar då anläggningen är stängd i MATCHi
	// @Example		0
	Closed int `json:"closed"`

	// @Description	Antal konflikter som stängdes för att kommunbokningen försvunnit
	// @Example		0
	ResolvedConflicts int `json:"resolved_conflicts"`

	// @Description	Antal kommunbokningar som avbokats direkt i MATCHi och markerats som manuellt avbokade
	// @Example		0
	Cancelled int `json:"cancelled"`

	// @Description	True om inget skrevs - rapporten är bara en simulering
	// @Example		false
	DryRun bool `json:"dry_run"`

	// @Description	Fel som uppstod under synkroniseringen
	Errors []string `json:"errors,omitempty"`

	// @Description	Väntade MATCHi-konflikter eller schemavvikelser som inte är tekniska fel
	// @Example		["kunde inte flytta 1. Squash: matchi: tiden är redan bokad på 1. Squash (19:00-19:30)"]
	Warnings []string `json:"warnings,omitempty"`
}

// Run synkroniserar det kommunala bokningssystemet mot MATCHi.
//
// Policyn (vilka organisationer som speglas, hur många dygn, om kommentarer
// ska uppdateras) läses ur settings-tabellen och har defaultvärden i koden.
// Säkerhetsbrytarna SYNC_DRY_RUN/MAIL_ENABLED är kvar som miljövariabler.
func (s *Syncer) Run(ctx context.Context) (*Report, error) {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		log.Printf("sync: kunde inte läsa inställningar, använder standard: %v", err)
		settings = nil
	}

	run := New(s.kommun, s.matchiClient, s.store, applyPolicy(s.config, settings), s.loc)
	run.invalidateCache = s.invalidateCache
	run.runID = newRunID()

	return run.execute(ctx)
}

// execute kör själva synkroniseringen.
func (s *Syncer) execute(ctx context.Context) (*Report, error) {
	mappings, err := s.store.ListCourtMappings(ctx)
	if err != nil {
		return nil, err
	}

	if len(mappings) == 0 {
		return nil, fmt.Errorf("sync: ingen koppling mellan kommunresurser och MATCHi-banor finns")
	}

	now := time.Now().In(s.loc)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.loc)
	to := from.AddDate(0, 0, s.config.Days)

	appointments, err := s.fetchAppointments(ctx, from, to)
	if err != nil {
		return nil, err
	}

	report := &Report{From: from, To: to, DryRun: s.config.DryRun, Preflight: s.config.Preflight}
	filter, err := compileFilter(s.config.OrganizationFilter)
	if err != nil {
		return nil, err
	}

	s.detailsMu.Lock()
	s.details = map[string]*matchi.BookingDetails{}
	s.detailsMu.Unlock()

	seen := map[int64]bool{}
	newConflicts := []store.Conflict{}
	courtNames := mappingCourtNames(mappings)
	schedules := map[string]*matchi.Schedule{}
	ranges := kommunRanges(appointments, mappings, filter)

	for _, appointment := range appointments {
		// Alla bokningar som kommunen svarar med räknas som "finns kvar".
		// Filter och resursmappning styr bara om vi speglar dem - de får
		// aldrig göra en bokning till orphan.
		seen[appointment.ID] = true

		courts := mapping.Courts(appointment, mappings)
		if len(courts) == 0 {
			report.Skipped++
			continue
		}

		if !filter.Matches(appointment) {
			report.Skipped++
			continue
		}

		start, end := matchi.NormalizeRange(appointment.Start, appointment.End)
		if !end.After(start) {
			report.Skipped++
			continue
		}

		for _, court := range courts {
			s.syncBooking(ctx, appointment, court, start, end, courtNames, schedules, ranges, &newConflicts, report)
		}
	}

	if s.config.Preflight {
		return report, nil
	}

	s.handleOrphans(ctx, seen, from, to, report)
	s.closeStaleConflicts(ctx, seen, from, to, report)

	// Ett sammandrag per körning, inte ett mejl per konflikt.
	if len(newConflicts) > 0 {
		s.notify(ctx, newConflicts, report)
	}
	s.retryNotifications(ctx, report)

	// Ändringsloggen sparas i tolv månader.
	if deleted, err := s.store.CleanupChangeLog(ctx, time.Now().AddDate(-1, 0, 0)); err != nil {
		log.Printf("sync: kunde inte rensa ändringsloggen: %v", err)
	} else if deleted > 0 {
		log.Printf("sync: rensade %d gamla loggrader", deleted)
	}

	return report, nil
}

// syncBooking synkroniserar en enskild bokning mot MATCHi.
//
// Synkroniseringen är självåterställande: om bokningen har flyttats eller
// tagits bort direkt i MATCHi flyttas eller bokas den om, så att MATCHi
// alltid speglar det kommunala bokningssystemet.
func (s *Syncer) syncBooking(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, start, end time.Time, courtNames []string, schedules map[string]*matchi.Schedule, ranges map[string][]timeRange, newConflicts *[]store.Conflict, report *Report) {
	if s.config.Preflight {
		s.preflight(ctx, appointment, court, start, end, schedules, ranges, report)
		return
	}

	existing, err := s.store.FindBooking(ctx, appointment.ID, court.MatchiCourtID)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte läsa bokning %d: %v", appointment.ID, err))
		return
	}

	if existing == nil {
		s.createBooking(ctx, appointment, court, start, end, courtNames, ranges, newConflicts, report)
		return
	}

	// En manuell avbokning via stk gäller bara den avbokade tid som sparades.
	// Är kommunens tid oförändrad rörs den inte - synken ska inte boka tillbaka den.
	if isManuallyCancelled(existing, start, end) {
		report.Skipped++
		return
	}

	// En olöst konflikt läses inte om mot MATCHi så länge tiden är oförändrad.
	// Den ligger kvar i kön till dess att en anställd godkänner en lösning.
	if isOpenConflict(existing, start, end) {
		// Personalen kan ha lagt in bokningen för hand efter att konflikten
		// skapades - då adopteras den och ärendet stängs.
		if s.adoptMatchingBooking(ctx, appointment, court, start, end, schedules, ranges, report) {
			return
		}

		report.Conflicts++
		return
	}

	// Ändringsloopen rör bara bokningar som är nya eller ändrade. Den dagliga
	// avstämningen (VerifyAll) läser om allt för att hitta drift i MATCHi.
	if !s.config.VerifyAll && existing.Status == StatusSynced &&
		existing.StartTime.Equal(start) && existing.EndTime.Equal(end) {
		report.Unchanged++
		return
	}

	schedule, err := s.schedule(ctx, schedules, start)
	if err != nil {
		if errors.Is(err, matchi.ErrNoSlots) {
			// Anläggningen är stängd den dagen - inget att synka.
			report.Closed++
			return
		}

		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte läsa schemat i MATCHi: %v", err))
		return
	}

	booked := bookedSlots(schedule, court.MatchiCourtName)

	// Bokningen ligger redan rätt i MATCHi.
	for _, slot := range booked {
		if slot.Start.Equal(start) && slot.End.Equal(end) {
			if slot.SlotID != existing.MatchiSlotID || slot.BookingID != existing.MatchiBookingID {
				s.saveBooking(ctx, appointment, court, slot, start, end, report)
			}
			report.Unchanged++
			return
		}
	}

	// Bokningen finns i MATCHi men på en annan tid, och flyttas tillbaka.
	for _, slot := range booked {
		if existing.MatchiBookingID != "" && slot.BookingID == existing.MatchiBookingID {
			s.moveBooking(ctx, appointment, court, slot.SlotID, start, end, report)
			return
		}
	}

	// Bokningen fanns i MATCHi på rätt tid när den synkades, men är nu borta.
	// Då har den avbokats direkt i MATCHi. Markera den som manuellt avbokad
	// (samma spärr som en avbokning via stk) och boka inte tillbaka den.
	if existing.Status == StatusSynced && existing.StartTime.Equal(start) && existing.EndTime.Equal(end) {
		s.markCancelledInMatchi(ctx, appointment, court, existing, report)
		return
	}

	s.createBooking(ctx, appointment, court, start, end, courtNames, ranges, newConflicts, report)
}

// markCancelledInMatchi markerar en kommunbokning som avbokats direkt i
// MATCHi som manuellt avbokad, loggar ändringen och meddelar personalen.
// Samma spärr som vid en avbokning via stk gäller: bokningen visas som
// "Manuellt avbokad" och bokas inte tillbaka så länge kommunens tid är
// oförändrad.
func (s *Syncer) markCancelledInMatchi(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, existing *store.Booking, report *Report) {
	report.Cancelled++

	if s.config.DryRun {
		return
	}

	if err := s.store.SetBookingStatus(ctx, appointment.ID, court.MatchiCourtID, StatusManuallyCancelled); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte markera bokning %d som avbokad i MATCHi: %v", appointment.ID, err))
		return
	}

	s.logChange(ctx, store.Change{
		Action:              store.ActionManuallyCancelled,
		KommunAppointmentID: appointment.ID,
		MatchiCourtID:       court.MatchiCourtID,
		MatchiBookingID:     existing.MatchiBookingID,
		MatchiSlotID:        existing.MatchiSlotID,
		Before:              map[string]any{"status": existing.Status},
		After:               map[string]any{"status": StatusManuallyCancelled},
		Detail:              "bokningen avbokades i MATCHi och synkas inte tillbaka",
	})

	if s.config.Notifier == nil {
		return
	}

	notice := notify.BookingCancellation{
		AppointmentID:     appointment.ID,
		CourtName:         court.MatchiCourtName,
		Start:             existing.StartTime,
		End:               existing.EndTime,
		Description:       appointment.Description,
		CancelledInMatchi: true,
	}

	if err := s.config.Notifier.BookingCancelled(ctx, notice); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte skicka mejl om avbokad bokning %d: %v", appointment.ID, err))
	}
}

// maxWindowDays är kommunens API-gräns för en period.
const maxWindowDays = 31

// fetchAppointments hämtar kommunens bokningar i fönster om högst 31 dygn.
//
// Sex månaders avstämning kräver flera anrop, eftersom API:t avvisar längre
// perioder. Dubbletter tas bort på boknings-id.
func (s *Syncer) fetchAppointments(ctx context.Context, from, to time.Time) ([]actorsmartbook.Appointment, error) {
	appointments := []actorsmartbook.Appointment{}
	seen := map[int64]bool{}

	for start := from; start.Before(to); {
		end := start.AddDate(0, 0, maxWindowDays)
		if end.After(to) {
			end = to
		}

		batch, err := s.kommun.GetAppointments(ctx, start, end)
		if err != nil {
			return nil, fmt.Errorf("sync: hämta bokningar: %w", err)
		}

		for _, appointment := range batch {
			if seen[appointment.ID] {
				continue
			}
			seen[appointment.ID] = true
			appointments = append(appointments, appointment)
		}

		start = end
	}

	return appointments, nil
}

// maxCachedSchedules är hur många dygnsscheman som hålls i minnet samtidigt.
//
// En dag är ~1400 slotter, så en sexmånaderskörning (183 dygn) blir för stor
// att cacha allt - då dödas podden av OOM. Bokningarna kommer i datumordning,
// så en liten cache räcker.
const maxCachedSchedules = 8

// schedule läser dygnsschemat en gång per dag och körning.
//
// Avstämningen läser flera månader, och en dag kan innehålla många bokningar.
// Utan cachen skulle samma schema hämtas om och om igen (~5 s per gång).
func (s *Syncer) schedule(ctx context.Context, schedules map[string]*matchi.Schedule, day time.Time) (*matchi.Schedule, error) {
	key := day.In(s.loc).Format("2006-01-02")
	if schedule, ok := schedules[key]; ok {
		return schedule, nil
	}

	schedule, err := s.matchiClient.Schedule(ctx, day)
	if err != nil {
		return nil, err
	}

	// Släpp gamla dygn så att minnet inte växer med fönstret.
	if len(schedules) >= maxCachedSchedules {
		for old := range schedules {
			delete(schedules, old)
		}
	}

	schedules[key] = schedule

	return schedule, nil
}

// timeRange är ett tidsintervall.
type timeRange struct {
	start time.Time
	end   time.Time
}

// kommunRanges bygger kommunens bokade intervall per MATCHi-bana.
//
// Intervallet används för att avgöra om ett sammanhängande block i MATCHi
// ligger helt inom kommunens bokade tid - då är det kommunens eget block,
// även om kommunen har delat upp det i flera bokningar.
func kommunRanges(appointments []actorsmartbook.Appointment, mappings []store.CourtMapping, filter *organizationFilter) map[string][]timeRange {
	ranges := map[string][]timeRange{}

	for _, appointment := range appointments {
		if !filter.Matches(appointment) {
			continue
		}

		start, end := matchi.NormalizeRange(appointment.Start, appointment.End)
		if !end.After(start) {
			continue
		}

		for _, court := range mapping.Courts(appointment, mappings) {
			ranges[court.MatchiCourtName] = append(ranges[court.MatchiCourtName], timeRange{start: start, end: end})
		}
	}

	for court, list := range ranges {
		ranges[court] = mergeRanges(list)
	}

	return ranges
}

// mergeRanges slår ihop överlappande och intilliggande intervall.
func mergeRanges(ranges []timeRange) []timeRange {
	if len(ranges) < 2 {
		return ranges
	}

	for i := 1; i < len(ranges); i++ {
		for j := i; j > 0 && ranges[j].start.Before(ranges[j-1].start); j-- {
			ranges[j], ranges[j-1] = ranges[j-1], ranges[j]
		}
	}

	merged := []timeRange{ranges[0]}
	for _, current := range ranges[1:] {
		last := &merged[len(merged)-1]
		if !current.start.After(last.end) {
			if current.end.After(last.end) {
				last.end = current.end
			}
			continue
		}
		merged = append(merged, current)
	}

	return merged
}

// insideRanges avgör om ett intervall ligger helt inom något av intervallen.
func insideRanges(ranges []timeRange, start, end time.Time) bool {
	for _, r := range ranges {
		if !start.Before(r.start) && !end.After(r.end) {
			return true
		}
	}

	return false
}

// applyPolicy lägger settings-tabellens värden ovanpå konfigurationen.
func applyPolicy(config Config, settings map[string]string) Config {
	if settings == nil {
		return config
	}

	if value := strings.TrimSpace(settings["sync.organization_filter"]); value != "" {
		config.OrganizationFilter = value
	}
	// Ändringsloopen och den dagliga avstämningen har egna fönster: loopen
	// ska vara kort och billig, avstämningen lång och grundlig.
	daysKey := "sync.days"
	if config.VerifyAll {
		daysKey = "verify.days"
	}
	if value := strings.TrimSpace(settings[daysKey]); value != "" {
		if days, err := strconv.Atoi(value); err == nil && days > 0 {
			config.Days = days
		}
	}
	if value, ok := settings["sync.remove_orphans"]; ok {
		config.RemoveOrphans = value == "true"
	}
	if value, ok := settings["sync.update_comments"]; ok {
		config.UpdateComments = value == "true"
	}
	if value := strings.TrimSpace(settings["matchi.staff_customer_id"]); value != "" {
		if id, err := strconv.ParseInt(value, 10, 64); err == nil && id > 0 {
			config.StaffCustomerID = id
		}
	}

	return config
}

// newRunID skapar en kort identifierare för en körning.
func newRunID() string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "run"
	}

	return hex.EncodeToString(buf)
}

// logChange skriver en rad i ändringsloggen. Fel här får aldrig stoppa
// synkroniseringen.
func (s *Syncer) logChange(ctx context.Context, change store.Change) {
	if s.runID == "" {
		return
	}

	change.RunID = s.runID
	if change.Actor == "" {
		change.Actor = "sync"
	}

	if err := s.store.LogChange(ctx, change); err != nil {
		log.Printf("sync: kunde inte logga ändring: %v", err)
	}
}

// encodeIDs slår ihop id:n till en sträng.
func encodeIDs(ids []string) string {
	return strings.Join(ids, ",")
}

// jsonOf gör om ett värde till en karta för loggen.
func jsonOf(value any) map[string]any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}

	result := map[string]any{}
	if err := json.Unmarshal(encoded, &result); err != nil {
		return nil
	}

	return result
}

// isManuallyCancelled avgör om bokningen avbokats manuellt via stk för samma
// tid som kommunen fortfarande har.
func isManuallyCancelled(existing *store.Booking, start, end time.Time) bool {
	return existing != nil &&
		existing.Status == StatusManuallyCancelled &&
		existing.StartTime.Equal(start) &&
		existing.EndTime.Equal(end)
}

// isOpenConflict avgör om en bokning redan väntar på en lösning för samma tid.
func isOpenConflict(existing *store.Booking, start, end time.Time) bool {
	return existing.Status == StatusConflict &&
		existing.StartTime.Equal(start) &&
		existing.EndTime.Equal(end)
}

// createBooking bokar en tid i MATCHi och sparar bokningen i databasen.
func (s *Syncer) createBooking(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, start, end time.Time, courtNames []string, ranges map[string][]timeRange, newConflicts *[]store.Conflict, report *Report) {
	if s.config.DryRun {
		report.Created++
		return
	}

	result, err := s.matchiClient.Book(ctx, matchi.BookRequest{
		CourtName:  court.MatchiCourtName,
		Start:      start,
		End:        end,
		CustomerID: s.config.CustomerID,
		Comment:    commentFor(appointment),
	})
	if err != nil {
		if errors.Is(err, matchi.ErrNoSlots) {
			report.Closed++
			return
		}

		var taken *matchi.ErrSlotTaken
		if errors.As(err, &taken) {
			// Personalen kan redan ha lagt in kommunens bokning för hand.
			// Täcker den kommunens tid exakt är det samma bokning - då
			// adopteras den i stället för att bli en konflikt.
			if slot, ok := s.adoptable(ctx, taken.Schedule, court.MatchiCourtName, start, end, ranges[court.MatchiCourtName]); ok {
				s.saveBooking(ctx, appointment, court, slot, start, end, report)
				s.logChange(ctx, store.Change{
					Action:              store.ActionAdopted,
					KommunAppointmentID: appointment.ID,
					MatchiCourtID:       court.MatchiCourtID,
					MatchiBookingID:     slot.BookingID,
					MatchiSlotID:        slot.SlotID,
					After:               jsonOf(map[string]any{"start": start, "end": end, "court": court.MatchiCourtName}),
					Detail:              "bokningen fanns redan i MATCHi och adopterades",
				})
				s.resolveOpenConflict(ctx, appointment, court)
				s.updateComment(ctx, appointment, court, slot, report)
				report.Adopted++
				return
			}

			if conflict, created := s.saveConflict(ctx, appointment, court, start, end, courtNames, taken, report); created {
				*newConflicts = append(*newConflicts, *conflict)
			}
			return
		}

		if errors.Is(err, matchi.ErrScheduleMismatch) {
			report.Warnings = append(report.Warnings, fmt.Sprintf("kunde inte boka %s: %v", court.MatchiCourtName, err))
			return
		}

		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte boka %s: %v", court.MatchiCourtName, err))
		return
	}

	s.saveBooking(ctx, appointment, court, matchi.Slot{SlotID: result.SlotID, BookingID: result.BookingID}, start, end, report)

	s.logChange(ctx, store.Change{
		Action:              store.ActionCreated,
		KommunAppointmentID: appointment.ID,
		MatchiCourtID:       court.MatchiCourtID,
		MatchiBookingID:     result.BookingID,
		MatchiSlotID:        result.SlotID,
		After:               jsonOf(map[string]any{"start": start, "end": end, "court": court.MatchiCourtName}),
		Detail:              "bokningen skapades i MATCHi",
	})

	s.resolveOpenConflict(ctx, appointment, court)

	report.Created++
}

// moveBooking flyttar en befintlig bokning i MATCHi.
func (s *Syncer) moveBooking(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, slotID string, start, end time.Time, report *Report) {
	if s.config.DryRun {
		report.Moved++
		return
	}

	result, err := s.matchiClient.Move(ctx, matchi.MoveRequest{
		SlotID:    slotID,
		Start:     start,
		End:       end,
		CourtName: court.MatchiCourtName,
	})
	if err != nil {
		var taken *matchi.ErrSlotTaken
		if errors.As(err, &taken) || errors.Is(err, matchi.ErrScheduleMismatch) {
			report.Warnings = append(report.Warnings, fmt.Sprintf("kunde inte flytta %s: %v", court.MatchiCourtName, err))
			return
		}

		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte flytta %s: %v", court.MatchiCourtName, err))
		return
	}

	s.saveBooking(ctx, appointment, court, matchi.Slot{SlotID: result.SlotID, BookingID: result.BookingID}, start, end, report)

	s.logChange(ctx, store.Change{
		Action:              store.ActionMoved,
		KommunAppointmentID: appointment.ID,
		MatchiCourtID:       court.MatchiCourtID,
		MatchiBookingID:     result.BookingID,
		MatchiSlotID:        result.SlotID,
		Before:              jsonOf(map[string]any{"slot_id": slotID}),
		After:               jsonOf(map[string]any{"start": start, "end": end, "court": court.MatchiCourtName}),
		Detail:              "bokningen flyttades till kommunens tid",
	})

	report.Moved++
}

// saveBooking sparar en bokning i databasen.
func (s *Syncer) saveBooking(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, slot matchi.Slot, start, end time.Time, report *Report) {
	if s.config.DryRun {
		return
	}

	if err := s.store.UpsertBooking(ctx, store.Booking{
		KommunAppointmentID: appointment.ID,
		KommunResourceID:    court.KommunResourceID,
		MatchiCourtID:       court.MatchiCourtID,
		MatchiBookingID:     slot.BookingID,
		MatchiSlotID:        slot.SlotID,
		StartTime:           start,
		EndTime:             end,
		Status:              StatusSynced,
	}); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte spara bokning %d: %v", appointment.ID, err))
	}
}

// adoptMatchingBooking adopterar en bokning som redan täcker kommunens tid.
//
// Returnerar true när en matchande bokning hittades och sparades.
func (s *Syncer) adoptMatchingBooking(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, start, end time.Time, schedules map[string]*matchi.Schedule, ranges map[string][]timeRange, report *Report) bool {
	schedule, err := s.schedule(ctx, schedules, start)
	if err != nil {
		return false
	}

	matched, ok := s.adoptable(ctx, schedule, court.MatchiCourtName, start, end, ranges[court.MatchiCourtName])
	if !ok {
		return false
	}

	s.saveBooking(ctx, appointment, court, matched, start, end, report)
	s.logChange(ctx, store.Change{
		Action:              store.ActionAdopted,
		KommunAppointmentID: appointment.ID,
		MatchiCourtID:       court.MatchiCourtID,
		MatchiBookingID:     matched.BookingID,
		MatchiSlotID:        matched.SlotID,
		After:               jsonOf(map[string]any{"start": start, "end": end, "court": court.MatchiCourtName}),
		Detail:              "öppen konflikt löstes genom adoption",
	})
	s.resolveOpenConflict(ctx, appointment, court)
	s.updateComment(ctx, appointment, court, matched, report)
	report.Adopted++

	return true
}

// bookingDetails läser uppgifterna om en bokning, med cache per körning.
func (s *Syncer) bookingDetails(ctx context.Context, slotID string) (*matchi.BookingDetails, bool) {
	s.detailsMu.Lock()
	cached, ok := s.details[slotID]
	s.detailsMu.Unlock()

	if ok {
		return cached, cached != nil
	}

	details, err := s.matchiClient.BookingDetails(ctx, slotID)
	if err != nil {
		return nil, false
	}

	s.detailsMu.Lock()
	s.details[slotID] = details
	s.detailsMu.Unlock()

	return details, true
}

// bookingCustomer läser vilken kund en bokning tillhör.
func (s *Syncer) bookingCustomer(ctx context.Context, slotID string) (int64, bool) {
	details, ok := s.bookingDetails(ctx, slotID)
	if !ok || details.CustomerID == 0 {
		return 0, false
	}

	return details.CustomerID, true
}

// updateComment speglar kommunens beskrivning till MATCHi.
//
// Bara kommentaren ändras - kund, tid och typ skickas tillbaka orörda.
func (s *Syncer) updateComment(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, matched matchi.Slot, report *Report) {
	if !s.config.UpdateComments || s.config.DryRun || s.config.Preflight {
		return
	}

	slotID := strings.Split(matched.SlotID, ",")[0]
	if slotID == "" {
		return
	}

	if strings.TrimSpace(appointment.Description) == "" && strings.TrimSpace(appointment.Location) == "" {
		return
	}

	desired := commentFor(appointment)

	details, ok := s.bookingDetails(ctx, slotID)
	if !ok || strings.TrimSpace(details.Comment) == desired {
		return
	}

	if err := s.matchiClient.UpdateBookingComment(ctx, slotID, desired); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte uppdatera kommentaren på %s: %v", matched.CourtName, err))
		return
	}

	// Cachen ska spegla det nya värdet.
	s.detailsMu.Lock()
	details.Comment = desired
	s.detailsMu.Unlock()

	s.logChange(ctx, store.Change{
		Action:              store.ActionCommentUpdated,
		KommunAppointmentID: appointment.ID,
		MatchiCourtID:       court.MatchiCourtID,
		MatchiSlotID:        slotID,
		Before:              jsonOf(map[string]string{"comment": details.Comment}),
		After:               jsonOf(map[string]string{"comment": desired}),
		Detail:              "kommentaren speglades från kommunens bokning",
	})

	report.Updated++
}

// adoptable avgör om tiden redan är kommunens: först genom att blocket
// ligger inom kommunens tid, sedan genom att det ligger på personalens kund.
func (s *Syncer) adoptable(ctx context.Context, schedule *matchi.Schedule, court string, start, end time.Time, kommun []timeRange) (matchi.Slot, bool) {
	if matched, ok := matchingBookedSlot(schedule, court, start, end, kommun); ok {
		return matched, true
	}

	return s.adoptByCustomer(ctx, schedule, court, start, end)
}

// adoptByCustomer adopterar ett block som ligger på personalens kund.
//
// Personalens "ströbokningar" kan sträcka sig utanför kommunens tid (t.ex.
// en blockerad halvtimme efter). Ligger bokningen på personalens kund är det
// ändå kommunens bokning, och då adopteras bara kommunens halvtimmar.
func (s *Syncer) adoptByCustomer(ctx context.Context, schedule *matchi.Schedule, court string, start, end time.Time) (matchi.Slot, bool) {
	if s.config.StaffCustomerID <= 0 {
		return matchi.Slot{}, false
	}

	slots := make([]matchi.Slot, 0)
	for _, slot := range schedule.Slots {
		if slot.Free || !strings.EqualFold(slot.CourtName, court) {
			continue
		}
		if overlapsRange(slot.Start, slot.End, start, end) {
			slots = append(slots, slot)
		}
	}

	if len(slots) == 0 {
		return matchi.Slot{}, false
	}

	// Första och sista slotten måste tillhöra personalens kund.
	first, ok := s.bookingCustomer(ctx, slots[0].SlotID)
	if !ok || first != s.config.StaffCustomerID {
		return matchi.Slot{}, false
	}

	last, ok := s.bookingCustomer(ctx, slots[len(slots)-1].SlotID)
	if !ok || last != s.config.StaffCustomerID {
		return matchi.Slot{}, false
	}

	slotIDs := make([]string, 0, len(slots))
	bookingIDs := make([]string, 0, len(slots))
	for _, slot := range slots {
		slotIDs = append(slotIDs, slot.SlotID)
		if slot.BookingID != "" && (len(bookingIDs) == 0 || bookingIDs[len(bookingIDs)-1] != slot.BookingID) {
			bookingIDs = append(bookingIDs, slot.BookingID)
		}
	}

	return matchi.Slot{
		CourtName: slots[0].CourtName,
		SlotID:    strings.Join(slotIDs, ","),
		BookingID: strings.Join(bookingIDs, ","),
		Title:     slots[0].Title,
		Start:     start,
		End:       end,
	}, true
}

// matchingBookedSlot hittar en sammanhängande bokning i MATCHi som täcker
// kommunens tid exakt.
//
// MATCHis schema delar upp tiden i halvtimmar, och personalens manuella
// "ströbokningar" kan ligga som en egen bokning per halvtimme. Därför byggs
// sammanhängande följder av bokade slotter ihop, och en sådan följd måste
// börja och sluta exakt på kommunens tider - annars vore det en medlems
// bokning som bara delvis överlappar.
func matchingBookedSlot(schedule *matchi.Schedule, court string, start, end time.Time, kommun []timeRange) (matchi.Slot, bool) {
	if schedule == nil {
		return matchi.Slot{}, false
	}

	slots := make([]matchi.Slot, 0, len(schedule.Slots))
	for _, slot := range schedule.Slots {
		if slot.Free || !strings.EqualFold(slot.CourtName, court) {
			continue
		}
		slots = append(slots, slot)
	}

	if len(slots) == 0 {
		return matchi.Slot{}, false
	}

	// Sortera på starttid.
	for i := 1; i < len(slots); i++ {
		for j := i; j > 0 && slots[j].Start.Before(slots[j-1].Start); j-- {
			slots[j], slots[j-1] = slots[j-1], slots[j]
		}
	}

	// Gå igenom sammanhängande följder och leta efter det block som täcker
	// kommunens tid.
	var run []matchi.Slot = []matchi.Slot{slots[0]}

	flush := func() (matchi.Slot, bool) {
		first, last := run[0], run[len(run)-1]

		// Blocket måste täcka kommunens tid ...
		if first.Start.After(start) || last.End.Before(end) {
			return matchi.Slot{}, false
		}

		// ... och ligga helt inom kommunens bokade tid. Då är det kommunens
		// eget block, även om kommunen delat upp det i flera bokningar.
		if !insideRanges(kommun, first.Start, last.End) {
			return matchi.Slot{}, false
		}

		slotIDs := make([]string, 0, len(run))
		bookingIDs := make([]string, 0, len(run))

		for _, slot := range run {
			// Bara de halvtimmar som hör till den här kommunbokningen.
			if !overlapsRange(slot.Start, slot.End, start, end) {
				continue
			}
			slotIDs = append(slotIDs, slot.SlotID)
			if slot.BookingID != "" && (len(bookingIDs) == 0 || bookingIDs[len(bookingIDs)-1] != slot.BookingID) {
				bookingIDs = append(bookingIDs, slot.BookingID)
			}
		}

		if len(slotIDs) == 0 {
			return matchi.Slot{}, false
		}

		return matchi.Slot{
			CourtName: first.CourtName,
			SlotID:    strings.Join(slotIDs, ","),
			BookingID: strings.Join(bookingIDs, ","),
			Title:     first.Title,
			Start:     start,
			End:       end,
		}, true
	}

	for i := 1; i < len(slots); i++ {
		if slots[i].Start.Equal(run[len(run)-1].End) {
			run = append(run, slots[i])
			continue
		}

		if matched, ok := flush(); ok {
			return matched, true
		}

		run = []matchi.Slot{slots[i]}
	}

	if matched, ok := flush(); ok {
		return matched, true
	}

	return matchi.Slot{}, false
}

// saveConflict sparar en bokning som inte kunde speglas i MATCHi för att tiden
// redan är bokad av någon annan.
//
// Ingenting avbokas här - konflikten väntar på att en anställd godkänner en
// lösning.
func (s *Syncer) saveConflict(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping, start, end time.Time, courtNames []string, taken *matchi.ErrSlotTaken, report *Report) (*store.Conflict, bool) {
	report.Conflicts++

	if s.config.DryRun {
		return nil, false
	}

	memberStart, memberEnd, bookingID, slotIDs, title := memberRange(taken.Slots)

	recommendation := Recommend(recommendInput{
		Schedule:     taken.Schedule,
		DesiredCourt: court.MatchiCourtName,
		DesiredStart: start,
		DesiredEnd:   end,
		MemberStart:  memberStart,
		MemberEnd:    memberEnd,
		OtherCourts:  courtNames,
	})

	conflict, created, err := s.store.UpsertConflict(ctx, store.Conflict{
		KommunAppointmentID: appointment.ID,
		KommunResourceID:    court.KommunResourceID,
		MatchiCourtID:       court.MatchiCourtID,
		MatchiCourtName:     court.MatchiCourtName,
		DesiredStart:        start,
		DesiredEnd:          end,
		MemberBookingID:     bookingID,
		MemberSlotIDs:       slotIDs,
		MemberStart:         memberStart,
		MemberEnd:           memberEnd,
		MemberTitle:         title,
		Recommendation:      recommendation,
	})
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte spara konflikt för bokning %d: %v", appointment.ID, err))
		return nil, false
	}

	// Medlemmens kund-id behövs för att kunna boka om åt medlemmen. Det läses
	// ur MATCHis eget bokningsformulär och sparas på konflikten.
	if created && conflict.MemberCustomerID == 0 && len(slotIDs) > 0 {
		s.saveMemberDetails(ctx, &conflict, slotIDs[0])
	}

	if err := s.store.UpsertBooking(ctx, store.Booking{
		KommunAppointmentID: appointment.ID,
		KommunResourceID:    court.KommunResourceID,
		MatchiCourtID:       court.MatchiCourtID,
		StartTime:           start,
		EndTime:             end,
		Status:              StatusConflict,
		LastError:           describeConflict(taken),
	}); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte spara konflikt för bokning %d: %v", appointment.ID, err))
	}

	if created {
		s.logChange(ctx, store.Change{
			Action:              store.ActionConflictOpened,
			KommunAppointmentID: appointment.ID,
			MatchiCourtID:       court.MatchiCourtID,
			MatchiBookingID:     bookingID,
			MatchiSlotID:        encodeIDs(slotIDs),
			After:               jsonOf(map[string]any{"start": start, "end": end, "court": court.MatchiCourtName}),
			Detail:              describeConflict(taken),
		})

	}

	return &conflict, created
}

// saveMemberDetails läser medlemmens kund-id och bokningstyp ur MATCHi.
//
// Det är "best effort": går det inte att läsa sparas konflikten ändå, och då
// får personalen boka om medlemmen manuellt.
func (s *Syncer) saveMemberDetails(ctx context.Context, conflict *store.Conflict, slotID string) {
	details, err := s.matchiClient.BookingDetails(ctx, slotID)
	if err != nil || details == nil || details.CustomerID == 0 {
		return
	}

	conflict.MemberCustomerID = details.CustomerID
	conflict.MemberType = details.Type

	if _, _, err := s.store.UpsertConflict(ctx, *conflict); err != nil {
		log.Printf("sync: kunde inte spara medlemmens kund-id för konflikt %d: %v", conflict.ID, err)
	}
}

// retryNotifications skickar om notiser som misslyckades i en tidigare
// körning.
func (s *Syncer) retryNotifications(ctx context.Context, report *Report) {
	if s.config.Notifier == nil || s.config.DryRun {
		return
	}

	conflicts, err := s.store.ListUnnotifiedConflicts(ctx)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte läsa ej meddelade konflikter: %v", err))
		return
	}

	if len(conflicts) == 0 {
		return
	}

	s.notify(ctx, conflicts, report)
}

// notify skickar ett sammandrag och markerar konflikterna som meddelade.
func (s *Syncer) notify(ctx context.Context, conflicts []store.Conflict, report *Report) {
	if s.config.Notifier == nil {
		return
	}

	if err := s.config.Notifier.Digest(ctx, conflicts); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte meddela personalen: %v", err))
		return
	}

	for _, conflict := range conflicts {
		if err := s.store.MarkConflictNotified(ctx, conflict.ID); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("kunde inte markera konflikt %d som meddelad: %v", conflict.ID, err))
		}
	}
}

// resolveOpenConflict markerar en väntande konflikt som löst när bokningen
// gick att spegla i MATCHi (t.ex. för att medlemmen avbokade själv).
func (s *Syncer) resolveOpenConflict(ctx context.Context, appointment actorsmartbook.Appointment, court store.CourtMapping) {
	conflict, err := s.store.FindConflict(ctx, appointment.ID, court.MatchiCourtID)
	if err != nil || conflict == nil || conflict.Status != store.ConflictProposed {
		return
	}

	conflict.Status = store.ConflictResolved
	if err := s.store.UpdateConflict(ctx, *conflict); err != nil {
		log.Printf("sync: kunde inte stänga konflikt %d: %v", conflict.ID, err)
		return
	}

	s.logChange(ctx, store.Change{
		Action:              store.ActionConflictResolved,
		KommunAppointmentID: appointment.ID,
		MatchiCourtID:       court.MatchiCourtID,
		Detail:              "kommunens bokning finns nu i MATCHi",
	})
}

// memberRange sammanfattar de slotter som en medlemsbokning täcker.
func memberRange(slots []matchi.Slot) (start, end time.Time, bookingID string, slotIDs []string, title string) {
	seen := map[string]bool{}

	for _, slot := range slots {
		if slot.BookingID != "" {
			bookingID = slot.BookingID
		}
		if title == "" {
			title = slot.Title
		}
		if !seen[slot.SlotID] {
			seen[slot.SlotID] = true
			slotIDs = append(slotIDs, slot.SlotID)
		}

		if start.IsZero() || slot.Start.Before(start) {
			start = slot.Start
		}
		if end.IsZero() || slot.End.After(end) {
			end = slot.End
		}
	}

	return start, end, bookingID, slotIDs, title
}

// mappingCourtNames returnerar banorna som är kopplade till kommunresurser.
func mappingCourtNames(mappings []store.CourtMapping) []string {
	names := make([]string, 0, len(mappings))
	seen := map[string]bool{}

	for _, mapping := range mappings {
		if seen[mapping.MatchiCourtName] {
			continue
		}
		seen[mapping.MatchiCourtName] = true
		names = append(names, mapping.MatchiCourtName)
	}

	return names
}

// describeConflict sammanfattar vilka bokningar i MATCHi som ligger i vägen.
//
// En bokning som spänner över flera halvtimmar ligger i flera slotter, så
// slotterna grupperas per boknings-id innan de beskrivs.
func describeConflict(taken *matchi.ErrSlotTaken) string {
	type conflict struct {
		start time.Time
		end   time.Time
		title string
	}

	order := []string{}
	conflicts := map[string]*conflict{}

	for _, slot := range taken.Slots {
		key := slot.BookingID
		if key == "" {
			key = slot.SlotID
		}

		existing, ok := conflicts[key]
		if !ok {
			conflicts[key] = &conflict{start: slot.Start, end: slot.End, title: slot.Title}
			order = append(order, key)
			continue
		}

		if slot.Start.Before(existing.start) {
			existing.start = slot.Start
		}
		if slot.End.After(existing.end) {
			existing.end = slot.End
		}
	}

	parts := make([]string, 0, len(order))
	for _, key := range order {
		conflict := conflicts[key]
		label := fmt.Sprintf("%s-%s", conflict.start.Format("15:04"), conflict.end.Format("15:04"))
		if conflict.title != "" {
			label += " " + conflict.title
		}
		if key != "" {
			label += " (bokning " + key + ")"
		}
		parts = append(parts, label)
	}

	return fmt.Sprintf("tiden är bokad i MATCHi på %s: %s", taken.CourtName, strings.Join(parts, ", "))
}

// bookedSlots returnerar de bokade slotterna på en bana.
func bookedSlots(schedule *matchi.Schedule, court string) []matchi.Slot {
	var booked []matchi.Slot

	for _, slot := range schedule.Slots {
		if !strings.EqualFold(slot.CourtName, court) {
			continue
		}
		if slot.Free {
			continue
		}
		booked = append(booked, slot)
	}

	return booked
}

// orphanGracePeriod är hur länge en bokning måste saknas i kommunens svar
// innan den avbokas i MATCHi. Skyddar mot ett tillfälligt API-glapp.
const orphanGracePeriod = 30 * time.Minute

// handleOrphans rapporterar bokningar i databasen som inte längre finns i
// det kommunala systemet, och avbokar dem om det är aktiverat.
//
// En bokning avbokas först när den saknats i minst orphanGracePeriod - vid
// första observationen sparas bara tidpunkten.
func (s *Syncer) handleOrphans(ctx context.Context, seen map[int64]bool, from, to time.Time, report *Report) {
	bookings, err := s.store.ListBookingsInRange(ctx, from, to)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte läsa befintliga bokningar: %v", err))
		return
	}

	for _, booking := range bookings {
		// Manuellt avbokade bokningar lämnas orörda, även om kommunbokningen
		// skulle försvinna.
		if booking.Status == StatusManuallyCancelled {
			continue
		}

		if seen[booking.KommunAppointmentID] {
			if booking.OrphanSince != nil {
				if err := s.store.ClearBookingOrphanSince(ctx, booking.KommunAppointmentID, booking.MatchiCourtID); err != nil {
					report.Errors = append(report.Errors, fmt.Sprintf("kunde inte nollställa orphan_since: %v", err))
				}
			}

			continue
		}

		report.Orphans++

		if !s.config.RemoveOrphans || s.config.DryRun {
			continue
		}

		if booking.OrphanSince == nil {
			// Första gången den saknas: starta karensen.
			if err := s.store.SetBookingOrphanSince(ctx, booking.KommunAppointmentID, booking.MatchiCourtID, time.Now()); err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("kunde inte markera orphan: %v", err))
			}

			continue
		}

		if time.Since(*booking.OrphanSince) < orphanGracePeriod {
			continue
		}

		if booking.MatchiSlotID != "" {
			if err := s.matchiClient.Cancel(ctx, strings.Split(booking.MatchiSlotID, ","), false); err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("kunde inte avboka %s: %v", booking.MatchiSlotID, err))
				continue
			}
		}

		s.logChange(ctx, store.Change{
			Action:              store.ActionOrphanCancelled,
			KommunAppointmentID: booking.KommunAppointmentID,
			MatchiCourtID:       booking.MatchiCourtID,
			MatchiBookingID:     booking.MatchiBookingID,
			MatchiSlotID:        booking.MatchiSlotID,
			Detail:              "bokningen finns inte längre i kommunens system och avbokades",
		})

		if err := s.store.DeleteBooking(ctx, booking.KommunAppointmentID, booking.MatchiCourtID); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("kunde inte ta bort bokning %d: %v", booking.KommunAppointmentID, err))
		}
	}
}

// closeStaleConflicts stänger konflikter vars kommunbokning har försvunnit
// eller flyttats bort från den mappade banan.
//
// Bara konflikter inom den synkade perioden rörs - äldre ärenden lämnas till
// personalen.
func (s *Syncer) closeStaleConflicts(ctx context.Context, seen map[int64]bool, from, to time.Time, report *Report) {
	conflicts, err := s.store.ListConflicts(ctx, store.ConflictProposed)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("kunde inte läsa konflikter: %v", err))
		return
	}

	for _, conflict := range conflicts {
		if conflict.DesiredStart.Before(from) || !conflict.DesiredStart.Before(to) {
			continue
		}
		if seen[conflict.KommunAppointmentID] {
			continue
		}

		conflict.Status = store.ConflictResolved
		if err := s.store.UpdateConflict(ctx, conflict); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("kunde inte stänga konflikt %d: %v", conflict.ID, err))
			continue
		}

		report.ResolvedConflicts++
	}
}

// commentFor bygger en kommentar till bokningen i MATCHi.
//
// Kommunens beskrivning ser ut som "Ulno AB/Prolympia - Skolidrott", där
// första delen är den bokande organisationen. Kommentaren kortas till
// "Synk: <organisation>".
func commentFor(appointment actorsmartbook.Appointment) string {
	organization := organizationFromDescription(appointment.Description)
	if organization == "" {
		organization = strings.TrimSpace(appointment.Location)
	}

	if organization == "" {
		return "Synk"
	}

	return "Synk: " + organization
}

// descriptionPartSeparator skiljer organisationen från aktiviteten i
// kommunens beskrivning.
var descriptionPartSeparator = regexp.MustCompile(`\s+-\s+`)

// organizationFromDescription plockar ut organisationen ur beskrivningen.
func organizationFromDescription(description string) string {
	cleaned := strings.Join(strings.Fields(description), " ")
	if cleaned == "" {
		return ""
	}

	return strings.TrimSpace(descriptionPartSeparator.Split(cleaned, 2)[0])
}

// organizationFilter filtrerar bokningar på organisation.
type organizationFilter struct {
	pattern *regexp.Regexp
}

// compileFilter bygger ett filter av ett reguljärt uttryck.
func compileFilter(expression string) (*organizationFilter, error) {
	if strings.TrimSpace(expression) == "" {
		return &organizationFilter{}, nil
	}

	pattern, err := regexp.Compile(expression)
	if err != nil {
		return nil, fmt.Errorf("sync: ogiltigt organisationsfilter: %w", err)
	}

	return &organizationFilter{pattern: pattern}, nil
}

// Matches avgör om en bokning ska synkroniseras.
func (f *organizationFilter) Matches(appointment actorsmartbook.Appointment) bool {
	if f.pattern == nil {
		return true
	}

	haystack := strings.Join([]string{appointment.Description, appointment.Subject, appointment.Location}, " ")

	return f.pattern.MatchString(haystack)
}
