package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/intelligence"
	"github.com/Fury03/manivard/internal/intelligence/assistant"
	"github.com/Fury03/manivard/internal/intelligence/tools"
)

// The intelligence routes only read. They take the store through intelligence.Reader, which
// has no write method.

// Catalogue returns the read-only tool catalogue over this server's store.
func (s *Server) Catalogue() *tools.Catalogue {
	return &tools.Catalogue{R: s.Store, Config: s.IntelConfig}
}

type countRow struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type overview struct {
	At time.Time `json:"at"`
	// Health: where deposits, deliveries and tasks stand.
	Health struct {
		Deposits      []countRow `json:"deposits"`
		Total         int        `json:"total_deposits"`
		Deliveries    []countRow `json:"deliveries"`
		DeliveryRate  *float64   `json:"delivery_success_rate"`
		OpenTasks     int        `json:"open_tasks"`
		OpenIntents   int        `json:"open_intents"`
		RecentWindows string     `json:"window"`
	} `json:"health"`
	// Risk: the anomaly rules that fired.
	Risk []intelligence.Anomaly `json:"risk"`
	// Operations: what needs a person now.
	Operations []queueItem `json:"operations"`
	// Assistant says whether free-form questions and rewording are on.
	Assistant struct {
		Enabled bool   `json:"enabled"`
		Model   string `json:"model,omitempty"`
	} `json:"assistant"`
	Tools []tools.Tool `json:"tools"`
}

type queueItem struct {
	Kind   string           `json:"kind"` // deposit, task or delivery
	Title  string           `json:"title"`
	Detail string           `json:"detail"`
	Ref    intelligence.Ref `json:"ref"`
	At     time.Time        `json:"at"`
}

func (s *Server) intelOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	var out overview
	out.At = now
	out.Tools = tools.List()
	out.Assistant.Enabled = s.Assistant.Enabled()
	if out.Assistant.Enabled {
		out.Assistant.Model = s.Assistant.LLM.Model
		if out.Assistant.Model == "" {
			out.Assistant.Model = assistant.DefaultModel
		}
	}
	deps, err := s.Store.Deposits(ctx)
	if err != nil {
		s.fail(w, r, "read the deposits", err)
		return
	}
	out.Health.Total = len(deps)
	counts := map[string]int{}
	for _, d := range deps {
		counts[string(d.State)]++
	}
	out.Health.Deposits = []countRow{}
	for _, st := range lifecycle.States {
		if n := counts[string(st)]; n > 0 {
			out.Health.Deposits = append(out.Health.Deposits, countRow{string(st), n})
		}
	}
	dels, err := s.Store.Deliveries(ctx, events.Filter{Limit: 1_000_000}) // not the default page of 500
	if err != nil {
		s.fail(w, r, "read the deliveries", err)
		return
	}
	dc := map[string]int{}
	for _, d := range dels {
		dc[d.Status]++
	}
	out.Health.Deliveries = []countRow{}
	for _, st := range []string{events.Delivered, events.Pending, events.Failed} {
		if dc[st] > 0 {
			out.Health.Deliveries = append(out.Health.Deliveries, countRow{st, dc[st]})
		}
	}
	if done := dc[events.Delivered] + dc[events.Failed]; done > 0 {
		rate := float64(dc[events.Delivered]) / float64(done)
		out.Health.DeliveryRate = &rate
	}
	in, err := s.Store.Intents(ctx)
	if err != nil {
		s.fail(w, r, "read the intents", err)
		return
	}
	for _, i := range in {
		if string(i.Status) == "open" {
			out.Health.OpenIntents++
		}
	}
	tasks, err := s.Store.Tasks(ctx)
	if err != nil {
		s.fail(w, r, "read the tasks", err)
		return
	}
	cfg := s.IntelConfig
	out.Health.RecentWindows = cfgWindow(cfg)
	out.Risk, err = intelligence.Detect(ctx, s.Store, cfg, now)
	if err != nil {
		s.fail(w, r, "evaluate the anomaly rules", err)
		return
	}
	if out.Risk == nil {
		out.Risk = []intelligence.Anomaly{}
	}
	out.Operations = []queueItem{}
	for _, d := range deps {
		if slices.Contains(waiting, d.State) {
			out.Operations = append(out.Operations, queueItem{Kind: "deposit", Title: "Deposit " + strconv.FormatInt(d.ID, 10) + " is " + string(d.State),
				Detail: firstOr(d.Reasons, "waiting for a person"), Ref: intelligence.NewRef("deposit", d.ID), At: d.ClosedAt})
		}
	}
	for _, t := range tasks {
		if t.Status == lifecycle.TaskOpen {
			out.Health.OpenTasks++
			out.Operations = append(out.Operations, queueItem{Kind: "task", Title: t.Type, Detail: t.Detail, Ref: intelligence.NewRef("task", t.ID), At: t.CreatedAt})
		}
	}
	for _, d := range dels {
		if d.Status == events.Failed {
			out.Operations = append(out.Operations, queueItem{Kind: "delivery", Title: "Delivery " + strconv.FormatInt(d.ID, 10) + " of " + d.EventType + " failed",
				Detail: d.LastError, Ref: intelligence.NewRef("delivery", d.ID), At: d.CreatedAt})
		}
	}
	slices.SortStableFunc(out.Operations, func(a, b queueItem) int { return b.At.Compare(a.At) })
	writeJSON(w, http.StatusOK, out)
}

