// Package manivard is the Go client for Manivard's /v1 API.
//
// A shop creates a payment intent, shows the customer the intent's own W... address
// (a CAP-84 muxed contract address), and learns that it was paid from a signed webhook:
//
//	c := manivard.New("https://manivard.example")
//	pi, err := c.CreatePaymentIntent(ctx, manivard.PaymentIntentParams{
//		CustomerID: "shop-1", OrderID: "A-1001", Asset: manivard.USDCTestnet, Amount: "12.5",
//	})
//	// show pi.Address; later, in the webhook handler:
//	ev, err := manivard.VerifyWebhook(secret, r.Header.Get(manivard.SignatureHeader), body)
//
// Webhooks are delivered at least once: de-duplicate on Event.ID.
package manivard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/address"
	"github.com/Fury03/manivard/internal/webhook"
)

// Assets by issuer and code.
const (
	Native      = "native"
	USDCTestnet = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5" // Circle, testnet
	USDCMainnet = "USDC:GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN" // Circle, mainnet
)

// Webhook headers.
const (
	SignatureHeader = webhook.SignatureHeader
	EventIDHeader   = webhook.EventIDHeader
	EventTypeHeader = webhook.EventTypeHeader
)

// Event types a webhook can carry.
const (
	EventDepositDetected               = "deposit.detected"
	EventDepositAttributed             = "deposit.attributed"
	EventDepositVerificationStarted    = "deposit.verification_started"
	EventDepositVerified               = "deposit.verified"
	EventDepositHeld                   = "deposit.held"
	EventDepositQuarantined            = "deposit.quarantined"
	EventDepositCredited               = "deposit.credited"
	EventDepositRefunded               = "deposit.refunded"
	EventDepositReconciliationRequired = "deposit.reconciliation_required"
	EventPaymentIntentPaid             = "payment_intent.paid"
	EventPaymentIntentExpired          = "payment_intent.expired"
	EventTreasurySwept                 = "treasury.swept"
	EventWebhookDeliveryFailed         = "webhook.delivery_failed"
)

// Client calls one Manivard server.
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

// New returns a client for the server at baseURL, with a 15 s timeout.
func New(baseURL string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTPClient: &http.Client{Timeout: 15 * time.Second}}
}

// Error is an answer other than 2xx. Message is the server's explanation.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("manivard: HTTP %d: %s", e.Status, e.Message) }

// IsNotFound reports whether err is a 404 from the server.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// IsConflict reports whether err is a 409, such as an order id already used.
func IsConflict(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusConflict
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	hc := c.HTTPClient
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("manivard: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("manivard: %s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(b))
		}
		return &Error{Status: resp.StatusCode, Message: e.Error}
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("manivard: %s %s: decode: %w", method, path, err)
	}
	return nil
}

// Asset is an asset as the API shows it.
type Asset struct {
	ID     string `json:"id"` // "native" or "CODE:ISSUER"
	Code   string `json:"code"`
	Issuer string `json:"issuer,omitempty"`
}

// PaymentIntentParams creates a payment intent.
type PaymentIntentParams struct {
	CustomerID string `json:"customer_id"`
	// OrderID is unique per customer; reusing one gives a conflict (IsConflict).
	OrderID string `json:"order_id,omitempty"`
	Asset   string `json:"asset"`  // "native" or "CODE:ISSUER"
	Amount  string `json:"amount"` // in units, up to 7 decimals: "12.5"
	// ExpiresAt defaults to one hour from now on the server; at most 30 days.
	ExpiresAt *time.Time `json:"-"`
}

// PaymentIntent is an amount a customer owes, with its own W... address.
type PaymentIntent struct {
	ID              string     `json:"id"`
	Status          string     `json:"status"` // open, partially_paid, paid, expired
	CustomerID      string     `json:"customer_id"`
	OrderID         string     `json:"order_id"`
	Asset           Asset      `json:"asset"`
	Amount          string     `json:"amount"` // stroops
	Display         string     `json:"display"`
	Received        string     `json:"received"` // stroops
	ReceivedDisplay string     `json:"received_display"`
	MuxID           string     `json:"mux_id"`
	Address         string     `json:"address"`
	ExpiresAt       time.Time  `json:"expires_at"`
	CreatedAt       time.Time  `json:"created_at"`
	PaidAt          *time.Time `json:"paid_at"`
	Deposits        []Deposit  `json:"deposits"`
}

