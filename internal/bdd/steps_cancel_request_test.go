package bdd_test

// Step vocabulary of the cancel handshake (ADR 0017): order-sourcing asks
// before cancelling a vendor-released group, and this context answers with
// PurchaseOrderCancelled or PurchaseOrderCancelRefused.

import (
	"context"
	"fmt"
	"net/http"

	"github.com/cucumber/godog"
)

const typeCancelRequested = "com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentCancelRequested"

func cancelRequestData(asg string) string {
	return fmt.Sprintf(`{"assignmentId":%q,"releaseNo":1,"orderId":"ord-%s","groupNo":1,"reason":"CUSTOMER_REQUEST"}`, asg, asg)
}

func registerCancelRequest(sc *godog.ScenarioContext, w *world) {
	sc.Step(`^order-sourcing requests the cancel of release 1 of assignment "([^"]*)"$`, func(asg string) error {
		return w.feed(w.sourced, typeCancelRequested, asg, cancelRequestData(asg))
	})
	sc.Step(`^order-sourcing delivers the cancel request of release 1 of assignment "([^"]*)" twice$`, func(asg string) error {
		msg := cloudEvent(w.eventID(), typeCancelRequested, asg, cancelRequestData(asg))
		for range 2 {
			if err := w.sourced.HandleMessage(context.Background(), msg); err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^vendor "([^"]*)" submits "(ACCEPT|REJECT)" for the purchase order of "([^"]*)"$`, func(vendor, decision, asg string) error {
		reason := ""
		if decision == "REJECT" {
			reason = `,"reasonCode":"OUT_OF_STOCK"`
		}
		body := fmt.Sprintf(`{"vendorId":%q,"poNumber":"{po:%s}","decision":%q%s,"lines":[{"lineNo":1,"quantity":2},{"lineNo":2,"quantity":1}]}`, vendor, asg, decision, reason)
		if err := w.write(http.MethodPost, "/vendor/acknowledgements", body); err != nil || w.status != http.StatusAccepted {
			return fmt.Errorf("acknowledge: %w %d %s", err, w.status, w.body)
		}
		return nil
	})
}
