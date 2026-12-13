package kafka

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/claudioed/vendor-connectivity/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/vendor-connectivity/internal/application/outbox"
	"github.com/claudioed/vendor-connectivity/internal/domain/inbound"
	"github.com/claudioed/vendor-connectivity/internal/domain/purchaseorder"
	"github.com/claudioed/vendor-connectivity/internal/domain/returns"
	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
	"github.com/claudioed/vendor-connectivity/internal/domain/submission"
	"github.com/claudioed/vendor-connectivity/internal/domain/vendor"
)

// Topics this service publishes to (apis/asyncapi.yaml). Every event goes to
// the integration topic; the cancellation also goes to the analytics stream
// (ADR 0004, ADR 0017).
const (
	TopicEvents    = "retailnetwork.vendor-connectivity.events"
	TopicAnalytics = "retailnetwork.vendor-connectivity.analytics"
)

// schemaVersion is the dataschema version of every payload below.
const schemaVersion = 1

// Wire payloads (CloudEvents `data`, camelCase JSON as in the AsyncAPI).
// Optional fields are omitted when unset; timestamps are RFC 3339 UTC.

type vendorOnboardedData struct {
	VendorID         string `json:"vendorId"`
	Name             string `json:"name"`
	AckWindowMinutes int    `json:"ackWindowMinutes"`
}

type vendorSuspendedData struct {
	VendorID    string `json:"vendorId"`
	SuspendedAt string `json:"suspendedAt"`
	Reason      string `json:"reason,omitempty"`
}

type vendorReinstatedData struct {
	VendorID     string `json:"vendorId"`
	ReinstatedAt string `json:"reinstatedAt"`
}

type poLineData struct {
	LineNo    int    `json:"lineNo"`
	ListingID string `json:"listingId"`
	Quantity  int    `json:"quantity"`
	OwnerRef  string `json:"ownerRef,omitempty"` // omitted for operator-owned stock (ADR 0012)
}

type issuedData struct {
	PONumber       string       `json:"poNumber"`
	VendorID       string       `json:"vendorId"`
	NodeID         string       `json:"nodeId"`
	AssignmentID   string       `json:"assignmentId"`
	ReleaseNo      int          `json:"releaseNo"`
	RequiredShipBy string       `json:"requiredShipBy"`
	AckBy          string       `json:"ackBy"`
	Lines          []poLineData `json:"lines"`
}

type acceptedData struct {
	PONumber      string `json:"poNumber"`
	AssignmentID  string `json:"assignmentId"`
	ReleaseNo     int    `json:"releaseNo"`
	NodeID        string `json:"nodeId"`
	AcceptedAt    string `json:"acceptedAt"`
	TransactionID string `json:"transactionId"`
}

type rejectedData struct {
	PONumber     string `json:"poNumber"`
	AssignmentID string `json:"assignmentId"`
	ReleaseNo    int    `json:"releaseNo"`
	NodeID       string `json:"nodeId"`
	ReasonCode   string `json:"reasonCode"`
	RejectedAt   string `json:"rejectedAt"`
}

type expiredData struct {
	PONumber     string `json:"poNumber"`
	AssignmentID string `json:"assignmentId"`
	ReleaseNo    int    `json:"releaseNo"`
	NodeID       string `json:"nodeId"`
	AckBy        string `json:"ackBy"`
}

type cancelledData struct {
	PONumber     string `json:"poNumber"`
	AssignmentID string `json:"assignmentId"`
	ReleaseNo    int    `json:"releaseNo"`
	Reason       string `json:"reason"`
}

type cancelRefusedData struct {
	PONumber     string `json:"poNumber"`
	AssignmentID string `json:"assignmentId"`
	ReleaseNo    int    `json:"releaseNo"`
	State        string `json:"state"`
	ReasonCode   string `json:"reasonCode"`
}

type shipmentData struct {
	PONumber        string   `json:"poNumber"`
	AssignmentID    string   `json:"assignmentId"`
	NodeID          string   `json:"nodeId"`
	TrackingNumbers []string `json:"trackingNumbers"`
	ShippedAt       string   `json:"shippedAt"`
	RequiredShipBy  string   `json:"requiredShipBy"`
}

type processedData struct {
	TransactionID string `json:"transactionId"`
	VendorID      string `json:"vendorId"`
	Kind          string `json:"kind"`
	Status        string `json:"status"`
	ErrorCount    int    `json:"errorCount"`
}

type receiptItemData struct {
	GTIN      string `json:"gtin"`
	QtyEaches int    `json:"qtyEaches"`
}

