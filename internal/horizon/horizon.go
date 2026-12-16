// Package horizon reads an issuer's authorization flags from a Horizon server. Umbra
// uses it as its own check of what an issuer can do, next to Assay's verdict.
package horizon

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

// Flags are an account's authorization flags as Horizon reports them.
type Flags struct {
	AuthRequired        bool `json:"auth_required"`
	AuthRevocable       bool `json:"auth_revocable"`
	AuthImmutable       bool `json:"auth_immutable"`
	AuthClawbackEnabled bool `json:"auth_clawback_enabled"`
}

// ErrNotFound means the account does not exist on this network.
var ErrNotFound = errors.New("horizon: account not found")

// Client reads accounts from one Horizon server.
type Client struct {
	base string
	http *http.Client
}

// New returns a client for baseURL, e.g. https://horizon-testnet.stellar.org. A nil
// httpClient means one with a 10 s timeout.
func New(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), http: httpClient}
}

// Flags returns the flags of account (a G... address).
func (c *Client) Flags(ctx context.Context, account string) (Flags, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/accounts/"+url.PathEscape(account), nil)
	if err != nil {
		return Flags{}, fmt.Errorf("horizon: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return Flags{}, fmt.Errorf("horizon: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Flags{}, fmt.Errorf("horizon: read account: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return Flags{}, fmt.Errorf("%w: %s", ErrNotFound, account)
	case resp.StatusCode != http.StatusOK:
		return Flags{}, fmt.Errorf("horizon: account %s: http %d: %.200s", account, resp.StatusCode, body)
	}
	var out struct {
		AccountID string `json:"account_id"`
		Flags     *Flags `json:"flags"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Flags{}, fmt.Errorf("horizon: decode account: %w", err)
	}
	if out.AccountID != account || out.Flags == nil {
		return Flags{}, fmt.Errorf("horizon: answer for %q is not account %s with flags", out.AccountID, account)
	}
	return *out.Flags, nil
}
