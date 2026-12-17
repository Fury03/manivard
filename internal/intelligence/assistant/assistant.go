// Package assistant answers questions and rewords explanations with a language model, if
// one is configured. It is optional: with no key, Enabled is false and the rest of the
// intelligence layer is unaffected.
//
// The model sees only the fixed tool catalogue (package tools), whose tools read and never
// write, and its answer must cite records by id. Every citation is checked against what the
// tools returned; one that is not there is removed and reported, never shown as fact.
package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/intelligence"
	"github.com/Fury03/manivard/internal/intelligence/tools"
)

// ErrDisabled is returned when no language-model key is configured.
var ErrDisabled = errors.New("assistant: no language-model key is configured (set MANIVARD_LLM_API_KEY in .env)")

// DefaultModel is used when MANIVARD_LLM_MODEL is not set.
const DefaultModel = "claude-haiku-5-5"

// Client talks to the Anthropic Messages API.
type Client struct {
	Key     string
	Model   string
	BaseURL string // default https://api.anthropic.com
	HTTP    *http.Client
}

// Assistant answers over a catalogue. A nil or keyless Client disables it.
type Assistant struct {
	Cat *tools.Catalogue
	LLM *Client
	// MaxRounds bounds the tool-use loop; 0 means 6.
	MaxRounds int
}

// Enabled reports whether a key is configured.
func (a *Assistant) Enabled() bool { return a != nil && a.LLM != nil && a.LLM.Key != "" }

// Call is one tool call the model made.
type Call struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// Answer is a checked answer.
type Answer struct {
	Text string `json:"text"`
	// Cites are the records the answer cites; each was returned by a tool call.
	Cites []intelligence.Ref `json:"cites"`
	// Dropped are citations the model made that no tool returned; they are removed from Text.
	Dropped []string `json:"dropped,omitempty"`
	Calls   []Call   `json:"calls"`
}

const askSystem = `You are the read-only analyst of a deposit system. You answer only from the results of your tools.
Rules: call tools to find facts; never guess an id, amount or time; cite every claim with the record it came from, written exactly as [deposit:6], [decision:12], [entry:9], [delivery:4], [intent:int_abc] or [task:3], using only ids a tool returned.
If the tools do not show something, say that they do not. You cannot credit, hold, quarantine, refund or change anything, and you do not recommend doing it on your own authority. Keep answers short and plain.`

// Ask answers one question.
func (a *Assistant) Ask(ctx context.Context, question string) (Answer, error) {
	if !a.Enabled() {
		return Answer{}, ErrDisabled
	}
	question = strings.TrimSpace(question)
	if question == "" || len(question) > 2000 {
		return Answer{}, errors.New("assistant: a question is 1 to 2000 characters")
	}
	rounds := a.MaxRounds
	if rounds <= 0 {
		rounds = 6
	}
	var toolDefs []map[string]any
	for _, t := range tools.List() {
		toolDefs = append(toolDefs, map[string]any{"name": t.Name, "description": t.Description, "input_schema": t.Schema})
	}
	msgs := []map[string]any{{"role": "user", "content": question}}
	var calls []Call
	allowed := map[string]bool{}
	corrected := false
	for range rounds {
		resp, err := a.LLM.send(ctx, askSystem, msgs, toolDefs)
		if err != nil {
			return Answer{}, err
		}
		msgs = append(msgs, map[string]any{"role": "assistant", "content": resp.raw})
		var results []map[string]any
		var text strings.Builder
		for _, b := range resp.Content {
			switch b.Type {
			case "text":
				text.WriteString(b.Text)
			case "tool_use":
				calls = append(calls, Call{Name: b.Name, Args: b.Input})
				res, err := a.Cat.Call(ctx, b.Name, b.Input)
				body := ""
				isErr := false
				if err != nil {
					body, isErr = err.Error(), true
				} else {
					for _, c := range res.Cites {
						allowed[c] = true
					}
					j, _ := json.Marshal(res)
					body = string(j)
				}
				results = append(results, map[string]any{"type": "tool_result", "tool_use_id": b.ID, "content": body, "is_error": isErr})
			}
		}
		if len(results) > 0 {
			msgs = append(msgs, map[string]any{"role": "user", "content": results})
			continue
		}
		answer := strings.TrimSpace(text.String())
		var bad []string
		for _, c := range intelligence.Citations(answer) {
			if !allowed[c] {
				bad = append(bad, c)
			}
		}
		if len(bad) > 0 && !corrected {
			corrected = true
			msgs = append(msgs, map[string]any{"role": "user", "content": "These citations were not returned by any tool: " + strings.Join(bad, ", ") +
				". Rewrite the answer citing only records a tool returned, and drop any claim you cannot cite."})
			continue
		}
		return finish(answer, allowed, calls), nil
	}
	return Answer{}, errors.New("assistant: the model kept calling tools and gave no answer")
}

