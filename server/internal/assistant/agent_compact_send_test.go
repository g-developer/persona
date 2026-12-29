//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func compactWantText(t *testing.T, label, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Fatalf("%s lacks %q: %s", label, w, got)
		}
	}
}
func compactSendAgent(t *testing.T, s *Service, args map[string]any) (string, error) {
	return runJSON(t, s, "conv1", "agent_send", args)
}
func compactAnswerSend(f *fakeHub, res any, err error) {
	f.answerNode(DeviceSessionSend, func(string, json.RawMessage) (any, error) { return res, err })
}
func compactResumeSvc(t *testing.T, c proto.Session, res any, err error) (*Service, *fakeHub) {
	s, f := newQuietService(t)
	f.setSessions("box", nearlyFull(c))
	resumingNode(f)
	if res != nil || err != nil {
		compactAnswerSend(f, res, err)
	}
	return s, f
}
func compactMustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func nearlyFull(c proto.Session) proto.Session {
	c.ContextTokens, c.ContextWindow = 190_000, 200_000
	return c
}
func sessionSendCalls(f *fakeHub) (out []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.Method == DeviceSessionSend {
			var p map[string]any
			_ = json.Unmarshal(c.Params, &p)
			out = append(out, p)
		}
	}
	return out
}
func startedBeforeSent(f *fakeHub) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.Method == DeviceSessionSend || c.Method == DeviceSessionStart {
			return c.Method == DeviceSessionStart
		}
	}
	return false
}

// The resume of a nearly full Claude Code agent is no longer refused: it is resumed without a first message, then the
// text goes through session.send with compact_if_full, which the node compacts it for first; the receipt says so.
func TestResumeOfANearlyFullAgentCompactsBeforeTheText(t *testing.T) {
	s, f := compactResumeSvc(t, stoppedBoxAgent("full0001"), map[string]any{"ok": true, "compacted": true}, nil)
	res, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "full0001", "text": "go on with the fix", "resume": true, "resume_why": "it knows the build host", "task": map[string]any{"title": "接着做"}})
	compactMustOK(t, err)
	if starts, sends := startCalls(f), sessionSendCalls(f); len(starts) != 1 || !maps.Equal(starts[0], map[string]any{"resume_session_id": "full0001", "resume_automatic": true}) || len(sends) != 1 || sends[0]["session_id"] != "full0001" || agentWords(sends[0]) != "go on with the fix" || sends[0]["compact_if_full"] != true || !startedBeforeSent(f) {
		t.Fatalf("starts=%v sends=%v", starts, sends)
	}
	compactWantText(t, "receipt", res, "Resumed full0001 on box", "nearly full (190000 of 200000 tokens)", "compacted it with its own /compact first")
}

// A compaction that fails leaves the text unsent: the refusal gives the node's reason, says the agent was resumed and
// rests with its context, and only now suggests a replacement.
func TestResumeCompactionFailureFallsBackWithTheReason(t *testing.T) {
	s, f := compactResumeSvc(t, stoppedBoxAgent("full0001"), nil, &rpc.Error{Code: proto.CodeCompactFailed, Message: "its context is nearly full (190000 of 200000 tokens) and compacting it failed: it finished /compact without compacting: Error during compaction: prompt is too long. The message was not sent"})
	_, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "full0001", "text": "go on", "resume": true, "resume_why": "needs its context", "task": map[string]any{"title": "接着做"}})
	if err == nil || len(startCalls(f)) != 1 || len(sessionSendCalls(f)) != 1 {
		t.Fatalf("err=%v started=%v sent=%v", err, startCalls(f), sessionSendCalls(f))
	}
	compactWantText(t, "refusal", err.Error(), "could not compact full0001 on box", "Error during compaction: prompt is too long", "It was resumed and runs with its context as it was", "nothing was sent", "start a replacement", "task_plan with continues", "agent_start")
}

// A runtime Persona cannot compact (pi here) keeps the old refusal for a nearly full resume, saying why.
func TestResumeOfANearlyFullAgentPersonaCannotCompactIsRefused(t *testing.T) {
	c := stoppedBoxAgent("full0001")
	c.Agent = "pi"
	s, f := compactResumeSvc(t, c, nil, nil)
	_, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "full0001", "text": "go on", "resume": true, "resume_why": "needs its context", "task": map[string]any{"title": "接着做"}})
	if err == nil || len(startCalls(f)) != 0 || len(sessionSendCalls(f)) != 0 {
		t.Fatalf("err=%v started=%v sent=%v", err, startCalls(f), sessionSendCalls(f))
	}
	compactWantText(t, "refusal", err.Error(), "pi has no compaction Persona can run", "agent_start")
}

