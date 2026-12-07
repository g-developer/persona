package assistant

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAssistantViewSelectsBeforeDecorating(t *testing.T) {
	f := newFakeHub()
	f.hello.Assistant.MachineID = "box"
	f.hello.Assistant.Machines = []string{"box"}
	f.devices = []Device{{ID: "box", Home: "/home/u"}}
	d := newFleetDevs()
	d.add("box", "Computer")
	st := newFleetMem()
	s := New(Options{Hub: f, Devices: d, Store: func() Store { return st }})
	list := []proto.Session{
		{SessionID: "main", Cwd: "/home/u/.persona/assistant", Status: proto.StatusWorking},
		{SessionID: "archived", Cwd: "/home/u/.persona/assistant", Status: proto.StatusDone},
		{SessionID: "health", Cwd: "/home/u/.persona/health", Status: proto.StatusDone},
		{SessionID: "coding", Cwd: "/code/example", Status: proto.StatusWorking},
		{SessionID: "pane", Cwd: "/home/u/.persona/assistant", PaneID: "pane-1", Status: proto.StatusDone},
	}
	d.setSessions("box", list)
	s.fleet.rep.sessions = map[string]SessionView{
		"main":     {Title: "Persona", Origin: "app"},
		"archived": {Title: "Archived conversation", Archived: true},
	}
	key := [2]string{"box", "coding"}
	s.fleet.hooked = map[[2]string]bool{key: true}
	// Publish first so both kinds of reads use the same authoritative times.
	s.publishListAtArchiveMark("box")
	full, err := s.sessions(context.Background(), "box")
	if err != nil {
		t.Fatal(err)
	}
	mark, _ := s.fleet.stateMarks.Get(key[0], key[1])
	for _, tc := range []struct {
		space    string
		archived bool
		count    int
	}{{"", false, 1}, {"", true, 2}, {SpaceHealth, false, 1}} {
		want := []proto.Session{}
		for _, row := range full {
			if row.Assistant && spaceOf(row) == tc.space && (tc.archived || !row.Archived) {
				want = append(want, row)
			}
		}
		got := s.view(context.Background(), tc.archived, tc.space).Conversations
		// Compare wire values: legacy JSON normalizes nil/empty and UTC timestamps.
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) || len(got) != tc.count {
			t.Fatalf("space=%q archived=%v: got %s, want %s", tc.space, tc.archived, gotJSON, wantJSON)
		}
		if got, _ := s.fleet.stateMarks.Get(key[0], key[1]); !reflect.DeepEqual(got, mark) || !s.fleet.hooked[key] {
			t.Fatal("a Persona-only read removed a coding session's state or hook flag")
		}
	}
	// Requests must not mutate the device layer's shared session values.
	if list[0].Title != "" || list[0].Assistant {
		t.Fatal("view decorated the source inventory in place")
	}
}

