// Package notify meddelar personalen om konflikter.
package notify

import (
	"context"
	"fmt"
	"strings"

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
