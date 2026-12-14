package matchi

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// MATCHis val för refundOption i avbokningsformuläret.
const (
	// RefundFull ger medlemmen hela beloppet tillbaka.
	RefundFull = "FULL_REFUND"

	// RefundCustomerPaysFee ger hela beloppet tillbaka, men kunden betalar
	// serviceavgiften.
	RefundCustomerPaysFee = "CUSTOMER_PAYS_FEE"

	// RefundNone avbokar utan återbetalning.
	RefundNone = "NO_REFUND"
)

// refundOption översätter en begäran till MATCHis värde.
func refundOption(refund bool) string {
	if refund {
		return RefundFull
	}

	return RefundNone
}

// Cancel avbokar en eller flera bokningar i MATCHi.
//
// slotIDs är slot-id:n för de bokningar som ska avbokas. refund avgör om
// medlemmen får tillbaka betalningen - MATCHi erbjuder FULL_REFUND,
// CUSTOMER_PAYS_FEE och NO_REFUND, och här används full återbetalning när
// refund är satt.
//
// Ingen notis skickas till kunden - medlemmen kontaktas manuellt.
func (c *Client) Cancel(ctx context.Context, slotIDs []string, refund bool) error {
	if len(slotIDs) == 0 {
		return nil
	}

	if err := c.ensureLogin(ctx); err != nil {
		return err
	}

	returnURL := c.baseURL + "/facility/booking/list"

	// Steg 1: Hämta avbokningsformuläret.
	form := url.Values{
		"cancelSlotsData": {strings.Join(slotIDs, ",")},
		"returnUrl":       {returnURL},
	}

	_, body, err := c.postForm(ctx, "/facility/booking/cancelForm", form)
	if err != nil {
		return err
	}

	if message := errorMessage(body); message != "" {
		return fmt.Errorf("matchi: avbokningen misslyckades: %s", message)
	}

	fields, err := parseFormFields(body)
	if err != nil {
		return err
	}

	fields.Set("cancelSlotsData", strings.Join(slotIDs, ","))
	fields.Set("returnUrl", returnURL)
	fields.Set("refundOption", refundOption(refund))
	fields.Set("sendNotification", "false")

	// Steg 2: Skicka avbokningen.
	_, cancelBody, err := c.postForm(ctx, "/facility/booking/cancel", fields)
	if err != nil {
		return err
	}

	if message := errorMessage(cancelBody); message != "" {
		return fmt.Errorf("matchi: avbokningen misslyckades: %s", message)
	}

	return nil
}
