package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/pay"
)

// Payer builds and relays wallet deposits; *pay.Payments implements it.
type Payer interface {
	Build(ctx context.Context, r pay.Request) (string, error)
	Submit(ctx context.Context, envelope string) (pay.Transfer, error)
}

type buildRequest struct {
	From          string `json:"from"`
	AssetContract string `json:"asset_contract"`
	UserID        string `json:"user_id"`
	Amount        string `json:"amount"` // units, e.g. "1.5"
}

type buildResponse struct {
	XDR        string `json:"xdr"`
	Passphrase string `json:"network_passphrase"`
}

type submitRequest struct {
	XDR string `json:"xdr"`
}

type submitResponse struct {
	TxHash string `json:"tx_hash"`
	TxURL  string `json:"tx_url"`
	Error  string `json:"error,omitempty"`
}

// payBuild returns an unsigned transaction for the wallet to sign.
func (s *Server) payBuild(w http.ResponseWriter, r *http.Request) {
	var req buildRequest
	if !readJSON(w, r, &req) {
		return
	}
	user, err := strconv.ParseUint(req.UserID, 10, 64)
	if err != nil || user == 0 {
		writeError(w, http.StatusBadRequest, "user_id is an account number")
		return
	}
	ok, err := s.Store.UserExists(r.Context(), user)
	if err != nil {
		s.fail(w, r, "read user", err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "there is no account "+req.UserID+" on this exchange")
		return
	}
	amount, err := pay.ParseAmount(req.Amount)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	env, err := s.Pay.Build(ctx, pay.Request{From: req.From, Asset: req.AssetContract, User: user, Amount: amount})
	var ue *pay.Error
	switch {
	case errors.As(err, &ue):
		writeError(w, http.StatusUnprocessableEntity, ue.Msg)
	case err != nil:
		s.fail(w, r, "build the transaction", err)
	default:
		writeJSON(w, http.StatusOK, buildResponse{XDR: env, Passphrase: s.Passphrase})
	}
}

// paySubmit relays a signed transaction and waits for its result. The deposit itself
// reaches the page through the watcher and the event stream, like any other deposit.
func (s *Server) paySubmit(w http.ResponseWriter, r *http.Request) {
	var req submitRequest
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	t, err := s.Pay.Submit(ctx, req.XDR)
	s.writeSent(w, r, t, err)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		// The decoder names the field or the syntax error; that is what to fix.
		writeError(w, http.StatusBadRequest, "the request body is not the expected JSON: "+strings.TrimPrefix(err.Error(), "json: "))
		return false
	}
	return true
}

// Demoer sends assets Umbra should refuse; *pay.Demo implements it.
type Demoer interface {
	Assets() []pay.DemoAsset
	Send(ctx context.Context, code string, user uint64) (pay.Transfer, error)
}

type demoRequest struct {
	UserID string `json:"user_id"`
	Code   string `json:"code"`
}

// demoSend sends a demo asset to an account, so a visitor can watch Umbra refuse it.
func (s *Server) demoSend(w http.ResponseWriter, r *http.Request) {
	var req demoRequest
	if !readJSON(w, r, &req) {
		return
	}
	user, err := strconv.ParseUint(req.UserID, 10, 64)
	if err != nil || user == 0 {
		writeError(w, http.StatusBadRequest, "user_id is an account number")
		return
	}
	ok, err := s.Store.UserExists(r.Context(), user)
	if err != nil {
		s.fail(w, r, "read user", err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "there is no account "+req.UserID+" on this exchange")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	t, err := s.Demo.Send(ctx, req.Code, user)
	s.writeSent(w, r, t, err)
}

// writeSent answers a send: 200 with the tx, 422 with a message the page can show, 202
// when it was sent but no result came in time, and 502 otherwise.
func (s *Server) writeSent(w http.ResponseWriter, r *http.Request, t pay.Transfer, err error) {
	out := submitResponse{TxHash: t.Hash}
	if t.Hash != "" {
		out.TxURL = s.txURL(t.Hash)
	}
	var ue *pay.Error
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, out)
	case errors.As(err, &ue):
		out.Error = ue.Msg
		writeJSON(w, http.StatusUnprocessableEntity, out)
	case errors.Is(err, context.DeadlineExceeded) && t.Hash != "":
		out.Error = "sent, but no result yet; follow the transaction link"
		writeJSON(w, http.StatusAccepted, out)
	default:
		s.Log.Error("api: send", "path", r.URL.Path, "tx", t.Hash, "err", err)
		out.Error = "could not send the transaction; the server log has the details"
		writeJSON(w, http.StatusBadGateway, out)
	}
}
