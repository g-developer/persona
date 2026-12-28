package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/node/compactliveness"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

const compactWorking = "• Working (3s • esc to interrupt)\n\n› Ask Codex to do anything\n\n  gpt-6 xhigh · /tmp/proj\n"

type compactTestHost struct {
	bareHost
	screen string
	err    error
}

func (h *compactTestHost) Read(context.Context, host.PaneRef, host.ReadOpts) (string, error) {
	return h.screen, h.err
}

func newCompactTestNode(screen string, err error) (*Node, *compactTestHost) {
	h := &compactTestHost{bareHost: bareHost{kind: host.Herdr}, screen: screen, err: err}
	a := host.Agent{Agent: "codex", PaneID: "w1:p1", AgentStatus: proto.StatusIdle}
	return &Node{
		hosts:   host.NewRegistry(h),
		agents:  map[string]host.Agent{"s1": a},
		paths:   map[string]string{},
		metas:   map[string]quickMeta{},
		bgScans: map[string]*bgScan{},
	}, h
}

func TestCompactLivenessLiveScreenNotQuit(t *testing.T) {
	for _, text := range []string{cxReady, compactWorking} {
		n, _ := newCompactTestNode(text, nil)
		delete(n.agents, "s1")
		if compactliveness.NewTracker(1).Observe(n.compactLivenessObservation(t.Context(), "s1", "w1:p1", false)) {
			t.Fatalf("live screen counted as exit: %q", text)
		}
	}
}

func TestCompactLivenessTerminalConfirmed(t *testing.T) {
	transient := errors.New("socket busy")
	for _, err := range []error{&herdr.Error{Code: "pane_not_found"}, host.ErrNotRunning, errTerminalFinished, transient} {
		n, _ := newCompactTestNode("", err)
		delete(n.agents, "s1")
		obs := n.compactLivenessObservation(t.Context(), "s1", "w1:p1", false)
		if gone := compactliveness.NewTracker(4).Observe(obs); gone != (err != transient) {
			t.Fatalf("read error %v: gone = %v", err, gone)
		}
	}
}

func TestCompactTurnCollisionFromRollout(t *testing.T) {
	for _, age := range []time.Duration{0, 2 * time.Minute} {
		dir, at := t.TempDir(), time.Now().Add(-age)
		start := `{"timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","type":"event_msg","payload":{"type":"task_started","turn_id":"t1","turn_attribution":{"turn_trigger":"goal"}}}`
		p := writeCodexTestRollout(t, dir, "s1", dir, "codex-tui", nil, at, start)
		n := &Node{home: dir, paths: map[string]string{}, metas: map[string]quickMeta{}, bgScans: map[string]*bgScan{}}
		n.setPath("s1", p)
		if n.compactRolloutFresh(t.Context(), "s1") != (age == 0) || n.compactTurnCollisionNow(t.Context(), "s1", "") != (age == 0) {
			t.Fatalf("unexpected freshness or collision for open turn aged %s", age)
		}
	}
}

func TestCompactLockedDefersActiveTurnWithoutTyping(t *testing.T) {
	n, _ := newCompactTestNode(cxReady, nil)
	setAgentStatus(n, "s1", proto.StatusWorking)
	if err := n.compactLocked(t.Context(), "s1"); !errors.Is(err, errCompactTurnActive) {
		t.Fatalf("compactLocked with an active turn = %v, want errCompactTurnActive", err)
	}
}

func TestClassifyCompactFailure(t *testing.T) {
	if classifyCompactFailure(errCompactTurnActive) != compactFailureHoldTurn ||
		classifyCompactFailure(errors.New("no compaction record within 10m0s")) != compactFailureOther {
		t.Fatal("only a turn collision should defer delivery")
	}
}