func TestAssistantViewIncludesLogicalOfflinePinnedLeaders(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	f.hello.Assistant.MachineID = "box"
	f.hello.Assistant.Machines = []string{"box"}
	f.devices = []Device{{ID: "box", Home: "/home/u"}}
	d := newFleetDevs()
	d.add("box", "Computer")
	st := newFleetMem()
	leaders := []string{
		"dir-1", "dir-2", "dir-3", "dir-4", "dir-5", "dir-6", "dir-7", "dir-8", "dir-9", "dir-archived",
	}
	if err := st.PutSettings(ctx, map[string]any{
		"assistant.main":    "main",
		"assistant.leaders": leaders,
	}); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Hub: f, Devices: d, Store: func() Store { return st }})

	list := []proto.Session{
		{SessionID: "main", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle},
		{SessionID: "dir-1", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle},
		{SessionID: "dir-2", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle},
		{SessionID: "dir-3", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle},
		{SessionID: "dir-4", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle},
		{SessionID: "dir-5", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle},
		{SessionID: "dir-6", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle},
		// Logical conversations whose active physical segment is offline have Cwd=="" and LogicalPlaceholder==true.
		{SessionID: "dir-7", Status: proto.StatusOffline, Assistant: true, LogicalPlaceholder: true},
		{SessionID: "dir-8", Status: proto.StatusOffline, Assistant: true, LogicalPlaceholder: true},
		{SessionID: "dir-9", Status: proto.StatusOffline, Assistant: true, LogicalPlaceholder: true},
		{SessionID: "dir-archived", Status: proto.StatusOffline, Assistant: true, LogicalPlaceholder: true},
		{SessionID: "dir-unknown-space", Status: proto.StatusOffline, Assistant: true, LogicalPlaceholder: true},
		{SessionID: "coding", Cwd: "/code/example", Status: proto.StatusWorking},
		{SessionID: "non-assistant-placeholder", Status: proto.StatusOffline, Assistant: false, LogicalPlaceholder: true},
	}
	d.setSessions("box", list)
	// Record authoritative default space ("") for known default-space logical placeholders; leave dir-unknown-space unnoted.
	s.noteConversationSpaces(ctx, []db.ConversationSpace{
		{MachineID: "box", SessionID: "dir-7", Space: ""},
		{MachineID: "box", SessionID: "dir-8", Space: ""},
		{MachineID: "box", SessionID: "dir-9", Space: ""},
		{MachineID: "box", SessionID: "dir-archived", Space: ""},
	})
	s.fleet.rep.sessions = map[string]SessionView{
		"main":              {Title: "Persona"},
		"dir-7":             {Title: "Direction 7"},
		"dir-8":             {Title: "Direction 8"},
		"dir-9":             {Title: "Direction 9"},
		"dir-archived":      {Title: "Archived direction", Archived: true},
		"dir-unknown-space": {Title: "Unknown space direction"},
	}

	wantIDs := []string{"main", "dir-1", "dir-2", "dir-3", "dir-4", "dir-5", "dir-6", "dir-7", "dir-8", "dir-9"}
	idsOf := func(rows []proto.Session) []string {
		out := make([]string, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.SessionID)
		}
		return out
	}

	view := s.view(ctx, false)
	if got := idsOf(view.Conversations); !reflect.DeepEqual(got, wantIDs) {
		t.Fatalf("view(withArchived=false).Conversations = %v, want %v", got, wantIDs)
	}
	withArchived := s.view(ctx, true)
	wantWithArchived := append(append([]string{}, wantIDs...), "dir-archived")
	if got := idsOf(withArchived.Conversations); !reflect.DeepEqual(got, wantWithArchived) {
		t.Fatalf("view(withArchived=true).Conversations = %v, want %v", got, wantWithArchived)
	}
}

func TestProfileViewSeedsOriginsAndTitlesBeforeInitialSnapshot(t *testing.T) {
	ctx, f, d, st := context.Background(), newFakeHub(), newFleetDevs(), newFleetMem()
	f.hello.Assistant.Machines = []string{"m1", "m4"}
	f.devices = []Device{{ID: "m1", Home: "/home/u"}, {ID: "m4", Home: "/Users/u"}}
	d.add("m1", "M1")
	d.add("m4", "M4")
	_ = st.PutSettings(ctx, map[string]any{
		"assistant.machine_id": "m1", "assistant.machines": []string{"m1", "m4"}, "assistant.main": "main",
		originsKey: map[string]*convOrigin{"m4-task": {MachineID: "m4", Origin: OriginTask, Ref: "task_fork", By: originByStart}},
		titlesKey:  map[string]*convTitle{"m4-task": {MachineID: "m4", Title: "1207 | 定时 | fork-sync 上游同步", By: "task"}},
	})
	s := New(Options{Hub: f, Devices: d, Store: func() Store { return st }})
	d.setSessions("m1", []proto.Session{{SessionID: "main", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle}})
	d.setSessions("m4", []proto.Session{{SessionID: "m4-task", Cwd: "/Users/u/.persona-nas", Title: "⏰ fork-sync", Assistant: true}})
	for _, c := range s.view(ctx, false).Conversations {
		if c.SessionID == "m4-task" && c.Origin == OriginTask && c.OriginRef == "task_fork" && c.Title == "1207 | 定时 | fork-sync 上游同步" {
			return
		}
	}
	t.Fatal("m4-task missing seeded origin/title")
}