type receiptCartonData struct {
	SSCC            string            `json:"sscc"`
	Status          string            `json:"status"`
	Items           []receiptItemData `json:"items"`
	ComplianceCodes []string          `json:"complianceCodes"`
}

type receiptSubmittedData struct {
	TransactionID string              `json:"transactionId"`
	VendorID      string              `json:"vendorId"`
	NodeID        string              `json:"nodeId"`
	ShipmentID    string              `json:"shipmentId"`
	ReceivedAt    string              `json:"receivedAt"`
	Cartons       []receiptCartonData `json:"cartons"`
}

func receiptPayload(e inbound.ReceiptSubmitted) receiptSubmittedData {
	cartons := make([]receiptCartonData, len(e.Cartons))
	for i, c := range e.Cartons {
		items := make([]receiptItemData, len(c.Items))
		for j, it := range c.Items {
			items[j] = receiptItemData{GTIN: it.GTIN, QtyEaches: it.QtyEaches}
		}
		codes := c.ComplianceCodes
		if codes == nil {
			codes = []string{}
		}
		cartons[i] = receiptCartonData{SSCC: c.SSCC, Status: string(c.Status), Items: items, ComplianceCodes: codes}
	}
	return receiptSubmittedData{TransactionID: e.TransactionID, VendorID: e.VendorID, NodeID: e.NodeID, ShipmentID: e.ShipmentID,
		ReceivedAt: ts(e.ReceivedAt), Cartons: cartons}
}

type outcomeLineData struct {
	CatalogItemID  string `json:"catalogItemId"`
	OwnerRef       string `json:"ownerRef,omitempty"`
	QtyRestockable int    `json:"qtyRestockable"`
	QtyUnsellable  int    `json:"qtyUnsellable"`
}

type outcomeSubmittedData struct {
	TransactionID   string            `json:"transactionId"`
	VendorID        string            `json:"vendorId"`
	AuthorizationID string            `json:"authorizationId"`
	NodeID          string            `json:"nodeId"`
	ReceivedAt      string            `json:"receivedAt"`
	Lines           []outcomeLineData `json:"lines"`
}

func outcomePayload(e returns.OutcomeSubmitted) outcomeSubmittedData {
	lines := make([]outcomeLineData, len(e.Lines))
	for i, l := range e.Lines {
		lines[i] = outcomeLineData{CatalogItemID: l.CatalogItemID, OwnerRef: l.OwnerRef, QtyRestockable: l.QtyRestockable, QtyUnsellable: l.QtyUnsellable}
	}
	return outcomeSubmittedData{TransactionID: e.TransactionID, VendorID: e.VendorID, AuthorizationID: e.AuthorizationID,
		NodeID: e.NodeID, ReceivedAt: ts(e.ReceivedAt), Lines: lines}
}

// Encoder implements outbox.Encoder: each domain event becomes one
// outbox.Message holding the CloudEvents bytes, the Kafka key (the aggregate
// root id) and the content-type header. The CloudEvents `id` is minted HERE,
// once, and persisted with the outbox row, so a relay retry republishes the
// same id.
type Encoder struct {
	// NewID mints a CloudEvents id; uuid.NewString when nil.
	NewID func() string
}

// NewEncoder returns an Encoder minting random UUID v4 ids.
func NewEncoder() *Encoder { return &Encoder{NewID: uuid.NewString} }

var _ outbox.Encoder = (*Encoder)(nil)

// Encode encodes events in order.
func (e *Encoder) Encode(events ...shared.Event) ([]outbox.Message, error) {
	newID := e.NewID
	if newID == nil {
		newID = uuid.NewString
	}
	out := make([]outbox.Message, 0, len(events))
	for _, ev := range events {
		data, err := payloadFor(ev)
		if err != nil {
			return nil, err
		}
		for _, r := range routesFor(ev) {
			msg, err := buildMessage(ev, newID(), r.topic, r.stream, data)
			if err != nil {
				return nil, err
			}
			out = append(out, msg)
		}
	}
	return out, nil
}

type route struct{ stream, topic string }

// routesFor is where an event goes: the integration topic, and for
// PurchaseOrderCancelled also the analytics topic (ADR 0004, ADR 0017). Each
// route is its own CloudEvent with its own id and dataschema.
func routesFor(ev shared.Event) []route {
	events := route{cloudevents.StreamEvents, TopicEvents}
	if _, both := ev.(purchaseorder.PurchaseOrderCancelled); both {
		return []route{events, {cloudevents.StreamAnalytics, TopicAnalytics}}
	}
	return []route{events}
}