func TestWaitTurnEndUsesCollisionEvidence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := newCompactTestNode("", nil) // Only the agent row knows the pane.
		h := &readinessFrames{stateless: stateless{screenHost{bareHost: bareHost{kind: host.Herdr}}}, frames: []string{compactWorking, cxReady}}
		n.hosts = host.NewRegistry(h)
		start := time.Now()
		if err := n.waitTurnEnd(t.Context(), "s1"); err != nil || time.Since(start) != compactPoll || len(h.reads) != 2 {
			t.Fatalf("wait = %v in %s, want one poll between working and ready, reads %v", err, time.Since(start), h.reads)
		}
	})
}

func TestCodexComposerReadyConfirmedExitKeepsQuitClass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := newCompactTestNode("", &herdr.Error{Code: "pane_not_found"})
		done := make(chan error, 1)
		go func() { done <- n.codexComposerReady(t.Context(), "s1") }()
		synctest.Wait()
		n.mu.Lock()
		delete(n.agents, "s1")
		n.mu.Unlock()
		if err := <-done; !errors.As(err, new(*compactConfirmedQuitError)) || classifyCompactFailure(err) != compactFailureQuit {
			t.Fatalf("expected a confirmed quit, got %T: %v", err, err)
		}
	})
}

func TestSendAfterTurnReleasesInputDuringRetryWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, h := newCompactTestNode("", nil)
		p := filepath.Join(t.TempDir(), "s1.jsonl")
		st := statFile(t, p, "")
		n.setPath("s1", p)
		n.metas = map[string]quickMeta{p: {mtime: st.ModTime(), contextTokens: 99000, contextWindow: 100000}}
		done := make(chan time.Time, 1)
		go func() { n.sendAfterTurn("s1", "held", nil, sendOpts{}); done <- time.Now() }()
		synctest.Wait() // The attempt owns input while waiting for the composer.
		if release, ok := n.execution().Writes().TryTake("s1"); ok {
			release()
			t.Error("attempt did not reserve input")
		}
		h.screen = cxReady
		setAgentStatus(n, "s1", proto.StatusWorking)
		retry := <-time.After(compactPoll)
		synctest.Wait() // The collision has sent the holder back to waitTurnEnd.
		release, ok := n.execution().Writes().TryTake("s1")
		n.mu.Lock()
		delete(n.agents, "s1")
		n.mu.Unlock()
		if end := <-done; !ok || !end.After(retry) {
			t.Fatalf("input available = %t at %v, holder ended at %v", ok, retry, end)
		}
		release()
	})
}

// compactTypingHost records a compaction in the transcript when /compact is typed.
type compactTypingHost struct {
	compactTestHost
	transcript string
}

func (h *compactTypingHost) Prompt(_ context.Context, _ host.PaneRef, text string) error {
	if text != "/compact" {
		return nil
	}
	return os.WriteFile(h.transcript, []byte(`{"type":"compacted","payload":{"message":""}}`+"\n"), 0o600)
}

// A message that goes in after a compaction is reported as it goes in, before it is written: held behind a turn
// (the held loop's attempt), or behind the compaction's own turn when it goes in at once. The manager gives its mark
// to the next turn, whatever turns ran first (autonomy/taint).
func TestAHeldMessageIsReportedBeforeItGoesIn(t *testing.T) {
	n := codexTestNode(t)
	hub := withFakeHub(t, n)
	_ = n.compactThenSend(t.Context(), "held-s1", "held", nil, sendOpts{ClientMsgID: "c-held"}, false) // no Agent runs it
	c, _ := newCompactTestNode(cxReady, nil)
	h := &compactTypingHost{compactTestHost: compactTestHost{bareHost: bareHost{kind: host.Herdr}, screen: cxReady}}
	h.transcript = filepath.Join(t.TempDir(), "s1.jsonl")
	c.hosts, c.peer, c.logger = host.NewRegistry(h), n.peer, n.logger
	c.setPath("s1", h.transcript)
	c.metas = map[string]quickMeta{h.transcript: {mtime: statFile(t, h.transcript, "").ModTime(), contextTokens: 99000, contextWindow: 100000}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	err := c.compactThenSend(ctx, "s1", "inline", nil, sendOpts{ClientMsgID: "c-inline"}, true)
	cliWait(t, "the held message's report", func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return slices.Contains(hub.byEvent["session.turn"], `{"session_id":"held-s1","client_msg_id":"c-held","held":true}`) &&
			slices.Contains(hub.byEvent["session.turn"], `{"session_id":"s1","client_msg_id":"c-inline","held":true}`)
	})
	if err != nil {
		t.Fatalf("the message after the compaction: %v", err)
	}
}

