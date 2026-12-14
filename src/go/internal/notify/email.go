// Package notify meddelar personalen om konflikter.
package notify

import (
	"context"
	"fmt"
	"strings"

	"github.com/simonbrundin/stk/internal/mailer"
	"github.com/simonbrundin/stk/internal/store"
)

// EmailNotifier mejlar personalen när en konflikt har upptäckts.
type EmailNotifier struct {
	Mailer *mailer.Mailer

	// BaseURL är adressen till appen, så att mejlet kan länka till kön.
	BaseURL string
}

// ConflictCreated skickar ett mejl om en ny konflikt.
func (n *EmailNotifier) ConflictCreated(ctx context.Context, conflict store.Conflict) error {
	if n.Mailer == nil || !n.Mailer.Enabled() {
		return nil
	}

	rec := conflict.Recommendation

	subject := fmt.Sprintf("Konflikt: kommunbokning %s %s - %s",
		conflict.DesiredStart.Format("2 jan"),
		conflict.DesiredStart.Format("15:04"),
		conflict.MatchiCourtName)

	var body strings.Builder

	body.WriteString("En kommunbokning krockar med en medlems bokning i MATCHi.\n\n")
	body.WriteString(fmt.Sprintf("Kommunens tid:  %s-%s (%s)\n",
		conflict.DesiredStart.Format("2006-01-02 15:04"),
		conflict.DesiredEnd.Format("15:04"),
		conflict.MatchiCourtName))
	body.WriteString(fmt.Sprintf("Medlemmens tid: %s-%s",
		conflict.MemberStart.Format("15:04"),
		conflict.MemberEnd.Format("15:04")))
	if conflict.MemberTitle != "" {
		body.WriteString(" - " + conflict.MemberTitle)
	}
	body.WriteString("\n\n")

	if rec.Summary != "" {
		body.WriteString("Förslag: " + rec.Summary + "\n\n")
	} else {
		body.WriteString("Förslag: inget förslag kunde räknas fram.\n\n")
	}

	body.WriteString("Kommunen har förtur, men medlemmen får bara flyttas efter att\n")
	body.WriteString("en anställd godkänt förslaget. Medlemmen kontaktas manuellt.\n")

	if n.BaseURL != "" {
		body.WriteString("\nGodkänn eller avvisa: " + strings.TrimRight(n.BaseURL, "/") + "/konflikter\n")
	}

	return n.Mailer.Send(ctx, subject, body.String())
}
