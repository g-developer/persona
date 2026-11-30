package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func watchSignalsRounds(now time.Time) (Todo, []proto.Session) {
	return handedOver(now), []proto.Session{
		{MachineID: "box", SessionID: "old", State: proto.StateUnread, Status: proto.StatusDone, UpdatedAt: now.Add(-3 * time.Hour)},
		{MachineID: "box", SessionID: "new", State: proto.StateWorking, Status: proto.StatusWorking, UpdatedAt: now.Add(-time.Minute)},
	}
}

func TestWatchSignalsWithNewerLiveSession(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	wake := now.Add(time.Hour)
	for _, tc := range []struct {
		name string
		edit func(*proto.Session)
		want string
	}{
		{name: "finished unread"},
		{"finished idle", func(c *proto.Session) { c.State = proto.StateIdle }, ""},
		{"idle status", func(c *proto.Session) { c.Status = proto.StatusIdle }, ""},
		{"working state", func(c *proto.Session) { c.State = proto.StateWorking }, sigStalled},
		{"working status", func(c *proto.Session) { c.Status = proto.StatusWorking }, sigStalled},
		{"scheduled wake", func(c *proto.Session) { c.Work = &proto.WorkState{WakeAt: &wake} }, sigStalled},
		{"turn error", func(c *proto.Session) { c.TurnError = "Model request failed" }, sigStalled},
		{"turn error kind", func(c *proto.Session) { c.TurnErrorKind = proto.TurnErrorTransient }, sigStalled},
		{"resuming turn error", func(c *proto.Session) { c.TurnErrorResumes = true }, sigStalled},
		{"starting", func(c *proto.Session) { c.Starting = true }, sigStalled},
		{"awaits reply", func(c *proto.Session) { c.AwaitsReply = true }, sigStalled},
		{"queued input", func(c *proto.Session) { c.Queued = []string{"Continue"} }, sigStalled},
		{"loop", func(c *proto.Session) { c.Loop = &proto.LoopInfo{NextAt: wake} }, sigStalled},
		{"pending interaction", func(c *proto.Session) { c.PendingInteractions = 1 }, sigNeedsYou},
		{"background working", func(c *proto.Session) { c.BackgroundWorking = true }, sigStalled},
		{"background waiting", func(c *proto.Session) { c.BackgroundWaiting = true }, sigStalled},
		{"stalled background task", func(c *proto.Session) {
			c.BackgroundStalledSince = 1
			c.Background = []proto.BackgroundTask{{ID: "shell", Kind: "shell", StartedAt: c.UpdatedAt}}
		}, sigStalled},
		{"alive background work", func(c *proto.Session) {
			c.Subagents = []proto.Subagent{{ID: "subagent", Running: true, StartedAt: c.UpdatedAt}}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			todo, agents := watchSignalsRounds(now)
			if tc.edit != nil {
				tc.edit(&agents[0])
			}
			got := watchSignals(todo, agents, now)
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("watchSignals = %+v, want no signals", got)
				}
				return
			}
			if len(got) != 1 || got[0].Kind != tc.want || got[0].Machine != agents[0].MachineID || got[0].Session != agents[0].SessionID {
				t.Fatalf("watchSignals = %+v, want %s for the earlier session", got, tc.want)
			}
		})
	}
}

func TestWatchSignalsWithoutNewerLiveLink(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		edit func(*Todo, []proto.Session) []proto.Session
	}{
		{"sole link", func(todo *Todo, agents []proto.Session) []proto.Session {
			todo.Agents = todo.Agents[:1]
			return agents[:1]
		}},
		{"latest link", func(todo *Todo, agents []proto.Session) []proto.Session {
			todo.Agents[1].LinkedAt = todo.Agents[0].LinkedAt.Add(-time.Hour)
			return agents
		}},
		{"simultaneous link", func(todo *Todo, agents []proto.Session) []proto.Session {
			todo.Agents[1].LinkedAt = todo.Agents[0].LinkedAt
			return agents
		}},
		{"newer session missing", func(_ *Todo, agents []proto.Session) []proto.Session { return agents[:1] }},
		{"same session ID on another machine", func(_ *Todo, agents []proto.Session) []proto.Session {
			agents[1].MachineID = "other"
			return agents
		}},
		{"offline status", func(_ *Todo, agents []proto.Session) []proto.Session {
			agents[1].Status = proto.StatusOffline
			return agents
		}},
		{"offline state", func(_ *Todo, agents []proto.Session) []proto.Session {
			agents[1].State = proto.StateOffline
			return agents
		}},
		{"released link", func(todo *Todo, agents []proto.Session) []proto.Session {
			todo.Agents[1].ReleasedAt = &now
			return agents
		}},
		{"dismissed link", func(todo *Todo, agents []proto.Session) []proto.Session {
			todo.Agents[1].DismissedAt = &now
			return agents
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			todo, agents := watchSignalsRounds(now)
			agents = tc.edit(&todo, agents)
			// A partial group read leaves the per-session silence check in charge.
			group := superviseGroup{tasks: []Todo{todo}, sessions: agents, unknown: true}
			got := watchSignals(todo, agents, now, group)
			if len(got) != 1 || got[0].Kind != sigStalled || got[0].Session != agents[0].SessionID {
				t.Fatalf("watchSignals = %+v, want stalled for the silent session", got)
			}
		})
	}
}

func TestWatchSignalsAllStoppedWithFinishedHistory(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	todo, agents := watchSignalsRounds(now)
	agents[1].State, agents[1].Status = proto.StateIdle, proto.StatusDone
	if got := watchSignals(todo, agents, now); len(got) != 0 {
		t.Errorf("watchSignals just after the latest session stopped = %+v, want no signals", got)
	}
	got := watchSignals(todo, agents, agents[1].UpdatedAt.Add(superviseAllStoppedAfter))
	if len(got) != 1 || got[0].Kind != sigAllStopped || got[0].Todo != todo.ID {
		t.Fatalf("watchSignals = %+v, want one all-stopped signal for the todo", got)
	}
}
