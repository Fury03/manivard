package api

import (
	"net/http"
	"strconv"
	"time"
)

// Task is a reconciliation task as /v1 shows it.
type Task struct {
	ID         int64      `json:"id"`
	Type       string     `json:"type"`
	Status     string     `json:"status"`
	DepositID  int64      `json:"deposit_id,omitempty"`
	IntentID   string     `json:"intent_id,omitempty"`
	Detail     string     `json:"detail"`
	CreatedAt  time.Time  `json:"created_at"`
	ClosedAt   *time.Time `json:"closed_at,omitempty"`
	Resolution string     `json:"resolution,omitempty"`
}

// listTasks is GET /v1/reconciliation-tasks, newest first, filtered by ?status=open|closed.
func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status != "" && status != "open" && status != "closed" {
		writeError(w, http.StatusBadRequest, "status is open or closed")
		return
	}
	all, err := s.Store.Tasks(r.Context())
	if err != nil {
		s.fail(w, r, "read the reconciliation tasks", err)
		return
	}
	// Newest first, capped: the table can hold many thousands of closed tasks, and one response must not.
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeError(w, http.StatusBadRequest, "limit is a number from 1 to 1000")
			return
		}
		limit = n
	}
	out := []Task{}
	total := 0
	for i := len(all) - 1; i >= 0; i-- {
		t := all[i]
		if status != "" && t.Status != status {
			continue
		}
		total++
		if len(out) >= limit {
			continue
		}
		task := Task{ID: t.ID, Type: t.Type, Status: t.Status, DepositID: t.DepositID, IntentID: t.IntentID,
			Detail: t.Detail, CreatedAt: t.CreatedAt, Resolution: t.Resolution}
		if !t.ClosedAt.IsZero() {
			c := t.ClosedAt
			task.ClosedAt = &c
		}
		out = append(out, task)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out, "total": total, "truncated": total > len(out)})
}

// runReconciliation is POST /v1/reconciliation/run: one pass now, and what it did.
func (s *Server) runReconciliation(w http.ResponseWriter, r *http.Request) {
	if s.Reconciler == nil {
		writeError(w, http.StatusServiceUnavailable, "reconciliation is not running on this server")
		return
	}
	rep, err := s.Reconciler.Pass(r.Context())
	if err != nil {
		s.fail(w, r, "run a reconciliation pass", err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
