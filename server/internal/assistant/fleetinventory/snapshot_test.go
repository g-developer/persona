package fleetinventory_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetinventory"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSameListViewFields(t *testing.T) {
	base := assistantwire.SessionView{MachineID: "mac", SessionID: "chat"}
	for _, tc := range []struct {
		name   string
		change func(*assistantwire.SessionView)
	}{
		{"title", func(v *assistantwire.SessionView) { v.Title = "Renamed" }},
		{"archive", func(v *assistantwire.SessionView) { v.Archived = true }},
		{"tags", func(v *assistantwire.SessionView) { v.Tags = []string{"work"} }},
		{"origin", func(v *assistantwire.SessionView) { v.Origin = "inbox" }},
		{"origin reference", func(v *assistantwire.SessionView) { v.OriginRef = "mail:1" }},
		{"extension", func(v *assistantwire.SessionView) { v.OpenedBy = "example" }},
		{"queued", func(v *assistantwire.SessionView) { v.Queued = []string{"relay"} }},
		{"supervising", func(v *assistantwire.SessionView) { v.Supervising = true }},
		{"model pick", func(v *assistantwire.SessionView) { v.ModelPick = &proto.ModelPick{Launcher: "claude"} }},
		{"machine move", func(v *assistantwire.SessionView) { v.MachineID = "server" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := base
			tc.change(&view)
			if fleetinventory.SameListView(base, view) {
				t.Fatal("changed field left the list view equal")
			}
		})
	}
}

func TestSameListViewUndeliveredRetryTime(t *testing.T) {
	next := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	view := func(at time.Time) assistantwire.SessionView {
		return assistantwire.SessionView{
			MachineID: "mac", SessionID: "chat", ModelPick: &proto.ModelPick{Launcher: "claude"},
			Undelivered: []proto.UndeliveredMessage{{ID: "msg-1", State: proto.UndeliveredWaiting, NextAt: &at}},
		}
	}
	old := view(next)
	if !fleetinventory.SameListView(old, view(next)) {
		t.Fatal("equal retry times and model picks changed the list view")
	}
	if fleetinventory.SameListView(old, view(next.Add(time.Second))) {
		t.Fatal("a new retry time left the list view equal")
	}
}
