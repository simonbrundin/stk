package matchi

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// BookingDetails är uppgifterna om en befintlig bokning i MATCHi.
//
// Uppgifterna läses ur MATCHis eget bokningsformulär för bokningen. De behövs
// för att kunna boka om åt en medlem: MATCHi kräver kundens id och bokningens
// typ när en ny bokning skapas.
type BookingDetails struct {
	// BookingID är MATCHis numeriska boknings-id.
	BookingID string

	// CustomerID är kundens id i MATCHi. Noll när det inte gick att läsa.
	CustomerID int64

	// Type är bokningstypen, t.ex. DEFAULT eller SUBSCRIPTION.
	Type string

	// SlotID är slotten som bokningen ligger i.
	SlotID string

	// Comment är bokningens kommentar i MATCHi.
	Comment string
}

// BookingDetails läser uppgifterna om bokningen som ligger i en slot.
func (c *Client) BookingDetails(ctx context.Context, slotID string) (*BookingDetails, error) {
	if slotID == "" {
		return nil, fmt.Errorf("matchi: slot-id krävs")
	}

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

	details := &BookingDetails{
		BookingID: strings.TrimSpace(fields.Get("id")),
		Type:      strings.TrimSpace(fields.Get("type")),
		SlotID:    strings.TrimSpace(fields.Get("slotId")),
		Comment:   strings.TrimSpace(fields.Get("comments")),
	}

	if value := strings.TrimSpace(fields.Get("customerId")); value != "" {
		customerID, err := strconv.ParseInt(value, 10, 64)
		if err == nil {
			details.CustomerID = customerID
		}
	}

	if details.SlotID == "" {
		details.SlotID = slotID
	}

	return details, nil
}