type compactClaudePromptHost struct {
	compactTestHost
	mu       sync.Mutex
	prompts  []string
	onPrompt func(text string) error
}

func (h *compactClaudePromptHost) Prompt(_ context.Context, _ host.PaneRef, text string) error {
	h.mu.Lock()
	h.prompts = append(h.prompts, text)
	fn := h.onPrompt
	h.mu.Unlock()
	if fn != nil {
		return fn(text)
	}
	return nil
}

func (h *compactClaudePromptHost) sent() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.prompts)
}

func TestCompactClaudeDoesNotUseCodexScreenForLivenessOrCollision(t *testing.T) {
	claudeIdle := "────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
	claudeCompacting := "✻ Compacting conversation… (4s · esc to interrupt)\n────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt\n"

	dir := t.TempDir()
	transcriptPath := filepath.Join(dir, "s-claude.jsonl")
	_ = statFile(t, transcriptPath, `{"type":"user","uuid":"u1","timestamp":"2026-12-28T09:50:00Z","message":{"role":"user","content":"hi"}}`+"\n")

	n := codexTestNode(t)
	h := &compactTestHost{bareHost: bareHost{kind: host.Herdr}, screen: claudeIdle}
	n.hosts = host.NewRegistry(h)
	n.agents = map[string]host.Agent{"s1": {Agent: "claude", PaneID: "w1:p1", AgentStatus: proto.StatusIdle}}
	n.setPath("s1", transcriptPath)

	// Claude idle screen is not recognized by Codex's screen.ReadCodex, so Codex-only liveness would false-negative.
	n.mu.Lock()
	delete(n.agents, "s1")
	n.mu.Unlock()
	if compactliveness.NewTracker(1).Observe(n.compactLivenessObservation(t.Context(), "s1", "w1:p1", false)) {
		t.Fatal("Claude idle screen counted as exit due to Codex screen heuristic")
	}

	// Claude spinner / esc-to-interrupt must trigger turn collision even when host status lags as Idle.
	n.mu.Lock()
	n.agents["s1"] = host.Agent{Agent: "claude", PaneID: "w1:p1", AgentStatus: proto.StatusIdle}
	n.mu.Unlock()
	h.screen = claudeCompacting
	if !n.compactTurnCollisionNow(t.Context(), "s1", "w1:p1") {
		t.Fatal("expected Claude compacting spinner screen to report turn collision")
	}
}

