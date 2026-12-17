// Package notify meddelar personalen om konflikter.
package notify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/simonbrundin/stk/internal/mailer"
	"github.com/simonbrundin/stk/internal/store"
)

// maxRows är hur många konflikter mejlet listar innan det sammanfattar.
const maxRows = 25

// EmailNotifier mejlar personalen ett sammandrag av nya konflikter.
type EmailNotifier struct {
	Mailer *mailer.Mailer

	// BaseURL är adressen till appen, så att mejlet kan länka till kön.
	BaseURL string
}

// BookingCancellation beskriver en kommunbokning som avbokats manuellt via
// stk, eller som återbokats efter att den saknats i MATCHi.
type BookingCancellation struct {
	AppointmentID int64
	CourtName     string
	Start         time.Time
	End           time.Time
	Description   string
	Actor         string
}

// localTime visar tiden i anläggningens tidszon.
func localTime(value time.Time) time.Time {
	loc, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		return value
	}

	return value.In(loc)
}

// formatTimeRange formaterar ett tidsintervall på svenska.
func formatTimeRange(start, end time.Time) string {
	start = localTime(start)
	end = localTime(end)

	return fmt.Sprintf("%s %s-%s", start.Format("2 jan 2006"), start.Format("15:04"), end.Format("15:04"))
}

// bookingLines skriver ut bokningens uppgifter i mejlets brödtext.
func bookingLines(body *strings.Builder, notice BookingCancellation) {
	fmt.Fprintf(body, "Kommunbokning: #%d\n", notice.AppointmentID)
	fmt.Fprintf(body, "Bana: %s\n", notice.CourtName)
	fmt.Fprintf(body, "Tid: %s\n", formatTimeRange(notice.Start, notice.End))

	if notice.Description != "" {
		fmt.Fprintf(body, "Beskrivning: %s\n", notice.Description)
	}
}

// bookingsLink lägger till en länk till bokningsvyn.
func (n *EmailNotifier) bookingsLink(body *strings.Builder, start time.Time) {
	if n.BaseURL == "" {
		return
	}

	fmt.Fprintf(body, "\nÖppna bokningsvyn: %s/bookings?date=%s\n",
		strings.TrimRight(n.BaseURL, "/"), localTime(start).Format("2006-01-02"))
}

// BookingCancelled skickar ett mejl när en kommunbokning avbokats manuellt
// via stk. Bokningen synkas inte tillbaka.
func (n *EmailNotifier) BookingCancelled(ctx context.Context, notice BookingCancellation) error {
	if n == nil || n.Mailer == nil || !n.Mailer.Enabled() {
		return nil
	}

	subject := fmt.Sprintf("Manuellt avbokad kommunbokning: %s, %s",
		formatTimeRange(notice.Start, notice.End), notice.CourtName)

	var body strings.Builder
	body.WriteString("En kommunbokning har avbokats manuellt via stk.\n")
	body.WriteString("Bokningen synkas inte tillbaka.\n\n")
	bookingLines(&body, notice)

	if notice.Actor != "" {
		fmt.Fprintf(&body, "Avbokad av: %s\n", notice.Actor)
	}

	n.bookingsLink(&body, notice.Start)

	return n.Mailer.Send(ctx, subject, body.String())
}

// BookingRestored skickar ett mejl när den dagliga avstämningen upptäcker att
// en kommunbokning saknas i MATCHi och bokar tillbaka den.
func (n *EmailNotifier) BookingRestored(ctx context.Context, notice BookingCancellation) error {
	if n == nil || n.Mailer == nil || !n.Mailer.Enabled() {
		return nil
	}

	subject := fmt.Sprintf("Kommunbokning saknades i MATCHi – återbokad: %s, %s",
		formatTimeRange(notice.Start, notice.End), notice.CourtName)

	var body strings.Builder
	body.WriteString("Den dagliga avstämningen hittade inte kommunbokningen i MATCHi.\n")
	body.WriteString("Bokningen har bokats tillbaka automatiskt.\n\n")
	bookingLines(&body, notice)
	body.WriteString("\nAvboka kommunbokningar via stk.simonbrundin.com i stället, så att de inte bokas tillbaka.\n")

	n.bookingsLink(&body, notice.Start)

	return n.Mailer.Send(ctx, subject, body.String())
}

// Digest skickar ett mejl med alla konflikter från en körning.
func (n *EmailNotifier) Digest(ctx context.Context, conflicts []store.Conflict) error {
	if n.Mailer == nil || !n.Mailer.Enabled() {
		return nil
	}

	if len(conflicts) == 0 {
		return nil
	}

	subject := fmt.Sprintf("%d nya konflikter i MATCHi", len(conflicts))
	if len(conflicts) == 1 {
		subject = fmt.Sprintf("Konflikt: kommunbokning %s %s - %s",
			conflicts[0].DesiredStart.Format("2 jan"),
			conflicts[0].DesiredStart.Format("15:04"),
			conflicts[0].MatchiCourtName)
	}

	var body strings.Builder

	body.WriteString(fmt.Sprintf("%d kommunbokningar krockar med MATCHi.\n\n", len(conflicts)))
	body.WriteString("Kommunen har förtur, men medlemmen får bara flyttas efter att\n")
	body.WriteString("en anställd godkänt förslaget. Medlemmen kontaktas manuellt.\n\n")

	for i, conflict := range conflicts {
		if i == maxRows {
			body.WriteString(fmt.Sprintf("… och %d fler.\n", len(conflicts)-maxRows))
			break
		}

		body.WriteString(fmt.Sprintf("- %s %s-%s, %s\n",
			conflict.DesiredStart.Format("2 jan"),
			conflict.DesiredStart.Format("15:04"),
			conflict.DesiredEnd.Format("15:04"),
			conflict.MatchiCourtName))

		if conflict.MemberTitle != "" {
			body.WriteString(fmt.Sprintf("  upptagen av: %s\n", conflict.MemberTitle))
		}
		if conflict.Recommendation.Summary != "" {
			body.WriteString(fmt.Sprintf("  förslag: %s\n", conflict.Recommendation.Summary))
		}
	}

	if n.BaseURL != "" {
		body.WriteString("\nGodkänn eller avvisa: " + strings.TrimRight(n.BaseURL, "/") + "/konflikter\n")
	}

	return n.Mailer.Send(ctx, subject, body.String())
}
