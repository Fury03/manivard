// Package assayclient is a typed client for the HTTP API of `assay serve`
// (https://github.com/use-assay/Assay, openapi.yaml). It covers the two calls Umbra
// needs: GET /api/v1/meta and GET /api/v1/scan.
//
// The client is strict on purpose. A report with a schema version it does not know,
// a degraded (undetermined) scan, or any non-200 answer is returned as an error, so
// that Umbra's only possible reaction is to hold the deposit.
package assayclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SchemaVersion is the Report schema this client implements.
const SchemaVersion = 1

// Severity is Assay's severity level name. The order is part of Assay's contract.
type Severity string

const (
	Clear       Severity = "clear"
	Low         Severity = "low"
	Medium      Severity = "medium"
	High        Severity = "high"
	Critical    Severity = "critical"
	Unevaluated Severity = "unevaluated"
)

// Rank orders the known levels from clear (0) to critical (4). Unevaluated and any
// unknown name rank above critical, so a comparison never reads them as permissive.
func (s Severity) Rank() int {
	switch s {
	case Clear:
		return 0
	case Low:
		return 1
	case Medium:
		return 2
	case High:
		return 3
	case Critical:
		return 4
	default:
		return 5
	}
}

// Mechanic names Umbra reacts to. Assay reports these when the issuer can take back
// or freeze tokens after you hold them.
const (
	MechanicAuthRevocable       = "auth_revocable"
	MechanicAuthClawbackEnabled = "auth_clawback_enabled"
)

// Asset is the scanned asset, named by code and issuer.
type Asset struct {
	Code   string `json:"code"`
	Issuer string `json:"issuer"`
}

// Finding is one check's verdict over the asset.
type Finding struct {
	Check        string   `json:"check"`
	Title        string   `json:"title"`
	Severity     Severity `json:"severity"`
	Undetermined bool     `json:"undetermined"`
	Reasoning    string   `json:"reasoning"`
	Mechanics    []string `json:"mechanics"`
}

// Report is the subset of Assay's scan report Umbra reads.
type Report struct {
	SchemaVersion      int       `json:"schema_version"`
	Asset              Asset     `json:"asset"`
	Severity           Severity  `json:"severity"`
	State              string    `json:"state"`
	Stale              bool      `json:"stale"`
	StaleReason        string    `json:"stale_reason"`
	Undetermined       bool      `json:"undetermined"`
	UndeterminedChecks []string  `json:"undetermined_checks"`
	Network            string    `json:"network"`
	Mechanics          []string  `json:"mechanics"`
	Findings           []Finding `json:"findings"`
	ScannedAt          time.Time `json:"scanned_at"`
}

// Has reports whether the report lists mechanic m.
func (r Report) Has(m string) bool {
	for _, x := range r.Mechanics {
		if x == m {
			return true
		}
	}
	return false
}

// Error is a non-200 answer from Assay.
type Error struct {
	Status  int
	Code    string // Assay's machine-readable code, e.g. asset_not_found
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("assay: http %d %s: %s", e.Status, e.Code, e.Message)
}

// ErrUndetermined means Assay could not reach a source and the report is incomplete.
var ErrUndetermined = errors.New("assay: scan undetermined")

// Client calls one `assay serve` instance.
type Client struct {
	base string
	http *http.Client
}

// New returns a client for the server at baseURL (e.g. http://assay:8080). A nil
// httpClient means one with a 10 s timeout.
func New(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), http: httpClient}
}

// Meta is the body of GET /api/v1/meta.
type Meta struct {
	SchemaVersion int    `json:"schema_version"`
	RouteVersion  string `json:"route_version"`
}

// Meta reads the versions the server speaks and checks this client implements them.
func (c *Client) Meta(ctx context.Context) (Meta, error) {
	var m Meta
	if _, err := c.get(ctx, "/api/v1/meta", nil, &m); err != nil {
		return m, err
	}
	if m.SchemaVersion != SchemaVersion || m.RouteVersion != "v1" {
		return m, fmt.Errorf("assay: server speaks schema %d route %s, client implements %d v1",
			m.SchemaVersion, m.RouteVersion, SchemaVersion)
	}
	return m, nil
}

// Scan scans a credit asset, named CODE-ISSUER. A degraded scan returns the report
// together with an error wrapping ErrUndetermined.
func (c *Client) Scan(ctx context.Context, code, issuer string) (Report, error) {
	var r Report
	h, err := c.get(ctx, "/api/v1/scan", url.Values{"asset": {code + "-" + issuer}}, &r)
	if err != nil {
		return r, err
	}
	if r.SchemaVersion != SchemaVersion {
		return r, fmt.Errorf("assay: report schema_version %d, client implements %d", r.SchemaVersion, SchemaVersion)
	}
	if r.Asset.Code != code || r.Asset.Issuer != issuer {
		return r, fmt.Errorf("assay: asked for %s-%s, report is for %s-%s", code, issuer, r.Asset.Code, r.Asset.Issuer)
	}
	if r.Undetermined || h.Get("X-Assay-Undetermined") == "true" {
		return r, fmt.Errorf("%w: %s", ErrUndetermined, strings.Join(r.UndeterminedChecks, ", "))
	}
	return r, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) (http.Header, error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("assay: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("assay: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("assay: read %s: %w", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		e := &Error{Status: resp.StatusCode}
		var b struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if json.Unmarshal(body, &b) == nil {
			e.Code, e.Message = b.Code, b.Error
		} else {
			e.Message = fmt.Sprintf("%.200s", body)
		}
		return nil, e
	}
	if err := json.Unmarshal(body, out); err != nil {
		return nil, fmt.Errorf("assay: decode %s: %w", path, err)
	}
	return resp.Header, nil
}