// CreatePaymentIntent creates a payment intent.
func (c *Client) CreatePaymentIntent(ctx context.Context, p PaymentIntentParams) (*PaymentIntent, error) {
	in := struct {
		PaymentIntentParams
		ExpiresAt string `json:"expires_at,omitempty"`
	}{PaymentIntentParams: p}
	if p.ExpiresAt != nil {
		in.ExpiresAt = p.ExpiresAt.UTC().Format(time.RFC3339)
	}
	var out PaymentIntent
	if err := c.do(ctx, http.MethodPost, "/v1/payment-intents", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetPaymentIntent reads a payment intent and its deposits.
func (c *Client) GetPaymentIntent(ctx context.Context, id string) (*PaymentIntent, error) {
	var out PaymentIntent
	if err := c.do(ctx, http.MethodGet, "/v1/payment-intents/"+url.PathEscape(id), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Deposit is one transfer to a W... address.
type Deposit struct {
	ID          int64     `json:"id"`
	State       string    `json:"state"`
	TxHash      string    `json:"tx_hash"`
	TxURL       string    `json:"tx_url"`
	EventIndex  uint32    `json:"event_index"`
	Ledger      uint32    `json:"ledger"`
	ClosedAt    time.Time `json:"closed_at"`
	Asset       Asset     `json:"asset"`
	From        string    `json:"from"`
	MuxID       *string   `json:"user_id"`
	CustomerID  string    `json:"customer_id,omitempty"`
	IntentID    string    `json:"intent_id,omitempty"`
	IntentMatch string    `json:"intent_match,omitempty"`
	Amount      string    `json:"amount"` // stroops
	Display     string    `json:"display"`
	Verdict     string    `json:"verdict"`
	ReasonCodes []string  `json:"reason_codes"`
	Reasons     []string  `json:"reasons"`
	Policy      string    `json:"policy,omitempty"`
}

// Transition is one step of a deposit's lifecycle.
type Transition struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	Actor  string    `json:"actor"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// Decision is an Umbra decision record: the verdict, the policy version that made it
// and the evidence it used.
type Decision struct {
	ID                int64           `json:"id"`
	Decision          string          `json:"decision"`
	ReasonCodes       []string        `json:"reason_codes"`
	Reasons           []string        `json:"reasons"`
	EvidenceSource    string          `json:"evidence_source"`
	PolicyID          string          `json:"policy_id"`
	PolicyVersion     int             `json:"policy_version"`
	PolicyHash        string          `json:"policy_hash"`
	Evidence          json.RawMessage `json:"evidence"`
	EvidenceHash      string          `json:"evidence_hash"`
	EvaluatedAt       time.Time       `json:"evaluated_at"`
	EvidenceFetchedAt time.Time       `json:"evidence_fetched_at"`
}

// JournalLine is one side of a journal entry.
type JournalLine struct {
	Account string `json:"account"`
	Side    string `json:"side"`
	Amount  string `json:"amount"`
	Display string `json:"display"`
}

// JournalEntry is a balanced entry in the append-only journal.
type JournalEntry struct {
	ID         int64         `json:"id"`
	Kind       string        `json:"kind"`
	Asset      Asset         `json:"asset"`
	Memo       string        `json:"memo"`
	DecisionID int64         `json:"decision_id,omitempty"`
	Lines      []JournalLine `json:"lines"`
	CreatedAt  time.Time     `json:"created_at"`
}

// WebhookDelivery is one event's delivery to one subscription.
type WebhookDelivery struct {
	ID             int64      `json:"id"`
	EventID        string     `json:"event_id"`
	EventType      string     `json:"event_type"`
	SubscriptionID string     `json:"subscription_id"`
	Status         string     `json:"status"` // pending, delivered, failed
	Attempts       int        `json:"attempts"`
	NextAttemptAt  *time.Time `json:"next_attempt_at,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	DeliveredAt    *time.Time `json:"delivered_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// DepositDetail is a deposit with everything recorded about it.
type DepositDetail struct {
	Deposit     Deposit           `json:"deposit"`
	Transitions []Transition      `json:"transitions"`
	Decisions   []Decision        `json:"decisions"`
	Entries     []JournalEntry    `json:"entries"`
	Webhooks    []WebhookDelivery `json:"webhooks"`
}

// GetDeposit reads a deposit with its lifecycle, decision records, journal entries and
// webhook deliveries.
func (c *Client) GetDeposit(ctx context.Context, id int64) (*DepositDetail, error) {
	var out DepositDetail
	if err := c.do(ctx, http.MethodGet, "/v1/deposits/"+strconv.FormatInt(id, 10), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WebhookSubscription receives events. Secret is set only on the one CreateWebhookSubscription
// returns: store it, it signs every request.
type WebhookSubscription struct {
	ID         string    `json:"id"`
	URL        string    `json:"url"`
	EventTypes []string  `json:"event_types"`
	Disabled   bool      `json:"disabled"`
	Secret     string    `json:"secret,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// CreateWebhookSubscription subscribes url to eventTypes (none: every type). It receives
// events written from now on.
func (c *Client) CreateWebhookSubscription(ctx context.Context, url string, eventTypes ...string) (*WebhookSubscription, error) {
	in := map[string]any{"url": url}
	if len(eventTypes) > 0 {
		in["event_types"] = eventTypes
	}
	var out WebhookSubscription
	if err := c.do(ctx, http.MethodPost, "/v1/webhook-subscriptions", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RetryWebhookDelivery sends a failed delivery once more.
func (c *Client) RetryWebhookDelivery(ctx context.Context, id int64) (*WebhookDelivery, error) {
	var out WebhookDelivery
	if err := c.do(ctx, http.MethodPost, "/v1/webhook-deliveries/"+strconv.FormatInt(id, 10)+"/retry", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Event is the body of a webhook request.
type Event struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	CreatedAt time.Time       `json:"created_at"`
	Data      json.RawMessage `json:"data"`
}

// Errors VerifyWebhook returns.
var (
	ErrBadSignature = errors.New("manivard: webhook signature does not match")
	ErrStale        = errors.New("manivard: webhook signed too long ago")
	ErrMalformed    = errors.New("manivard: webhook signature header is malformed")
)

// VerifyWebhook checks the Manivard-Signature header against the raw request body and
// decodes the event. It accepts a signature made within the last five minutes.
func VerifyWebhook(secret, signature string, body []byte) (Event, error) {
	return verify(secret, signature, body, time.Now())
}

func verify(secret, signature string, body []byte, now time.Time) (Event, error) {
	switch err := webhook.Verify(secret, signature, body, now, 0); {
	case errors.Is(err, webhook.ErrMismatch):
		return Event{}, ErrBadSignature
	case errors.Is(err, webhook.ErrTooOld):
		return Event{}, ErrStale
	case err != nil:
		return Event{}, ErrMalformed
	}
	var ev Event
	if err := json.Unmarshal(body, &ev); err != nil || ev.ID == "" || ev.Type == "" {
		return Event{}, fmt.Errorf("manivard: webhook body is not an event: %v", err)
	}
	return ev, nil
}

// WebhookHandler verifies each request and passes the event to f. A bad signature gets
// 400; an error from f gets 500, so Manivard retries; otherwise 204. f must be idempotent
// or de-duplicate on Event.ID, because a delivery can arrive more than once.
func WebhookHandler(secret string, f func(*http.Request, Event) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		ev, err := VerifyWebhook(secret, r.Header.Get(SignatureHeader), body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := f(r, ev); err != nil {
			http.Error(w, "not processed; retry", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// NewAddress returns the W... address for a mux id on a deposit contract (C...): the
// address a top-up customer with that id pays to.
func NewAddress(contract string, muxID uint64) (string, error) {
	return address.Derive(contract, muxID)
}
