package tui

import (
	"errors"

	"github.com/lesomnus/cxz/api"
)

// errDeliveryUnknown is shown as it is, in the web client's words
// (ts/src/shared/api/delivery.ts).
var errDeliveryUnknown = errors.New("Delivery to the agent could not be confirmed. Inspect the conversation before sending it again.")

// unconfirmed makes an error of a receipt that does not say the agent has the
// command: the supervisor recorded it, and then writing to the agent failed.
// Whether to send it again is the person's call.
func unconfirmed(r *api.Receipt, err error) error {
	if err == nil && r.GetStatus() == "delivery_unknown" {
		return errDeliveryUnknown
	}
	return err
}
