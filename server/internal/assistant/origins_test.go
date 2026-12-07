//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// originOf is a conversation's origin and ref in the last snapshot the hub got.
func originOf(f *fakeHub, id string) (string, string) {
	for _, v := range f.lastSnapshot().Sessions {
		if v.SessionID == id {
			return v.Origin, v.OriginRef
		}
	}
	return "", ""
}

func titleIn(f *fakeHub, id string) string {
	for _, v := range f.lastSnapshot().Sessions {
		if v.SessionID == id {
			return v.Title
		}
	}
	return ""
}

// Every way the hub opens a conversation notes where it comes from (#3264): the app's own and a channel's /new are
// the user's, the rest are the hub's.
func TestOriginNotedAtStart(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Timezone: "Asia/Shanghai"}
	s := newTestService(t, f)

	app, err := s.Start(ctx, StartParams{Text: "帮我看看明天的会"})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := originOf(f, app.SessionID); o != OriginUser || app.Origin != OriginUser {
		t.Fatalf("the app's conversation: %q / %q", o, app.Origin)
	}
	ch, err := s.Start(ctx, StartParams{Text: "/new 你好", Origin: OriginChannel, OriginRef: "wechat"})
	if err != nil {
		t.Fatal(err)
	}
	if o, ref := originOf(f, ch.SessionID); o != OriginChannel || ref != "wechat" {
		t.Fatalf("a channel's /new: %q %q", o, ref)
	}
	main, err := s.Start(ctx, StartParams{Text: "早", Main: true, Origin: OriginChannel, OriginRef: "feishu"})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := originOf(f, main.SessionID); o != OriginUser {
		t.Fatalf("the main conversation is the user's whatever opened it: %q", o)
	}

	// conversation_new: spawned, of the conversation that asked.
	res := s.Tool(ctx, ToolCall{MachineID: "server", SessionID: app.SessionID, Name: "conversation_new", Arguments: json.RawMessage(`{"text":"去查一下"}`)})
	if res.IsError {
		t.Fatalf("conversation_new: %+v", res)
	}
	spawned := f.lastSend(t)
	var spawnedID string
	for _, v := range f.lastSnapshot().Sessions {
		if v.Origin == OriginSpawned {
			spawnedID = v.SessionID
			if v.OriginRef != app.SessionID {
				t.Fatalf("spawned of %q", v.OriginRef)
			}
		}
	}
	if spawnedID == "" || !strings.Contains(spawned["text"].(string), "去查一下") {
		t.Fatalf("no spawned conversation: %+v", f.lastSnapshot().Sessions)
	}

	// A scheduled task: task, of the task, titled after it at once.
	setTasks(s, schedule.Task{ID: "r", Title: "早报", Prompt: "给我今天的早报", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true})
	run, err := runNow(t, s, "r")
	if err != nil {
		t.Fatal(err)
	}
	if o, ref := originOf(f, run.SessionID); o != OriginTask || ref != "r" {
		t.Fatalf("a task's conversation: %q %q", o, ref)
	}
	if got := titleIn(f, run.SessionID); !strings.HasSuffix(got, " | 定时 | 早报") {
		t.Fatalf("a task's title: %q", got)
	}
}