// finish removes citations no tool returned and lists the ones that remain.
func finish(text string, allowed map[string]bool, calls []Call) Answer {
	ans := Answer{Calls: calls, Cites: []intelligence.Ref{}}
	for _, c := range intelligence.Citations(text) {
		kind, id, _ := strings.Cut(c, ":")
		if allowed[c] {
			ans.Cites = append(ans.Cites, intelligence.NewRef(kind, id))
			continue
		}
		ans.Dropped = append(ans.Dropped, c)
		text = strings.ReplaceAll(text, "["+c+"]", "")
	}
	ans.Text = strings.TrimSpace(text)
	if ans.Calls == nil {
		ans.Calls = []Call{}
	}
	return ans
}

const rephraseSystem = `Reword the facts below as a short plain paragraph for an operator. Use only the facts given; add nothing, guess nothing.
Keep each citation exactly as written, such as [deposit:6], next to the sentence it supports, and write no citation that is not in the facts.`

// ErrRephraseRejected is returned when the model's wording cited a record the explanation
// does not, or dropped every citation; the deterministic explanation stands.
var ErrRephraseRejected = errors.New("assistant: the reworded explanation was rejected")

// Rephrase rewords an explanation. The result keeps the explanation's facts and cites; only
// Text changes. A rewording that cites anything the facts do not is rejected.
func (a *Assistant) Rephrase(ctx context.Context, ex intelligence.Explanation) (intelligence.Explanation, error) {
	if !a.Enabled() {
		return ex, ErrDisabled
	}
	var b strings.Builder
	for _, f := range ex.Facts {
		b.WriteString("- " + f.Text + "\n")
	}
	resp, err := a.LLM.send(ctx, rephraseSystem, []map[string]any{{"role": "user", "content": b.String()}}, nil)
	if err != nil {
		return ex, err
	}
	var out strings.Builder
	for _, blk := range resp.Content {
		if blk.Type == "text" {
			out.WriteString(blk.Text)
		}
	}
	text := strings.TrimSpace(out.String())
	cited := intelligence.Citations(text)
	if len(cited) == 0 {
		return ex, ErrRephraseRejected
	}
	for _, c := range cited {
		if !slices.Contains(ex.Cites, c) {
			return ex, fmt.Errorf("%w: it cited %s", ErrRephraseRejected, c)
		}
	}
	ex.Text, ex.Rephrased = text, true
	return ex, nil
}

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text,omitempty"`
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
}

type response struct {
	Content    []block `json:"content"`
	StopReason string  `json:"stop_reason"`
	// raw is the content array exactly as the model sent it. It goes back unchanged on the next turn,
	// because a model that thinks needs its thinking blocks (with their signatures) returned with its tool calls.
	raw json.RawMessage
}

func (c *Client) send(ctx context.Context, system string, msgs []map[string]any, toolDefs []map[string]any) (response, error) {
	model := c.Model
	if model == "" {
		model = DefaultModel
	}
	body := map[string]any{"model": model, "max_tokens": 1500, "system": system, "messages": msgs}
	if len(toolDefs) > 0 {
		body["tools"] = toolDefs
	}
	raw, _ := json.Marshal(body)
	base := c.BaseURL
	if base == "" {
		base = "https://api.anthropic.com"
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/messages", bytes.NewReader(raw))
	if err != nil {
		return response{}, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", c.Key)
	req.Header.Set("anthropic-version", "2023-06-01")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return response{}, fmt.Errorf("assistant: call the model: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode != http.StatusOK {
		// The body can name the problem (a bad key, a limit); it never contains our key.
		return response{}, fmt.Errorf("assistant: the model API answered %d: %s", res.StatusCode, truncate(string(data), 300))
	}
	var out response
	if err := json.Unmarshal(data, &out); err != nil {
		return response{}, fmt.Errorf("assistant: read the model's answer: %w", err)
	}
	var whole struct {
		Content json.RawMessage `json:"content"`
	}
	_ = json.Unmarshal(data, &whole)
	out.raw = whole.Content
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