func TestCompactThenSendSkipsRedundantCompactAfterNativeClaudeCompactBoundary(t *testing.T) {
	dir := t.TempDir()
	transcriptPath := filepath.Join(dir, "s-claude.jsonl")
	now := time.Now().UTC()
	initial := strings.Join([]string{
		`{"type":"user","uuid":"u1","timestamp":"` + now.Add(-2*time.Minute).Format(time.RFC3339) + `","message":{"role":"user","content":"work"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"` + now.Add(-time.Minute).Format(time.RFC3339) + `","message":{"id":"m1","role":"assistant","usage":{"input_tokens":190000},"content":[{"type":"text","text":"done"}]}}`,
		`{"type":"system","subtype":"turn_duration","uuid":"d1","parentUuid":"a1","timestamp":"` + now.Add(-50*time.Second).Format(time.RFC3339) + `","durationMs":1000}`,
	}, "\n") + "\n"
	st := statFile(t, transcriptPath, initial)

	claudeIdle := "────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
	h := &compactClaudePromptHost{compactTestHost: compactTestHost{bareHost: bareHost{kind: host.Herdr}, screen: claudeIdle}}
	n := codexTestNode(t)
	n.hosts = host.NewRegistry(h)
	n.agents = map[string]host.Agent{"s1": {Agent: "claude", PaneID: "w1:p1", AgentStatus: proto.StatusIdle}}
	n.setPath("s1", transcriptPath)
	prev := n.metaNow(transcriptPath, st)
	if prev.contextTokens != 190000 {
		t.Fatalf("initial tokens = %d, want 190000", prev.contextTokens)
	}

	// Simulate Claude natively auto-compacting with a large summary that pushes compact_boundary out of the quick tail.
	summary := strings.Repeat("summary ", 60*1024)
	compacted := initial +
		`{"type":"system","subtype":"compact_boundary","uuid":"cb1","timestamp":"` + now.Format(time.RFC3339) + `","compactMetadata":{"trigger":"auto","preTokens":190000}}` + "\n" +
		`{"type":"user","uuid":"s1","parentUuid":"cb1","isCompactSummary":true,"timestamp":"` + now.Add(time.Second).Format(time.RFC3339) + `","message":{"role":"user","content":"` + summary + `"}}` + "\n"
	if err := os.WriteFile(transcriptPath, []byte(compacted), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := n.compactThenSend(t.Context(), "s1", "follow up", nil, sendOpts{}, true); err != nil {
		t.Fatalf("compactThenSend failed: %v", err)
	}
	got := h.sent()
	if slices.Contains(got, "/compact") || len(got) != 1 || got[0] != "follow up" {
		t.Fatalf("expected only the follow-up message without redundant /compact, got %v", got)
	}
}

func TestCompactHeldSendsSerializedFIFO(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		transcriptPath := filepath.Join(dir, "s1.jsonl")
		now := time.Now().UTC()
		initial := `{"type":"user","uuid":"u1","timestamp":"` + now.Add(-time.Minute).Format(time.RFC3339) + `","message":{"role":"user","content":"hi"}}` + "\n"
		st := statFile(t, transcriptPath, initial)
		claudeIdle := "────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"

		var mu sync.Mutex
		inFlight := 0
		maxInFlight := 0
		var delivered []string
		h := &compactClaudePromptHost{
			compactTestHost: compactTestHost{bareHost: bareHost{kind: host.Herdr}, screen: claudeIdle},
			onPrompt: func(text string) error {
				if text == "/compact" {
					return os.WriteFile(transcriptPath, []byte(initial+`{"type":"system","subtype":"compact_boundary","uuid":"cb1","timestamp":"`+time.Now().UTC().Format(time.RFC3339)+`"}`+"\n"), 0o600)
				}
				mu.Lock()
				inFlight++
				if inFlight > maxInFlight {
					maxInFlight = inFlight
				}
				delivered = append(delivered, text)
				mu.Unlock()
				time.Sleep(200 * time.Millisecond)
				mu.Lock()
				inFlight--
				mu.Unlock()
				return nil
			},
		}
		n := &Node{
			hosts:   host.NewRegistry(h),
			agents:  map[string]host.Agent{"s1": {Agent: "claude", PaneID: "w1:p1", AgentStatus: proto.StatusWorking}},
			paths:   map[string]string{"s1": transcriptPath},
			metas:   map[string]quickMeta{transcriptPath: {mtime: st.ModTime(), contextTokens: 190000, contextWindow: 200000}},
			bgScans: map[string]*bgScan{},
			files:   map[string]*transcript.File{},
		}
		n.enqueueSendAfterTurn("s1", "first", nil, sendOpts{ClientMsgID: "m1"})
		n.enqueueSendAfterTurn("s1", "second", nil, sendOpts{ClientMsgID: "m2"})
		synctest.Wait()

		// Turn finishes: first must complete before second begins.
		setAgentStatus(n, "s1", proto.StatusIdle)
		for range 20 {
			time.Sleep(compactPoll)
			synctest.Wait()
			if !n.compactHeld.Pending("s1") {
				break
			}
		}

		mu.Lock()
		defer mu.Unlock()
		if maxInFlight != 1 {
			t.Fatalf("concurrent held sends ran together: maxInFlight=%d", maxInFlight)
		}
		if !slices.Equal(delivered, []string{"first", "second"}) {
			t.Fatalf("delivered order = %v, want [first second]", delivered)
		}
	})
}