func buildMessage(ev shared.Event, id, topic, stream string, data any) (outbox.Message, error) {
	subject := ev.SubjectID()
	value, err := cloudevents.New(cloudevents.Spec{
		ID: id, Entity: ev.Entity(), EventName: ev.EventName(), Subject: subject,
		Time: ev.OccurredAt(), Stream: stream, Version: schemaVersion, Data: data,
	})
	if err != nil {
		return outbox.Message{}, fmt.Errorf("encode %s: %w", ev.EventName(), err)
	}
	ct := cloudevents.ContentTypeHeader()
	return outbox.Message{
		EventID:    id,
		Topic:      topic,
		EventType:  cloudevents.Type(ev.Entity(), ev.EventName()),
		Subject:    subject,
		Key:        []byte(subject),
		DataSchema: cloudevents.DataSchema(stream, ev.EventName(), schemaVersion),
		Value:      value,
		Headers:    []outbox.Header{{Key: ct.Key, Value: string(ct.Value)}},
	}, nil
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func payloadFor(ev shared.Event) (any, error) {
	switch e := ev.(type) {
	case vendor.VendorOnboarded:
		return vendorOnboardedData{VendorID: string(e.VendorID), Name: e.Name, AckWindowMinutes: e.AckWindowMinutes}, nil
	case vendor.VendorSuspended:
		return vendorSuspendedData{VendorID: string(e.VendorID), SuspendedAt: ts(e.At), Reason: e.Reason}, nil
	case vendor.VendorReinstated:
		return vendorReinstatedData{VendorID: string(e.VendorID), ReinstatedAt: ts(e.At)}, nil
	case submission.SubmissionProcessed:
		return processedData{TransactionID: string(e.TransactionID), VendorID: e.VendorID, Kind: string(e.Kind), Status: string(e.Status), ErrorCount: e.ErrorCount}, nil
	case inbound.ReceiptSubmitted:
		return receiptPayload(e), nil
	case returns.OutcomeSubmitted:
		return outcomePayload(e), nil
	default:
		return purchaseOrderPayload(ev)
	}
}

func purchaseOrderPayload(ev shared.Event) (any, error) {
	switch e := ev.(type) {
	case purchaseorder.PurchaseOrderIssued:
		lines := make([]poLineData, len(e.Lines))
		for i, l := range e.Lines {
			lines[i] = poLineData{LineNo: l.LineNo, ListingID: l.ListingID, Quantity: l.Quantity, OwnerRef: l.OwnerRef}
		}
		return issuedData{PONumber: string(e.PONumber), VendorID: e.VendorID, NodeID: e.NodeID, AssignmentID: e.AssignmentID, ReleaseNo: e.ReleaseNo,
			RequiredShipBy: ts(e.RequiredShipBy), AckBy: ts(e.AckBy), Lines: lines}, nil
	case purchaseorder.PurchaseOrderAccepted:
		return acceptedData{PONumber: string(e.PONumber), AssignmentID: e.AssignmentID, ReleaseNo: e.ReleaseNo, NodeID: e.NodeID,
			AcceptedAt: ts(e.AcceptedAt), TransactionID: e.TransactionID}, nil
	case purchaseorder.PurchaseOrderRejected:
		return rejectedData{PONumber: string(e.PONumber), AssignmentID: e.AssignmentID, ReleaseNo: e.ReleaseNo, NodeID: e.NodeID,
			ReasonCode: string(e.ReasonCode), RejectedAt: ts(e.RejectedAt)}, nil
	case purchaseorder.PurchaseOrderExpired:
		return expiredData{PONumber: string(e.PONumber), AssignmentID: e.AssignmentID, ReleaseNo: e.ReleaseNo, NodeID: e.NodeID, AckBy: ts(e.AckBy)}, nil
	case purchaseorder.PurchaseOrderCancelled:
		return cancelledData{PONumber: string(e.PONumber), AssignmentID: e.AssignmentID, ReleaseNo: e.ReleaseNo, Reason: e.Reason}, nil
	case purchaseorder.PurchaseOrderCancelRefused:
		return cancelRefusedData{PONumber: string(e.PONumber), AssignmentID: e.AssignmentID, ReleaseNo: e.ReleaseNo,
			State: string(e.State), ReasonCode: string(e.ReasonCode)}, nil
	case purchaseorder.VendorShipmentConfirmed:
		return shipmentData{PONumber: string(e.PONumber), AssignmentID: e.AssignmentID, NodeID: e.NodeID, TrackingNumbers: e.TrackingNumbers,
			ShippedAt: ts(e.ShippedAt), RequiredShipBy: ts(e.RequiredShipBy)}, nil
	default:
		return nil, fmt.Errorf("kafka encoder: %s is not a published event", ev.EventName())
	}
}