// A plugin's request opens an extension's conversation; on lark.agent's model it is a Feishu /agent. An app's
// request is the user's whatever header it sends.
func TestOriginOfARequest(t *testing.T) {
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server"}
	s := newTestService(t, f)
	post := func(role, ext, purpose string) string {
		t.Helper()
		body := `{"prompt":"看看这个群在聊什么"`
		if purpose != "" {
			body += `,"purpose":"` + purpose + `"`
		}
		r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations", strings.NewReader(body+"}"))
		if role != "" {
			r.Header.Set(RoleHeader, role)
		}
		if ext != "" {
			r.Header.Set(ExtensionHeader, ext)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var out struct {
			Session proto.Session `json:"session"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.Session.SessionID
	}
	for _, c := range []struct{ role, ext, purpose, origin, ref string }{
		{"", "", "", OriginUser, ""},
		{"full", "larkext", "", OriginUser, ""},
		{"extension", "larkext", "lark.agent", OriginLarkAgent, "larkext"},
		{"extension", "github", "", OriginExtension, "github"},
	} {
		id := post(c.role, c.ext, c.purpose)
		if o, ref := originOf(f, id); o != c.origin || ref != c.ref {
			t.Errorf("%+v: %q %q", c, o, ref)
		}
	}
}

// The AI twin's conversation is the inbox's, of its item, and named after the item from the start instead of its
// prompt's first line (the sidebar's "This is an item from the inbox; as…").
func TestInboxAgentOriginAndTitle(t *testing.T) {
	h := agentHub(t)
	h.enableTwin()
	it := actionItem("lark:f1:11", time.Now())
	it.Title = "张三问 1013 合了吗"
	it.Agent = &InboxAgent{State: AgentQueued, Task: "查 1013 是否合入"}
	h.Service.inbox.items[it.ID] = it
	h.Service.startInboxAgents(context.Background(), InboxAgentConfig{Enabled: true})
	id := it.Agent.SessionID
	if o, ref := originOf(h.f, id); o != OriginInbox || ref != it.ID {
		t.Fatalf("origin %q %q", o, ref)
	}
	if got := titleIn(h.f, id); !strings.HasSuffix(got, " | 收件箱 | 张三问 1013 合了吗") {
		t.Fatalf("title %q", got)
	}
	for _, v := range h.f.lastSnapshot().Sessions {
		if v.SessionID == id && !v.Archived {
			t.Fatal("a new Inbox handling chat must stay out of the default conversation lists")
		}
	}
}

func TestGuessOrigin(t *testing.T) {
	relay := prompts.RenderRelay(prompts.Relay{FromID: "abcd-1234", FromTitle: "1105 | 研究 | 竞品", Tool: "conversation_new", Hop: 1, MaxHops: 3, Text: "去查"})
	ev := originEvidence{inbox: map[string]*InboxItem{"in": {ID: "mail:1"}}, tasks: map[string]string{"run": "morning"}}
	for _, c := range []struct {
		id, title, by, origin, ref string
	}{
		{"in", "随便什么", "", OriginInbox, "mail:1"},
		{"run", "随便什么", "", OriginTask, "morning"},
		{"x", "1101 | 定时 | 早报", titleByTask, OriginTask, ""},
		{"x", "1101 | 收件箱 | 张三", titleByInbox, OriginInbox, ""},
		{"x", "这是收件箱里的一件事，你作为我的 AI 分身先处理它…", "", OriginInbox, ""},
		{"x", inboxProcessingPrompt("t1", "这是收件箱里的一件事，你作为我的 AI 分身先处理它…"), "", OriginInbox, ""},
		{"x", prompts.ProtectUserMessage(inboxProcessingPrompt("t1", "这是收件箱里的一件事，你作为我的 AI 分身先处理它…")), "", OriginUser, ""},
		{"x", prompts.MessageSourceText("这是收件箱里的一件事，你作为我的 AI 分身先处理它…", &proto.MessageSource{Kind: proto.SourceNotice, Title: "Persona"}), "", OriginUser, ""},
		{"x", prompts.MessageSourceText(`<persona-context kind="context">nested</persona-context>`+"\n这是收件箱里的一件事", inboxProcessingSource()), "", OriginUser, ""},
		{"x", prompts.MessageSourceText(prompts.RenderRelay(prompts.Relay{FromID: "abcd-1234", FromTitle: "1105 | 研究 | 竞品", Tool: "conversation_new", Hop: 1, MaxHops: 3, Text: "这是收件箱里的一件事"}), &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "abcd-1234", Title: "1105 | 研究 | 竞品"}), "", OriginUser, ""},
		{"x", "⏰ 早报（定时任务）", "", OriginTask, ""},
		{"x", relay, titleAuto, OriginSpawned, "abcd-1234"},
		{"x", `<persona-context kind="instructions" title="给 Agent 的说明">` + "\n我在飞书「群」里用 /agent 叫你。", titleAuto, OriginLarkAgent, ""},
		{"x", "帮我看看明天的会", titleAuto, OriginUser, ""},
		{"x", "", "", OriginUser, ""},
	} {
		if o, ref := guessOrigin(c.id, c.title, c.by, ev); o != c.origin || ref != c.ref {
			t.Errorf("guessOrigin(%q, %q, %q) = %q %q", c.id, c.title, c.by, o, ref)
		}
	}
}

// The backfill fills what has no origin yet from what the hub still knows, never touches one the start noted, and
// can run again: nothing changes the second time, and a redo never takes one back to the user's.
func TestBackfillOrigins(t *testing.T) {
	ctx := context.Background()
	h := agentHub(t)
	f := h.f
	setSettings(t, h.Service, func(v *Settings) { v.MachineID, v.Main = "server", "main" })
	dir := "/home/me/.persona/assistant"
	it := actionItem("mail:1", time.Now())
	it.Title, it.Agent = "李四的周报", &InboxAgent{State: AgentDrafted, SessionID: "old-inbox"}
	h.Service.inbox.items[it.ID] = it
	setTasks(h.Service, schedule.Task{ID: "r", Title: "早报", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, RunSessionID: "old-task"})

	started, err := h.Service.Start(ctx, StartParams{Text: "x", Origin: OriginExtension, OriginRef: "github"})
	if err != nil {
		t.Fatal(err)
	}
	relay := prompts.RenderRelay(prompts.Relay{FromID: "main", FromTitle: "主对话", Tool: "conversation_new", Hop: 1, MaxHops: 3, Text: "去查"})
	h.Service.titleNew("server", "old-spawned", time.Now())
	f.setItems(proto.Item{Role: "user", Kind: proto.KindText, Text: relay})
	list := []proto.Session{
		{SessionID: "main", Cwd: dir, Title: "早"},
		{SessionID: "old-inbox", Cwd: dir, Title: "这是收件箱里的一件事，你作为我的 AI 分身先处理它…"},
		{SessionID: "old-inbox2", Cwd: dir, Title: "这是收件箱里的一件事，你作为我的 AI 分身先处理它…"},
		{SessionID: "old-task", Cwd: dir, Title: "⏰ 早报"},
		{SessionID: "old-spawned", Cwd: dir, Title: "去查"},
		{SessionID: "old-user", Cwd: dir, Title: "帮我写周报"},
		{SessionID: started.SessionID, Cwd: dir, Title: "x"},
		{SessionID: "agent", Cwd: "/home/me/code/app", PaneID: "w1:p1", Title: "这是收件箱里的一件事"}, // not an assistant conversation
	}
	res, err := h.Service.backfillOrigins(ctx, "server", list, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"main": {OriginUser, ""}, "old-inbox": {OriginInbox, "mail:1"}, "old-inbox2": {OriginInbox, ""}, "old-task": {OriginTask, "r"},
		"old-spawned": {OriginSpawned, "main"}, "old-user": {OriginUser, ""}, started.SessionID: {OriginExtension, "github"},
	}
	for id, w := range want {
		if o, ref := originOf(f, id); o != w[0] || ref != w[1] {
			t.Errorf("%s: %q %q, want %v", id, o, ref, w)
		}
	}
	if o, _ := originOf(f, "agent"); o != "" {
		t.Errorf("an agent got an origin: %q", o)
	}
	if res.Checked != 6 || res.Filled[OriginInbox] != 2 || res.Filled[OriginUser] != 2 {
		t.Errorf("result %+v", res)
	}
	if got := titleIn(f, "old-inbox"); !strings.HasSuffix(got, " | 收件箱 | 李四的周报") {
		t.Errorf("the AI 分身's old conversation is named after its item: %q", got)
	}

	again, err := h.Service.backfillOrigins(ctx, "server", list, false)
	if err != nil || again.Checked != 0 || len(again.Filled) != 0 {
		t.Fatalf("a second run: %+v %v", again, err)
	}
	// A redo over the hub's decorated list (titles over the first messages, the item forgotten) keeps what it found.
	delete(h.Service.inbox.items, it.ID)
	f.setItems()
	decorated := []proto.Session{{SessionID: "old-spawned", Cwd: dir, Assistant: true, Title: "1105 | 研究 | 竞品"},
		{SessionID: "old-inbox", Cwd: dir, Assistant: true, Title: "1105 | 收件箱 | 李四的周报"}}
	if _, err := h.Service.backfillOrigins(ctx, "server", decorated, true); err != nil {
		t.Fatal(err)
	}
	if o, _ := originOf(f, "old-spawned"); o != OriginSpawned {
		t.Errorf("redo took it back: %q", o)
	}
	if o, _ := originOf(f, "old-inbox"); o != OriginInbox {
		t.Errorf("redo: %q", o)
	}
}

// The route runs the backfill on the assistant's machine's list, for a full device only.
func TestBackfillRoute(t *testing.T) {
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server"}
	f.sessions["server"] = []proto.Session{{SessionID: "old", Cwd: "/home/me/.persona/assistant", Title: "⏰ 早报"}}
	s := newTestService(t, f)
	call := func(role string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/origins/backfill", strings.NewReader(`{}`))
		if role != "" {
			r.Header.Set(RoleHeader, role)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := call("extension"); w.Code != http.StatusForbidden {
		t.Fatalf("an extension ran it: %d", w.Code)
	}
	w := call("")
	var res BackfillResult
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != http.StatusOK || res.Filled[OriginTask] != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if o, _ := originOf(f, "old"); o != OriginTask {
		t.Fatalf("origin %q", o)
	}
}

// The lists the manager decorates for the apps carry the origin of the assistant's conversations (fleet_sessions.go),
// and a new origin is a change of the machine's list.
func TestFleetListsOrigins(t *testing.T) {
	ft := newFleetTestNoStore(t)
	s := ft.s
	ft.d.add("server", "服务器")
	ft.d.setSessions("server", []proto.Session{
		{SessionID: "conv-0001", Cwd: "/home/me/.persona/assistant", Title: "这是收件箱里的一件事", Status: proto.StatusDone},
		{SessionID: "agent-0001", Cwd: "/home/me/code/app", PaneID: "w1:p1", Title: "修登录", Status: proto.StatusDone},
	})
	view := SessionView{MachineID: "server", SessionID: "conv-0001", Origin: OriginInbox, OriginRef: "mail:1"}
	s.fleetTakeSnapshot(Snapshot{Sessions: []SessionView{view}})
	if c := listed(t, s, "server", "conv-0001"); c.Origin != OriginInbox || c.OriginRef != "mail:1" {
		t.Fatalf("the conversation: %q %q", c.Origin, c.OriginRef)
	}
	if c := listed(t, s, "server", "agent-0001"); c.Origin != "" {
		t.Fatalf("an agent has no origin: %q", c.Origin)
	}
	old := map[string]SessionView{"conv-0001": {MachineID: "server", SessionID: "conv-0001"}}
	if got := changedMachines(old, map[string]SessionView{"conv-0001": view}); len(got) != 1 || got[0] != "server" {
		t.Fatalf("changed: %v", got)
	}
}

// On Postgres (the test database): the backfill's origins are saved, read back by an assistant started afresh (a
// restart), and running it again there changes nothing.
func TestBackfillOriginsOnPostgres(t *testing.T) {
	store := scheduleStore(t)
	ctx := context.Background()
	if err := store.PutSetting(ctx, originsKey, nil); err != nil {
		t.Fatal(err)
	}
	dir := "/home/me/.persona/assistant"
	list := []proto.Session{
		{SessionID: "pg-inbox", Cwd: dir, Title: "这是收件箱里的一件事，你作为我的 AI 分身先处理它…"},
		{SessionID: "pg-task", Cwd: dir, Title: "⏰ 早报（定时任务）"},
		{SessionID: "pg-user", Cwd: dir, Title: "帮我写周报"},
	}
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server"}
	s := newServiceOn(t, f, store)
	res, err := s.backfillOrigins(ctx, "server", list, false)
	if err != nil || res.Checked != 3 || res.Filled[OriginInbox] != 1 || res.Filled[OriginTask] != 1 || res.Filled[OriginUser] != 1 {
		t.Fatalf("first run: %+v %v", res, err)
	}

	var saved map[string]*convOrigin
	if _, err := store.Setting(ctx, originsKey, &saved); err != nil || saved["pg-inbox"] == nil || saved["pg-inbox"].Origin != OriginInbox || saved["pg-inbox"].By != originByBackfill {
		t.Fatalf("saved: %+v %v", saved, err)
	}

	f2 := newFakeHub().withMachine()
	f2.settings = &Settings{MachineID: "server"}
	again := newServiceOn(t, f2, store)
	if res, err = again.backfillOrigins(ctx, "server", list, false); err != nil || res.Checked != 0 || len(res.Filled) != 0 {
		t.Fatalf("after a restart: %+v %v", res, err)
	}
	if res, err = again.backfillOrigins(ctx, "server", list, true); err != nil || len(res.Filled) != 0 {
		t.Fatalf("a redo: %+v %v", res, err)
	}
	again.publish(ctx)
	if o, _ := originOf(f2, "pg-task"); o != OriginTask {
		t.Fatalf("read back: %q", o)
	}
}

// The hub's snapshot says which extension's token opened a conversation, noted when it opened and from the hub's
// headers only: none for the main conversation an extension opens, one the owner makes main later (for good, also
// once main moves on), a conversation the hub's features or a channel start (whatever their origin's ref), a bus
// caller naming one, a request whose role is not an extension's, or a conversation noted before opened_by was (it is
// never backfilled).
func TestOpenedByIsTheExtensionThatAsked(t *testing.T) {
	ctx, f := context.Background(), newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server"}
	s := newTestService(t, f)
	openedBy := func(id string) string {
		t.Helper()
		for _, v := range f.lastSnapshot().Sessions {
			if v.SessionID == id {
				return v.OpenedBy
			}
		}
		t.Fatalf("%s is not in the snapshot", id)
		return ""
	}
	open := func(role, body string) proto.Session {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations", strings.NewReader(body))
		r.Header.Set(RoleHeader, role)
		r.Header.Set(ExtensionHeader, "example-notes")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var out struct {
			Session proto.Session `json:"session"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return out.Session
	}
	c := open("extension", `{"prompt":"x"}`)
	if got := openedBy(c.SessionID); got != "example-notes" || c.OpenedBy != "example-notes" {
		t.Fatalf("an extension's request: %q, answered %q", got, c.OpenedBy)
	}
	if c := open("full", `{"prompt":"x"}`); openedBy(c.SessionID) != "" || c.OpenedBy != "" {
		t.Fatalf("an app's request naming an extension: %+v", c)
	}
	if c := open("extension", `{"prompt":"x","main":true}`); openedBy(c.SessionID) != "" || c.OpenedBy != "" {
		t.Fatalf("the main conversation: %+v", c)
	}
	put := func(body string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(body))
		r.Header.Set(RoleHeader, "full")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", body, w.Code, w.Body)
		}
	}
	adopted := open("extension", `{"prompt":"x"}`)
	put(`{"main":"` + adopted.SessionID + `"}`)
	if got := openedBy(adopted.SessionID); got != "" || s.settings(ctx).Main != adopted.SessionID {
		t.Fatalf("a conversation the owner makes main keeps its opener: %q", got)
	}
	put(`{"main":"-"}`)
	if got := openedBy(adopted.SessionID); got != "" {
		t.Fatalf("once main moved on: %q", got)
	}
	if got := openedBy(c.SessionID); got != "example-notes" {
		t.Fatalf("another conversation of the extension: %q", got)
	}

	var fromBus StartParams
	if err := json.Unmarshal([]byte(`{"text":"v","origin":"extension","origin_ref":"example-notes","opened_by":"example-notes"}`), &fromBus); err != nil {
		t.Fatal(err)
	}
	for _, p := range []StartParams{{Text: "y"}, {Text: "/new z", Origin: OriginChannel, OriginRef: "example-chat"}, fromBus} {
		c, err := s.Start(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		if got := openedBy(c.SessionID); got != "" {
			t.Fatalf("%+v: opened by %q", p, got)
		}
	}

	if err := s.store().PutSetting(ctx, originsKey, map[string]any{"old": map[string]any{"machine_id": "server",
		"origin": OriginExtension, "ref": "example-notes", "by": originByStart, "at": time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	s.origins.mu.Lock()
	s.origins.loaded = false
	s.origins.mu.Unlock()
	s.publish(ctx)
	if got := openedBy("old"); got != "" {
		t.Fatalf("noted before opened_by was: %q", got)
	}
}

func TestOriginsSkipAndPruneAgentIntroducedSessionsInAssistantDir(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Timezone: "Asia/Shanghai"}
	s := newTestService(t, f)

	assistantDir := "/home/me/.persona/assistant"
	sub := proto.Session{MachineID: "server", SessionID: "agy-subagent-1", Cwd: assistantDir + "/meridian-design", Status: proto.StatusDone}
	sub.SetAgentIntroduced(true)
	real := proto.Session{MachineID: "server", SessionID: "agy-real-1", Cwd: assistantDir, Assistant: true, Status: proto.StatusIdle}
	if isAssistantSession(&sub, assistantDir, s.id) {
		t.Fatal("agent-introduced session in assistant dir must not classify as assistant")
	}
	if s.isAssistantRow(sub) {
		t.Fatal("isAssistantRow must exclude agent-introduced sessions")
	}
	if s.assistantsConversation(ctx, "server", sub) {
		t.Fatal("assistantsConversation must exclude agent-introduced sessions")
	}

	seedBackfillUserOrigin(t, ctx, s, false, sub.SessionID)

	if _, err := s.backfillOrigins(ctx, "server", []proto.Session{sub, real}, false); err != nil {
		t.Fatalf("backfillOrigins failed: %v", err)
	}
	if origin, _ := originOf(f, sub.SessionID); origin != "" {
		t.Fatalf("stale backfilled origin for agent-introduced subagent was not pruned: origin=%q", origin)
	}
	// Different machine with a colliding session ID must not prune server's backfilled origin.
	seedBackfillUserOrigin(t, ctx, s, true, "shared-id")
	otherMachineSub := proto.Session{MachineID: "other-box", SessionID: "shared-id", Cwd: assistantDir, Status: proto.StatusDone}
	otherMachineSub.SetAgentIntroduced(true)
	if _, err := s.backfillOrigins(ctx, "other-box", []proto.Session{otherMachineSub}, false); err != nil {
		t.Fatalf("backfillOrigins other-box failed: %v", err)
	}
	s.origins.mu.Lock()
	kept := s.origins.m["shared-id"]
	s.origins.mu.Unlock()
	if kept == nil || kept.Origin != OriginUser || kept.MachineID != "server" {
		t.Fatalf("colliding session id on other machine pruned server origin: got %+v", kept)
	}

	if origin, _ := originOf(f, real.SessionID); origin != OriginUser {
		t.Fatalf("real assistant conversation origin = %q, want %q", origin, OriginUser)
	}
}

type failPutSettingStore struct {
	*memStore
	mu   sync.Mutex
	fail map[string]error
}

func (f *failPutSettingStore) PutSetting(ctx context.Context, key string, val any) error {
	f.mu.Lock()
	err := f.fail[key]
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.memStore.PutSetting(ctx, key, val)
}

func TestBackfillOriginsRollsBackOnSaveError(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Timezone: "Asia/Shanghai"}
	st := &failPutSettingStore{memStore: &memStore{}, fail: map[string]error{}}
	s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t)}))

	const assistantDir = "/tmp/persona-assistant-rollback"
	sub := proto.Session{MachineID: "server", SessionID: "sub-1", Cwd: assistantDir, Status: proto.StatusDone}
	sub.SetAgentIntroduced(true)
	real := proto.Session{MachineID: "server", SessionID: "real-1", Title: "Real Chat", Cwd: assistantDir, Assistant: true, Status: proto.StatusDone}

	seedBackfillUserOrigin(t, ctx, s, true, sub.SessionID)

	saveErr := errors.New("db write failed")
	st.mu.Lock()
	st.fail[originsKey] = saveErr
	st.mu.Unlock()

	// Prune-only branch (todo == 0): must restore pruned entry and checked state on error.
	if _, err := s.backfillOrigins(ctx, "server", []proto.Session{sub}, false); !errors.Is(err, saveErr) {
		t.Fatalf("prune-only error = %v, want %v", err, saveErr)
	}
	s.origins.mu.Lock()
	if s.origins.m[sub.SessionID] == nil || s.origins.checked[sub.SessionID] {
		s.origins.mu.Unlock()
		t.Fatalf("prune-only failure mutated memory: m=%+v checked=%v", s.origins.m[sub.SessionID], s.origins.checked[sub.SessionID])
	}
	s.origins.mu.Unlock()

	// Todo > 0 + prune branch: must restore both added and pruned entries on error, then succeed once cleared.
	if _, err := s.backfillOrigins(ctx, "server", []proto.Session{sub, real}, false); !errors.Is(err, saveErr) {
		t.Fatalf("todo+prune error = %v, want %v", err, saveErr)
	}
	s.origins.mu.Lock()
	if s.origins.m[sub.SessionID] == nil || s.origins.m[real.SessionID] != nil || s.origins.checked[real.SessionID] {
		s.origins.mu.Unlock()
		t.Fatalf("todo+prune failure mutated memory: sub=%+v real=%+v checkedReal=%v", s.origins.m[sub.SessionID], s.origins.m[real.SessionID], s.origins.checked[real.SessionID])
	}
	s.origins.mu.Unlock()

	st.mu.Lock()
	delete(st.fail, originsKey)
	st.mu.Unlock()
	if _, err := s.backfillOrigins(ctx, "server", []proto.Session{sub, real}, false); err != nil {
		t.Fatalf("retry after db recovery failed: %v", err)
	}
	s.origins.mu.Lock()
	subAfter := s.origins.m[sub.SessionID]
	realAfter := s.origins.m[real.SessionID]
	s.origins.mu.Unlock()
	if subAfter != nil || realAfter == nil || realAfter.Origin != OriginUser {
		t.Fatalf("retry state mismatch: sub=%+v real=%+v", subAfter, realAfter)
	}
}

