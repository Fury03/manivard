// Package rpc is a small Stellar RPC client: the event and ledger methods the watcher
// needs, over JSON-RPC 2.0 with the standard library.
package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// CodeMethodNotFound is the JSON-RPC error code for a method the node does not offer.
const CodeMethodNotFound = -32601

// Error is an error the RPC server returned.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message) }

// IsMethodNotFound reports whether err says the node does not offer the method.
func IsMethodNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == CodeMethodNotFound
}

// Client calls one RPC endpoint.
type Client struct {
	url  string
	http *http.Client
	id   atomic.Int64
}

// New returns a client for url. A nil httpClient means one with a 30 s timeout.
func New(url string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{url: url, http: httpClient}
}

func (c *Client) call(ctx context.Context, method string, params, result any) error {
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      c.id.Add(1),
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return fmt.Errorf("%s: encode request: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("%s: read response: %w", method, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: http %d: %.200s", method, resp.StatusCode, raw)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *Error          `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("%s: decode response: %w", method, err)
	}
	if envelope.Error != nil {
		return fmt.Errorf("%s: %w", method, envelope.Error)
	}
	if err := json.Unmarshal(envelope.Result, result); err != nil {
		return fmt.Errorf("%s: decode result: %w", method, err)
	}
	return nil
}

// Event is a contract event as getEvents and queryEvents return it, with base64 XDR.
type Event struct {
	Type           string   `json:"type"`
	Ledger         uint32   `json:"ledger"`
	LedgerClosedAt string   `json:"ledgerClosedAt"`
	ContractID     string   `json:"contractId"`
	ID             string   `json:"id"`
	TxHash         string   `json:"txHash"`
	Topic          []string `json:"topic"`
	Value          string   `json:"value"`
	// Only getEvents sets this; a missing field reads as true.
	InSuccessfulContractCall *bool `json:"inSuccessfulContractCall,omitempty"`
}

// GetEventsFilter is one getEvents filter. Topics use "*" for one segment and "**" for
// any number of trailing segments.
type GetEventsFilter struct {
	Type        string     `json:"type,omitempty"`
	ContractIDs []string   `json:"contractIds,omitempty"`
	Topics      [][]string `json:"topics,omitempty"`
}

// GetEventsRequest starts at StartLedger, or continues after Cursor (an event id).
type GetEventsRequest struct {
	StartLedger uint32
	Cursor      string
	Filters     []GetEventsFilter
	Limit       int
}

// GetEventsResult is one page.
type GetEventsResult struct {
	Events       []Event `json:"events"`
	LatestLedger uint32  `json:"latestLedger"`
	OldestLedger uint32  `json:"oldestLedger"`
	Cursor       string  `json:"cursor"`
}

// GetEvents calls getEvents.
func (c *Client) GetEvents(ctx context.Context, r GetEventsRequest) (GetEventsResult, error) {
	params := map[string]any{
		"filters":    r.Filters,
		"pagination": map[string]any{"limit": r.Limit},
	}
	if r.Cursor != "" {
		params["pagination"] = map[string]any{"limit": r.Limit, "cursor": r.Cursor}
	} else {
		params["startLedger"] = r.StartLedger
	}
	var out GetEventsResult
	err := c.call(ctx, "getEvents", params, &out)
	return out, err
}

// QueryEventsFilter is one queryEvents filter; empty fields match anything.
type QueryEventsFilter struct {
	Type       string `json:"type,omitempty"`
	ContractID string `json:"contractId,omitempty"`
	Topic0     string `json:"topic0,omitempty"`
	Topic1     string `json:"topic1,omitempty"`
	Topic2     string `json:"topic2,omitempty"`
	Topic3     string `json:"topic3,omitempty"`
}

// QueryEventsRequest starts an ascending scan at MinLedger, or continues with Cursor.
type QueryEventsRequest struct {
	MinLedger uint32
	Cursor    string
	Filters   []QueryEventsFilter
	Limit     int
}

// Scan statuses of queryEvents.
const (
	ScanHasMore           = "HAS_MORE"
	ScanWaitingForLedgers = "WAITING_FOR_LEDGERS"
	ScanOldestReached     = "OLDEST_REACHED"
	ScanComplete          = "COMPLETE"
)

// QueryEventsResult is one page.
type QueryEventsResult struct {
	Events        []Event `json:"events"`
	Cursor        string  `json:"cursor"`
	ScanStatus    string  `json:"scanStatus"`
	ScannedLedger uint32  `json:"scannedLedger"`
	OldestLedger  uint32  `json:"oldestLedger"`
	LatestLedger  uint32  `json:"latestLedger"`
}

// QueryEvents calls queryEvents (beta; only on nodes built from the archive-node-beta tag).
func (c *Client) QueryEvents(ctx context.Context, r QueryEventsRequest) (QueryEventsResult, error) {
	params := map[string]any{"limit": r.Limit}
	if r.Cursor != "" {
		params["cursor"] = r.Cursor
	} else {
		params["minLedger"] = r.MinLedger
		params["order"] = "asc"
		params["filters"] = r.Filters
	}
	var out QueryEventsResult
	err := c.call(ctx, "queryEvents", params, &out)
	return out, err
}

// LatestLedger calls getLatestLedger and returns its sequence.
func (c *Client) LatestLedger(ctx context.Context) (uint32, error) {
	var out struct {
		Sequence uint32 `json:"sequence"`
	}
	err := c.call(ctx, "getLatestLedger", map[string]any{}, &out)
	return out.Sequence, err
}

// Health calls getHealth and returns the node's event retention window, in ledgers.
func (c *Client) Health(ctx context.Context) (oldest, latest, retention uint32, err error) {
	var out struct {
		Status                string `json:"status"`
		OldestLedger          uint32 `json:"oldestLedger"`
		LatestLedger          uint32 `json:"latestLedger"`
		LedgerRetentionWindow uint32 `json:"ledgerRetentionWindow"`
	}
	err = c.call(ctx, "getHealth", map[string]any{}, &out)
	return out.OldestLedger, out.LatestLedger, out.LedgerRetentionWindow, err
}

// LedgerEntry is one entry getLedgerEntries returns, with base64 XDR.
type LedgerEntry struct {
	Key                string `json:"key"`
	XDR                string `json:"xdr"`
	LastModifiedLedger uint32 `json:"lastModifiedLedgerSeq"`
}

// GetLedgerEntries calls getLedgerEntries for base64 XDR ledger keys. Keys with no entry
// are left out of the result.
func (c *Client) GetLedgerEntries(ctx context.Context, keys []string) ([]LedgerEntry, error) {
	var out struct {
		Entries []LedgerEntry `json:"entries"`
	}
	err := c.call(ctx, "getLedgerEntries", map[string]any{"keys": keys}, &out)
	return out.Entries, err
}

// SimulateResult is what simulateTransaction returns for one host function call.
type SimulateResult struct {
	Error           string `json:"error"`
	TransactionData string `json:"transactionData"`
	MinResourceFee  string `json:"minResourceFee"`
	Results         []struct {
		Auth []string `json:"auth"`
		XDR  string   `json:"xdr"`
	} `json:"results"`
	LatestLedger uint32 `json:"latestLedger"`
}

// SimulateTransaction calls simulateTransaction with a base64 transaction envelope.
func (c *Client) SimulateTransaction(ctx context.Context, envelope string) (SimulateResult, error) {
	var out SimulateResult
	err := c.call(ctx, "simulateTransaction", map[string]any{"transaction": envelope}, &out)
	return out, err
}

// SendResult is what sendTransaction returns. Status is PENDING, DUPLICATE, TRY_AGAIN_LATER
// or ERROR; only PENDING and DUPLICATE mean the network took the transaction.
type SendResult struct {
	Status         string `json:"status"`
	Hash           string `json:"hash"`
	ErrorResultXDR string `json:"errorResultXdr"`
	LatestLedger   uint32 `json:"latestLedger"`
}

// SendTransaction calls sendTransaction with a signed base64 transaction envelope.
func (c *Client) SendTransaction(ctx context.Context, envelope string) (SendResult, error) {
	var out SendResult
	err := c.call(ctx, "sendTransaction", map[string]any{"transaction": envelope}, &out)
	return out, err
}

// TxResult is what getTransaction returns. Status is SUCCESS, FAILED or NOT_FOUND.
type TxResult struct {
	Status           string `json:"status"`
	Ledger           uint32 `json:"ledger"`
	ResultXDR        string `json:"resultXdr"`
	LatestLedger     uint32 `json:"latestLedger"`
	ApplicationOrder int    `json:"applicationOrder"`
}

// GetTransaction calls getTransaction for a hex transaction hash.
func (c *Client) GetTransaction(ctx context.Context, hash string) (TxResult, error) {
	var out TxResult
	err := c.call(ctx, "getTransaction", map[string]any{"hash": hash}, &out)
	return out, err
}
