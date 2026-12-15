package matchi

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// bookingFormFields läser MATCHis uppdateringsformulär för en bokning.
func (c *Client) bookingFormFields(ctx context.Context, slotID string) (url.Values, error) {
	if err := c.ensureLogin(ctx); err != nil {
		return nil, err
	}

	path := "/facility/booking/bookingForm/s" + slotID
	query := url.Values{
		"slotId":    {slotID},
		"returnUrl": {c.baseURL + "/facility/booking/list"},
	}

	_, body, err := c.get(ctx, path, query)
	if err != nil {
		return nil, err
	}

	if message := errorMessage(body); message != "" {
		return nil, fmt.Errorf("matchi: kunde inte läsa bokningen: %s", message)
	}

	fields, err := parseFormFields(body)
	if err != nil {
		return nil, err
	}

	// Checkboxen fångas inte av parseFormFields; markera om den är ikryssad.
	if strings.Contains(body, `name="showComment" checked`) {
		fields.Set("showComment", "true")
	} else if _, ok := fields["showComment"]; !ok {
		fields.Set("showComment", "false")
	}

	return fields, nil
}

// SetShowComment slår på eller av "Visa kommentar som bokningsinformation".
func (c *Client) SetShowComment(ctx context.Context, slotID string, show bool) error {
	fields, err := c.bookingFormFields(ctx, slotID)
	if err != nil {
		return err
	}

	if fields.Get("showComment") == fmt.Sprintf("%t", show) {
		return nil
	}

	if show {
		fields.Set("showComment", "true")
	} else {
		fields.Del("showComment")
	}

	_, body, err := c.postForm(ctx, "/facility/booking/book", fields)
	if err != nil {
		return err
	}

	if message := errorMessage(body); message != "" {
		return fmt.Errorf("matchi: kunde inte uppdatera bokningen: %s", message)
	}

	return nil
}

// EnsureBookingFlags ser till att en bokning har rätt kund och att
// "Visa kommentar som bokningsinformation" är påslaget.
//
// Returnerar true om något ändrades.
func (c *Client) EnsureBookingFlags(ctx context.Context, slotID string, customerID int64, showComment bool) (bool, error) {
	fields, err := c.bookingFormFields(ctx, slotID)
	if err != nil {
		return false, err
	}

	changed := false

	if showComment && fields.Get("showComment") != "true" {
		fields.Set("showComment", "true")
		changed = true
	}

	if customerID > 0 && fields.Get("customerId") != formatInt(customerID) {
		fields.Set("customerId", formatInt(customerID))
		changed = true
	}

	if !changed {
		return false, nil
	}

	_, body, err := c.postForm(ctx, "/facility/booking/book", fields)
	if err != nil {
		return false, err
	}

	if message := errorMessage(body); message != "" {
		return false, fmt.Errorf("matchi: kunde inte uppdatera bokningen: %s", message)
	}

	return true, nil
}