// Only a capable Agy task gets the strict marker. Legacy runtimes keep their wire shape.
func TestSendToARunningNearlyFullAgentCompactsFirst(t *testing.T) {
	codex, acp := boxAgent("codx0002"), boxAgent("agy-0002")
	codex.Agent, codex.SourceKind, codex.Capabilities = "codex", "codex_app_server", &proto.SessionCapabilities{Read: true, Send: true, Interrupt: true}
	acp.Agent, acp.SourceKind, acp.Status, acp.StartedByPersona = "agy", proto.SourceRuntime, proto.StatusIdle, true
	acp.Capabilities = &proto.SessionCapabilities{Read: true, Send: true, IdleCompactIfFull: true}
	old := acp
	old.Capabilities = &proto.SessionCapabilities{Read: true, Send: true}
	for _, c := range []proto.Session{boxAgent("live0001"), codex, acp, old} {
		capable := c.Agent == "agy" && c.Capabilities.IdleCompactIfFull
		compact := c.Agent != "agy" || capable
		s, f := newQuietService(t)
		f.setSessions("box", nearlyFull(c))
		compactAnswerSend(f, map[string]any{"ok": true, "compacted": compact}, nil)
		res, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": c.SessionID, "text": "next step"})
		compactMustOK(t, err)
		if sends := sessionSendCalls(f); len(sends) != 1 || agentWords(sends[0]) != "next step" || (sends[0]["compact_if_full"] == true) != compact || (sends[0]["require_idle_compact"] == true) != capable {
			t.Fatalf("session.send for %s: %v", c.Agent, sends)
		}
		if strings.Contains(res, "after compacting its nearly full context with its own /compact") != compact {
			t.Fatalf("receipt: %s", res)
		}
	}
}

// Mid-turn, the node holds it behind the turn and compacts once the turn ends; the receipt says so.
func TestSendToABusyNearlyFullAgentWaitsForTheTurnThenCompacts(t *testing.T) {
	s, f := newQuietService(t)
	c := nearlyFull(boxAgent("busy0001"))
	c.Status, c.State = proto.StatusWorking, proto.StateWorking
	f.setSessions("box", c)
	compactAnswerSend(f, map[string]any{"ok": true, "queued": true, "compact_after_turn": true}, nil)
	res, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "busy0001", "text": "after this"})
	compactMustOK(t, err)
	if sends := sessionSendCalls(f); len(sends) != 1 || sends[0]["compact_if_full"] != true {
		t.Fatalf("session.send: %v", sends)
	}
	compactWantText(t, "receipt", res, "Queued for busy0001 on box", "once the turn ends it is compacted with its own /compact")
}

// Ordinary queued sends reset progress immediately because no later compact_delivery event arrives;
// compact_after_turn defers progress reset until EventCompactDelivery(Delivered=true).
func TestQueuedSendResetsProgressWhileCompactAfterTurnWaits(t *testing.T) {
	s, f := newQuietService(t)
	q1, q2 := boxAgent("queued01"), nearlyFull(boxAgent("queued02"))
	q1.Status, q1.State, q2.Status, q2.State = proto.StatusWorking, proto.StateWorking, proto.StatusWorking, proto.StateWorking
	f.setSessions("box", q1, q2)
	f.answerNode(DeviceSessionSend, func(_ string, raw json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		return map[string]any{"ok": true, "queued": true, "compact_after_turn": p["session_id"] == "queued02"}, nil
	})
	_, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "queued01", "text": "normal queued"})
	compactMustOK(t, err)
	_, err = compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "queued02", "text": "held compact"})
	compactMustOK(t, err)
	if s.lastProgressAt("box", "queued01").IsZero() || !s.lastProgressAt("box", "queued02").IsZero() {
		t.Fatalf("progress queued01=%v queued02=%v, want non-zero queued01 and zero queued02", s.lastProgressAt("box", "queued01"), s.lastProgressAt("box", "queued02"))
	}
	ev, _ := json.Marshal(nodeproto.CompactDeliveryEvent{SessionID: "queued02", ClientMsgID: "m-q2", Delivered: true})
	s.NodeEvent("box", nodeproto.EventCompactDelivery, ev)
	if s.lastProgressAt("box", "queued02").IsZero() {
		t.Fatal("compact delivery event did not reset progress")
	}
}

// A running agent's failed compaction: nothing sent, the reason, its context kept, and the replacement as the fallback.
func TestSendToARunningNearlyFullAgentWhoseCompactionFails(t *testing.T) {
	s, f := newQuietService(t)
	f.setSessions("box", nearlyFull(boxAgent("live0001")))
	compactAnswerSend(f, nil, &rpc.Error{Code: proto.CodeCompactFailed, Message: "compacting it failed: it did not start compacting within 1m30s"})
	_, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "live0001", "text": "next step"})
	if err == nil {
		t.Fatal("a failed compaction passed for a delivery")
	}
	compactWantText(t, "refusal", err.Error(), "could not compact live0001 on box", "did not start compacting", "keeps running with its context as it was", "nothing was sent", "start a replacement")
}