func cfgWindow(c intelligence.Config) string {
	if c.Window <= 0 {
		c = intelligence.DefaultConfig()
	}
	return c.Window.String()
}

func firstOr(s []string, def string) string {
	if len(s) > 0 {
		return s[0]
	}
	return def
}

// intelAnomalies is GET /v1/intelligence/anomalies.
func (s *Server) intelAnomalies(w http.ResponseWriter, r *http.Request) {
	as, err := intelligence.Detect(r.Context(), s.Store, s.IntelConfig, time.Now())
	if err != nil {
		s.fail(w, r, "evaluate the anomaly rules", err)
		return
	}
	if as == nil {
		as = []intelligence.Anomaly{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"anomalies": as})
}

// intelExplain is GET /v1/intelligence/explain/{id}: the deterministic explanation of a
// deposit, and with ?rephrase=1 a reworded text if a model is configured.
func (s *Server) intelExplain(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "a deposit id is a positive whole number")
		return
	}
	ex, err := intelligence.Explain(r.Context(), s.Store, id)
	if errors.Is(err, lifecycle.ErrNotFound) {
		writeError(w, http.StatusNotFound, "there is no deposit "+r.PathValue("id"))
		return
	}
	if err != nil {
		s.fail(w, r, "explain the deposit", err)
		return
	}
	resp := map[string]any{"explanation": ex}
	if r.URL.Query().Get("rephrase") == "1" {
		switch rep, err := s.Assistant.Rephrase(r.Context(), ex); {
		case err == nil:
			resp["explanation"] = rep
		case errors.Is(err, assistant.ErrDisabled):
			resp["rephrase_error"] = "Rewording needs a language-model key (MANIVARD_LLM_API_KEY). The explanation below is built from the records alone."
		default:
			s.Log.Warn("rephrase failed", "err", err)
			resp["rephrase_error"] = "The model's wording was not used: " + err.Error() + ". The explanation below is built from the records alone."
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// intelAsk is POST /v1/intelligence/ask {question}.
func (s *Server) intelAsk(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Question string `json:"question"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "send JSON like {\"question\": \"...\"}")
		return
	}
	ans, err := s.Assistant.Ask(r.Context(), in.Question)
	switch {
	case errors.Is(err, assistant.ErrDisabled):
		writeError(w, http.StatusServiceUnavailable, "Questions need a language-model key. Set MANIVARD_LLM_API_KEY in .env and restart; everything else on this page works without it.")
		return
	case err != nil:
		s.Log.Warn("assistant failed", "err", err)
		writeError(w, http.StatusBadGateway, "The assistant could not answer: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

// intelTools is GET /v1/intelligence/tools: the catalogue the assistant is limited to.
func (s *Server) intelTools(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tools": tools.List()})
}