func TestOriginsChangedQueuesConcurrentMachines(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	f.sessions["mac1"] = nil
	f.sessions["mac2"] = nil
	f.hello.Assistant.MachineID = "mac1"
	f.settings = &Settings{MachineID: "mac1", Timezone: "Asia/Shanghai"}
	s := newTestService(t, f)

	started := make(chan string, 2)
	release := make(chan struct{})
	f.readHooks.beforeCall = func(p DeviceCall) {
		if p.Device == "mac1" {
			started <- p.Device
			<-release
		}
	}

	seedBackfillUserOrigin(t, ctx, s, false)

	c1 := proto.Session{MachineID: "mac1", SessionID: "c1", Title: "hub msg", Cwd: "/a", Assistant: true, Status: proto.StatusDone}
	s.titleNew("mac1", "c1", time.Now())
	c2 := proto.Session{MachineID: "mac2", SessionID: "c2", Title: "mac2 chat", Cwd: "/a", Assistant: true, Status: proto.StatusDone}

	s.originsChanged("mac1", []proto.Session{c1})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mac1 backfill to start")
	}

	// Arriving while mac1 backfill is running must queue mac2 instead of dropping it.
	s.originsChanged("mac2", []proto.Session{c2})
	close(release)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.origins.mu.Lock()
		done := s.origins.m["c2"] != nil && !s.origins.running
		s.origins.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("queued mac2 backfill did not complete after mac1 finished")
}

