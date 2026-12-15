package matchi

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// UpdateBookingComment ändrar kommentaren på en befintlig bokning.
//
// MATCHis bokningsformulär för en bokning är ett uppdateringsformulär: alla
// dolda fält (boknings-id, version, kund, typ) skickas tillbaka orörda och
// bara kommentaren byts. Kunden ligger därför kvar på bokningen.
func (c *Client) UpdateBookingComment(ctx context.Context, slotID, comment string) error {
	if slotID == "" {
		return fmt.Errorf("matchi: slot-id krävs")
	}

	if err := c.ensureLogin(ctx); err != nil {
		return err
	}

	path := "/facility/booking/bookingForm/s" + slotID
	query := url.Values{
		"slotId":    {slotID},
		"returnUrl": {c.baseURL + "/facility/booking/list"},
	}

	_, body, err := c.get(ctx, path, query)
	if err != nil {
		return err
	}

	if message := errorMessage(body); message != "" {
		return fmt.Errorf("matchi: kunde inte läsa bokningen: %s", message)
	}

	fields, err := parseFormFields(body)
	if err != nil {
		return err
	}

	if strings.TrimSpace(fields.Get("id")) == "" {
		return fmt.Errorf("matchi: formuläret är inte en befintlig bokning")
	}

	fields.Set("comments", comment)
	// Checkboxar fångas inte av parseFormFields, så flaggan sätts uttryckligen.
	fields.Set("showComment", "true")

	_, updateBody, err := c.postForm(ctx, "/facility/booking/book", fields)
	if err != nil {
		return err
	}

	if message := errorMessage(updateBody); message != "" {
		return fmt.Errorf("matchi: kunde inte uppdatera bokningen: %s", message)
	}

	return nil
}
