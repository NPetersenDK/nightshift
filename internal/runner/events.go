package runner

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Event represents a subset of Claude's stream-json events.
type Event struct {
	Type           string          `json:"type"`
	Subtype        string          `json:"subtype"`
	IsError        bool            `json:"is_error"`
	APIError       any             `json:"api_error"`
	APIErrorStatus any             `json:"api_error_status"`
	Result         json.RawMessage `json:"result"`
	Message        *struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	} `json:"message"`
	RateLimitInfo struct {
		ResetsAt       float64 `json:"resetsAt"`
		UnifiedWindows map[string]struct {
			Utilization float64 `json:"utilization"`
			ResetsAt    float64 `json:"resetsAt"`
		} `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
}

func (e Event) resultText() string {
	var s string
	if json.Unmarshal(e.Result, &s) == nil {
		return s
	}
	return ""
}

func isLimitHit(r *Event) bool {
	if r == nil || !r.IsError {
		return false
	}
	return fmt.Sprint(r.APIError) == "usage_limit_reached" || fmt.Sprint(r.APIErrorStatus) == "429"
}

func isFinalResult(line string) bool {
	if !strings.Contains(line, `"type":"result"`) {
		return false
	}
	var e struct {
		Type        string `json:"type"`
		QueuedTurns int    `json:"queued_turn_count"`
		Subagents   *struct {
			Spawned   int            `json:"spawned"`
			Completed int            `json:"completed"`
			Failed    int            `json:"failed"`
			Killed    map[string]int `json:"killed"`
		} `json:"subagent_stats"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(line)), &e) != nil || e.Type != "result" || e.QueuedTurns > 0 {
		return false
	}
	if s := e.Subagents; s != nil {
		ended := s.Completed + s.Failed
		for _, n := range s.Killed {
			ended += n
		}
		if ended < s.Spawned {
			return false
		}
	}
	return true
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// ActivityEvent is a compact live progress line kept in memory only (never stored in Table Storage).
type ActivityEvent struct {
	Seq       int64     `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	Kind      string    `json:"kind"` // status, assistant, tool, subagent, rate_limit, result, error
	Message   string    `json:"message"`
}

// TeamEvent notifies connected board SSE clients to refresh items/runs/whiteboards.
type TeamEvent struct {
	Type       string    `json:"type"` // item_updated, item_created, item_deleted, run_updated, sprint_updated, whiteboard_updated
	TeamID     string    `json:"teamId"`
	ItemNumber int64     `json:"itemNumber,omitempty"`
	RunID      string    `json:"runId,omitempty"`
	BoardID    string    `json:"boardId,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}

// ParseActivityLine turns one stdout line from the agent container into zero or more ActivityEvents
// plus an optional parsed Event.
func ParseActivityLine(line string) (*Event, []ActivityEvent) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil, nil
	}
	if !strings.HasPrefix(trimmed, "{") {
		return nil, []ActivityEvent{{Timestamp: time.Now().UTC(), Kind: "status", Message: clip(trimmed, 300)}}
	}
	var e Event
	if err := json.Unmarshal([]byte(trimmed), &e); err != nil {
		return nil, nil
	}
	now := time.Now().UTC()
	var out []ActivityEvent
	switch e.Type {
	case "system":
		if e.Subtype != "" {
			out = append(out, ActivityEvent{Timestamp: now, Kind: "status", Message: "system: " + e.Subtype})
		}
	case "assistant":
		if e.Message != nil {
			for _, c := range e.Message.Content {
				switch c.Type {
				case "text":
					if t := clip(c.Text, 240); t != "" {
						out = append(out, ActivityEvent{Timestamp: now, Kind: "assistant", Message: t})
					}
				case "tool_use":
					if c.Name == "Agent" || c.Name == "Task" {
						out = append(out, ActivityEvent{Timestamp: now, Kind: "subagent", Message: summarizeTool(c.Name, c.Input)})
					} else {
						out = append(out, ActivityEvent{Timestamp: now, Kind: "tool", Message: summarizeTool(c.Name, c.Input)})
					}
				}
			}
		}
	case "rate_limit_event":
		if e.RateLimitInfo.ResetsAt > 0 {
			out = append(out, ActivityEvent{Timestamp: now, Kind: "rate_limit", Message: fmt.Sprintf("Rate limit info (resets %s)", time.Unix(int64(e.RateLimitInfo.ResetsAt), 0).Format("15:04"))})
		}
	case "result":
		kind := "result"
		if e.IsError {
			kind = "error"
		}
		txt := clip(e.resultText(), 300)
		if txt == "" {
			if e.IsError {
				txt = fmt.Sprintf("Run failed (%v %v)", e.APIError, e.APIErrorStatus)
			} else {
				txt = "Run finished"
			}
		}
		out = append(out, ActivityEvent{Timestamp: now, Kind: kind, Message: txt})
	}
	return &e, out
}