// Below the threshold nothing changes: a running agent's send carries no compact_if_full, and a resume still starts
// the agent with the text as its first message and sends nothing else.
func TestNotNearlyFullBehavesAsBefore(t *testing.T) {
	s, f := newQuietService(t)
	live, roomy := boxAgent("live0001"), stoppedBoxAgent("roomy001")
	live.ContextTokens, live.ContextWindow, roomy.ContextTokens, roomy.ContextWindow = 100_000, 200_000, 100_000, 200_000
	f.setSessions("box", live, roomy)
	resumingNode(f)
	res, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "live0001", "text": "next step"})
	compactMustOK(t, err)
	f.mu.Lock()
	sent := f.agentSent
	f.mu.Unlock()
	if len(sent) != 1 || sent[0]["compact_if_full"] != nil || !strings.HasPrefix(res, "Sent to live0001 on box.") {
		t.Fatalf("sent %v: %s", sent, res)
	}
	_, err = compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "roomy001", "text": "go on", "resume": true, "resume_why": "needs its context", "task": map[string]any{"title": "接着做"}})
	compactMustOK(t, err)
	if starts := startCalls(f); len(starts) != 1 || !maps.Equal(starts[0], map[string]any{"resume_session_id": "roomy001", "prompt": "go on", "resume_automatic": true}) || len(sessionSendCalls(f)) != 1 {
		t.Fatalf("starts=%v sends=%v", starts, sessionSendCalls(f))
	}
}

// A Codex thread nothing runs (codex_history: the node resumes it with codex resume in a new tab) is compacted like a
// Claude Code agent: resumed without a first message, then the text with compact_if_full. A Codex App chat is refused,
// saying why. (A stopped app-server thread, a Claude outside Persona's terminals or an identity conflict is read-only
// before any resume, as before.)
func TestResumeOfANearlyFullCodexCompactsBeforeTheText(t *testing.T) {
	c := stoppedBoxAgent("codx0001")
	c.Agent, c.SourceKind, c.ContextTokens, c.ContextWindow = "codex", "codex_history", 450000, 500000
	s, f := compactResumeSvc(t, c, map[string]any{"ok": true, "compacted": true}, nil)
	res, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "codx0001", "text": "which base does the mirror have?", "resume": true, "resume_why": "it set up the build host", "task": map[string]any{"title": "接着做"}})
	compactMustOK(t, err)
	if starts, sends := startCalls(f), sessionSendCalls(f); len(starts) != 1 || starts[0]["prompt"] != nil || len(sends) != 1 || sends[0]["compact_if_full"] != true || !startedBeforeSent(f) {
		t.Fatalf("started %v, sent %v", starts, sends)
	}
	compactWantText(t, "receipt", res, "nearly full (450000 of 500000 tokens)")

	c.SpaceKind = "codex_app"
	s, f = compactResumeSvc(t, c, nil, nil)
	_, err = compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "codx0001", "text": "go on", "resume": true, "resume_why": "needs its context", "task": map[string]any{"title": "接着做"}})
	if err == nil || len(startCalls(f)) != 0 || len(sessionSendCalls(f)) != 0 {
		t.Fatalf("err=%v started=%v sent=%v", err, startCalls(f), sessionSendCalls(f))
	}
	compactWantText(t, "refusal", err.Error(), "Codex App chat", "cannot be compacted")
}

// A Codex that quit while it was to compact (it installed its own update) is named in the refusal with the step and
// what its terminal shows, and nothing is sent (#11316).
func TestResumeCompactionSaysWhereCodexQuit(t *testing.T) {
	c := stoppedBoxAgent("codx0001")
	c.Agent, c.SourceKind, c.ContextTokens, c.ContextWindow = "codex", "codex_history", 450000, 500000
	s, _ := compactResumeSvc(t, c, nil, &rpc.Error{Code: proto.CodeCompactFailed, Message: "its context is nearly full (450000 of 500000 tokens) and compacting it failed: the agent quit after /compact was typed, before any compaction was recorded; its terminal shows:\nUpdate ran successfully! Please restart Codex.. The message was not sent", Data: json.RawMessage(`{"agent_quit":true,"delivered":"none"}`)})
	_, err := compactSendAgent(t, s, map[string]any{"machine": "box", "session_id": "codx0001", "text": "go on", "resume": true, "resume_why": "needs its context", "task": map[string]any{"title": "接着做"}})
	if err == nil || strings.Contains(err.Error(), "runs with its context") {
		t.Fatalf("refusal: %v", err)
	}
	compactWantText(t, "refusal", err.Error(), "the agent quit after /compact was typed", "Please restart Codex", "nothing was sent", "its process quit again", "compact_failed")
	_ = time.Second
}