func seedBackfillUserOrigin(t *testing.T, ctx context.Context, s *Service, save bool, ids ...string) {
	t.Helper()
	s.origins.mu.Lock()
	defer s.origins.mu.Unlock()
	if !s.originsLocked(ctx) {
		t.Fatal("originsLocked failed")
	}
	for _, id := range ids {
		s.origins.m[id] = &convOrigin{MachineID: "server", Origin: OriginUser, By: originByBackfill, At: time.Now().UTC()}
	}
	if save {
		if err := s.saveOriginsLocked(ctx); err != nil {
			t.Fatalf("saveOriginsLocked: %v", err)
		}
	}
}

func TestBackfillPrunesInternalSubagentNotice(t *testing.T) {
	ctx, f := context.Background(), newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Timezone: "Asia/Shanghai"}
	items := map[string][]proto.Item{
		"agy-live": {{Seq: 1, Role: "system", Kind: proto.KindNotice, Text: "子 Agent · Explore"}},
		"agy-sub":  {{Seq: 1, Role: "system", Kind: proto.KindNotice, Text: "子 Agent · Research"}},
		"agy-user": {{Seq: 1, Role: "user", Kind: proto.KindText, Text: "帮我看下日志"}},
	}
	f.answerNode(DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
		var p struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(raw, &p)
		return map[string]any{"items": items[p.SessionID]}, nil
	})
	s := newTestService(t, f)
	seedBackfillUserOrigin(t, ctx, s, true, "agy-sub", "agy-user")
	live := []proto.Session{{MachineID: "server", SessionID: "agy-live", Cwd: "/home/me/.persona/assistant", Assistant: true, Status: proto.StatusDone}}
	for _, redo := range []bool{false, true} {
		if _, err := s.backfillOrigins(ctx, "server", live, redo); err != nil {
			t.Fatalf("backfillOrigins(%v): %v", redo, err)
		}
	}
	for _, tc := range []struct{ id, want string }{{"agy-live", OriginSubagent}, {"agy-sub", OriginSubagent}, {"agy-user", OriginUser}} {
		if got, _ := originOf(f, tc.id); got != tc.want {
			t.Fatalf("%s origin = %q, want %q", tc.id, got, tc.want)
		}
	}
	views, _, _, _ := s.seedBookSessionViews(ctx, s.settings(ctx))
	s.fleet.rep.sessions = map[string]SessionView{"agy-live": *views["agy-live"]}
	decorated := s.decorateInventory("server", []proto.Session{{MachineID: "server", SessionID: "agy-live", Assistant: true, LogicalPlaceholder: true, Status: proto.StatusDone}}, true)
	if len(decorated) != 1 || !decorated[0].IsSubagent || !decorated[0].IsAgentIntroduced() || decorated[0].Origin != "" {
		t.Fatalf("decorated live subagent = %+v, want hidden subagent", decorated)
	}
	// Duplicate backfill receiving decorated rows (IsAgentIntroduced=true) must keep OriginSubagent.
	for _, redo := range []bool{false, true} {
		if _, err := s.backfillOrigins(ctx, "server", decorated, redo); err != nil {
			t.Fatalf("backfillOrigins(decorated, %v): %v", redo, err)
		}
		if got, _ := originOf(f, "agy-live"); got != OriginSubagent {
			t.Fatalf("after decorated backfill(%v), agy-live origin = %q, want %q", redo, got, OriginSubagent)
		}
	}
	// Cross-machine same session ID must not inherit another machine's OriginSubagent.
	other := s.decorateInventory("other", []proto.Session{{MachineID: "other", SessionID: "agy-live", Assistant: true, Status: proto.StatusDone}}, true)
	if len(other) != 1 || other[0].IsSubagent || other[0].IsAgentIntroduced() || other[0].Origin != "" {
		t.Fatalf("other machine row leaked OriginSubagent: %+v", other)
	}
}

func TestFleetTakeSnapshotPartialDoesNotSkipSeed(t *testing.T) {
	ctx, ft := context.Background(), newFleetTest(t)
	ft.s.originSet(ctx, "mac", "conv-1", OriginUser, "", "")
	// Restart a fresh Service on the persisted store before the first full snapshot arrives.
	restarted := New(Options{Hub: ft.f, Store: func() Store { return ft.st }, Logf: testLogf(t), Devices: ft.d})
	restarted.fleetTakeSnapshot(Snapshot{Partial: true, Sessions: []SessionView{{MachineID: "mac", SessionID: "stale"}}})
	if restarted.fleet.rep.got {
		t.Fatal("partial snapshot set rep.got=true")
	}
	restarted.seedFleetSessionViews(ctx)
	restarted.fleet.rep.mu.RLock()
	v, ok, complete := restarted.fleet.rep.sessions["conv-1"], restarted.fleet.rep.sessions["conv-1"].SessionID != "", restarted.fleet.rep.seedComplete
	restarted.fleet.rep.mu.RUnlock()
	if !complete || !ok || v.Origin != OriginUser {
		t.Fatalf("seed after partial snapshot = complete=%v ok=%v v=%+v", complete, ok, v)
	}
}
