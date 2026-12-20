package runner

import (
	"testing"
)

func TestParseActivityLine(t *testing.T) {
	ev, acts := ParseActivityLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}}]}}`)
	if ev == nil || len(acts) != 1 || acts[0].Kind != "tool" {
		t.Fatalf("expected tool activity, got ev=%v acts=%+v", ev, acts)
	}

	ev, acts = ParseActivityLine(`{"type":"result","is_error":true,"api_error":"usage_limit_reached","result":"limit"}`)
	if !isLimitHit(ev) || len(acts) != 1 || acts[0].Kind != "error" {
		t.Fatalf("expected limit hit error, got ev=%+v acts=%+v", ev, acts)
	}

	if !isFinalResult(`{"type":"result","queued_turn_count":0,"subagent_stats":{"spawned":1,"completed":1,"failed":0}}`) {
		t.Fatalf("expected final result")
	}
	if isFinalResult(`{"type":"result","queued_turn_count":1}`) {
		t.Fatalf("queued turn should not be final")
	}
}

func TestActivityHubRingBufferAndPubSub(t *testing.T) {
	hub := NewActivityHub()
	for i := range maxEventsPerRun + 10 {
		hub.Publish("r1", ActivityEvent{Kind: "status", Message: string(rune('a' + i%26))})
	}
	hist := hub.Recent("r1")
	if len(hist) != maxEventsPerRun {
		t.Fatalf("expected ring buffer cap %d, got %d", maxEventsPerRun, len(hist))
	}
	_, ch, unsub := hub.SubscribeRun("r1")
	defer unsub()
	hub.Publish("r1", ActivityEvent{Kind: "result", Message: "done"})
	select {
	case ev := <-ch:
		if ev.Kind != "result" || ev.Message != "done" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	default:
		t.Fatalf("expected live event on subscriber channel")
	}
}
