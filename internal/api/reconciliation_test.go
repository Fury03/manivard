package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/reconciliation"
	"github.com/Fury03/manivard/internal/umbra"
)

func TestReconciliationAPI(t *testing.T) {
	s, srv := newServer(t)
	getJSON(t, srv.URL+"/v1/reconciliation-tasks?status=bogus", http.StatusBadRequest, nil)
	resp, err := http.Post(srv.URL+"/v1/reconciliation/run", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("run without a reconciler: %d, want 503", resp.StatusCode)
	}

	// A task whose mismatch is gone (the deposit is credited) is open until a pass closes it.
	d := record(t, s, strings.Repeat("d", 64), 10001, usdcID, 10_000_000, umbra.Credit, "allow list")
	if _, _, err := s.Store.OpenTask(context.Background(), lifecycle.Task{Type: lifecycle.TaskVerifiedNotCredited,
		DepositID: d.ID, Detail: "planted", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var open struct{ Tasks []Task }
	getJSON(t, srv.URL+"/v1/reconciliation-tasks?status=open", http.StatusOK, &open)
	if len(open.Tasks) != 1 || open.Tasks[0].Status != "open" || open.Tasks[0].DepositID != d.ID {
		t.Fatalf("open tasks %+v", open.Tasks)
	}

	s.Reconciler = &reconciliation.Reconciler{Store: s.Store, Log: s.Log}
	resp, err = http.Post(srv.URL+"/v1/reconciliation/run", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run: %d", resp.StatusCode)
	}
	var closed struct{ Tasks []Task }
	getJSON(t, srv.URL+"/v1/reconciliation-tasks?status=closed", http.StatusOK, &closed)
	if len(closed.Tasks) != 1 || closed.Tasks[0].ClosedAt == nil || closed.Tasks[0].Resolution == "" {
		t.Fatalf("closed tasks %+v", closed.Tasks)
	}
	getJSON(t, srv.URL+"/v1/reconciliation-tasks?status=open", http.StatusOK, &open)
	if len(open.Tasks) != 0 {
		t.Errorf("open tasks after the pass: %+v", open.Tasks)
	}
}

// The hosted instance once held 16,000 closed tasks and one list call returned 7.8 MB, enough to starve a
// 256 MB machine. A list is capped, newest first, and says how many there are.
func TestTaskListIsCapped(t *testing.T) {
	s, srv := newServer(t)
	d := record(t, s, strings.Repeat("e", 64), 10001, usdcID, 10_000_000, umbra.Credit, "allow list")
	for i := range 5 {
		if _, _, err := s.Store.OpenTask(context.Background(), lifecycle.Task{Type: lifecycle.TaskVerifiedNotCredited,
			DepositID: d.ID, IntentID: strings.Repeat("x", i+1), Detail: "planted", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	var out struct {
		Tasks     []Task
		Total     int
		Truncated bool
	}
	getJSON(t, srv.URL+"/v1/reconciliation-tasks?limit=2", http.StatusOK, &out)
	if len(out.Tasks) > 2 || out.Total < len(out.Tasks) || (out.Total > 2) != out.Truncated {
		t.Errorf("tasks %d, total %d, truncated %v", len(out.Tasks), out.Total, out.Truncated)
	}
	getJSON(t, srv.URL+"/v1/reconciliation-tasks?limit=0", http.StatusBadRequest, nil)
	getJSON(t, srv.URL+"/v1/reconciliation-tasks?limit=5000", http.StatusBadRequest, nil)
}