func TestCompactSendAfterTurnEmitsOutcomeNotificationOnFailureAndSuccess(t *testing.T) {
	t.Run("failure", func(t *testing.T) {
		n := codexTestNode(t)
		hub := withFakeHub(t, n)
		dir := t.TempDir()
		transcriptPath := filepath.Join(dir, "s1.jsonl")
		st := statFile(t, transcriptPath, "")
		n.setPath("s1", transcriptPath)
		n.metas = map[string]quickMeta{transcriptPath: {mtime: st.ModTime(), contextTokens: 190000, contextWindow: 200000}}
		n.agents = map[string]host.Agent{"s1": {Agent: "codex", PaneID: "w1:p1", AgentStatus: proto.StatusWorking}}

		done := make(chan struct{})
		go func() {
			n.sendAfterTurn("s1", "held-msg", nil, sendOpts{ClientMsgID: "msg-fail-1"})
			close(done)
		}()
		// Stop the agent so waitTurnEnd fails after compactGoneTicks.
		n.mu.Lock()
		delete(n.agents, "s1")
		n.mu.Unlock()
		<-done

		p, ok := n.lostFirst.get("s1")
		if !ok || !strings.Contains(p.why, "stopped before its turn ended") {
			t.Fatalf("lostFirst = (%+v, %v), want stopped-before-turn-end reason", p, ok)
		}
		cliWait(t, "compact delivery failure event", func() bool {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			for _, raw := range hub.byEvent[nodeproto.EventCompactDelivery] {
				var ev nodeproto.CompactDeliveryEvent
				if json.Unmarshal([]byte(raw), &ev) == nil && ev.SessionID == "s1" && ev.ClientMsgID == "msg-fail-1" && !ev.Delivered && ev.Error != "" {
					return true
				}
			}
			return false
		})
	})

	t.Run("success", func(t *testing.T) {
		n := codexTestNode(t)
		hub := withFakeHub(t, n)
		dir := t.TempDir()
		transcriptPath := filepath.Join(dir, "s1.jsonl")
		st := statFile(t, transcriptPath, "")
		h := &compactTypingHost{
			compactTestHost: compactTestHost{bareHost: bareHost{kind: host.Herdr}, screen: cxReady},
			transcript:      transcriptPath,
		}
		n.hosts = host.NewRegistry(h)
		n.setPath("s1", transcriptPath)
		n.metas = map[string]quickMeta{transcriptPath: {mtime: st.ModTime(), contextTokens: 190000, contextWindow: 200000}}
		n.agents = map[string]host.Agent{"s1": {Agent: "codex", PaneID: "w1:p1", AgentStatus: proto.StatusIdle}}

		n.sendAfterTurn("s1", "held-ok", nil, sendOpts{ClientMsgID: "msg-ok-1"})
		if _, ok := n.lostFirst.get("s1"); ok {
			t.Fatal("lostFirst should be clear after successful sendAfterTurn")
		}
		cliWait(t, "compact delivery success event", func() bool {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			for _, raw := range hub.byEvent[nodeproto.EventCompactDelivery] {
				var ev nodeproto.CompactDeliveryEvent
				if json.Unmarshal([]byte(raw), &ev) == nil && ev.SessionID == "s1" && ev.ClientMsgID == "msg-ok-1" && ev.Delivered && ev.Error == "" {
					return true
				}
			}
			return false
		})
	})
}
