package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/ledger"
)

// Hub fans new deposits out to every open event stream.
type Hub struct {
	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

// NewHub returns an empty Hub.
func NewHub() *Hub { return &Hub{subs: map[chan []byte]struct{}{}} }

func (h *Hub) subscribe() chan []byte {
	ch := make(chan []byte, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

func (h *Hub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	delete(h.subs, ch)
	h.mu.Unlock()
}

// publish sends msg to every subscriber. A subscriber whose buffer is full misses it;
// the page reloads its data whenever its stream reconnects, so nothing is lost for good.
func (h *Hub) publish(msg []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- msg:
		default:
		}
	}
}

// OnChange returns a lifecycle callback that announces a deposit each time it comes to
// rest: credited, held, quarantined, unattributed, refunded, a failed credit, or sent to
// reconciliation. The steps in between are not announced.
func (s *Server) OnChange() func(d ledger.Deposit) {
	return func(d ledger.Deposit) {
		switch d.State {
		case lifecycle.Detected, lifecycle.Attributed, lifecycle.VerificationPending, lifecycle.Verified, lifecycle.CreditPending:
			return
		}
		if s.Hub == nil {
			return
		}
		b, err := json.Marshal(s.depositOf(d))
		if err != nil {
			s.Log.Error("api: encode event", "err", err)
			return
		}
		s.Hub.publish(b)
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok || s.Hub == nil {
		writeError(w, http.StatusNotImplemented, "live events are not available")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	ch := s.Hub.subscribe()
	defer s.Hub.unsubscribe(ch)

	fmt.Fprint(w, "retry: 3000\n: connected\n\n")
	flusher.Flush()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			fmt.Fprintf(w, "event: deposit\ndata: %s\n\n", msg)
			flusher.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}