func summarizeTool(name string, raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		for _, k := range []string{"command", "file_path", "path", "pattern", "description", "prompt"} {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return fmt.Sprintf("%s: %s", name, clip(v, 140))
			}
		}
	}
	return name
}

const (
	maxEventsPerRun = 500
	maxBufferedRuns = 200
)

type runBuffer struct {
	events  []ActivityEvent
	nextSeq int64
	updated time.Time
	subs    map[chan ActivityEvent]struct{}
}

// ActivityHub keeps bounded in-memory activity ring buffers and SSE pub/sub channels.
type ActivityHub struct {
	mu       sync.RWMutex
	runs     map[string]*runBuffer
	teamSubs map[string]map[chan TeamEvent]struct{}
}

// NewActivityHub constructs an empty ActivityHub.
func NewActivityHub() *ActivityHub {
	return &ActivityHub{
		runs:     make(map[string]*runBuffer),
		teamSubs: make(map[string]map[chan TeamEvent]struct{}),
	}
}

// Publish appends an ActivityEvent to the run's ring buffer and fans it out to subscribers.
func (h *ActivityHub) Publish(runID string, ev ActivityEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	buf := h.runs[runID]
	if buf == nil {
		if len(h.runs) >= maxBufferedRuns {
			h.evictOldestLocked()
		}
		buf = &runBuffer{subs: make(map[chan ActivityEvent]struct{})}
		h.runs[runID] = buf
	}
	buf.nextSeq++
	ev.Seq = buf.nextSeq
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	buf.updated = time.Now().UTC()
	buf.events = append(buf.events, ev)
	if len(buf.events) > maxEventsPerRun {
		buf.events = buf.events[len(buf.events)-maxEventsPerRun:]
	}
	for ch := range buf.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (h *ActivityHub) evictOldestLocked() {
	var oldestID string
	var oldestTime time.Time
	for id, b := range h.runs {
		if len(b.subs) > 0 {
			continue
		}
		if oldestID == "" || b.updated.Before(oldestTime) {
			oldestID = id
			oldestTime = b.updated
		}
	}
	if oldestID != "" {
		delete(h.runs, oldestID)
	}
}

// Recent returns a snapshot of buffered events for runID.
func (h *ActivityHub) Recent(runID string) []ActivityEvent {
	h.mu.RLock()
	defer h.mu.RUnlock()
	buf := h.runs[runID]
	if buf == nil {
		return []ActivityEvent{}
	}
	out := make([]ActivityEvent, len(buf.events))
	copy(out, buf.events)
	return out
}

// SubscribeRun returns recent events, a live channel, and an unsubscribe function.
func (h *ActivityHub) SubscribeRun(runID string) ([]ActivityEvent, <-chan ActivityEvent, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	buf := h.runs[runID]
	if buf == nil {
		buf = &runBuffer{updated: time.Now().UTC(), subs: make(map[chan ActivityEvent]struct{})}
		h.runs[runID] = buf
	}
	history := make([]ActivityEvent, len(buf.events))
	copy(history, buf.events)
	ch := make(chan ActivityEvent, 64)
	buf.subs[ch] = struct{}{}
	unsub := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if b := h.runs[runID]; b != nil {
			delete(b.subs, ch)
		}
		close(ch)
	}
	return history, ch, unsub
}

// PublishTeam notifies all board listeners for teamID.
func (h *ActivityHub) PublishTeam(ev TeamEvent) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.teamSubs[ev.TeamID] {
		select {
		case ch <- ev:
		default:
		}
	}
}

// SubscribeTeam returns a live channel of TeamEvents and an unsubscribe function.
func (h *ActivityHub) SubscribeTeam(teamID string) (<-chan TeamEvent, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.teamSubs[teamID] == nil {
		h.teamSubs[teamID] = make(map[chan TeamEvent]struct{})
	}
	ch := make(chan TeamEvent, 32)
	h.teamSubs[teamID][ch] = struct{}{}
	unsub := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if m := h.teamSubs[teamID]; m != nil {
			delete(m, ch)
		}
		close(ch)
	}
	return ch, unsub
}
