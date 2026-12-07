package conversationhistory

import (
	"context"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestInspectOriginTranscript(t *testing.T) {
	if text, sub := InspectOriginTranscript([]proto.Item{
		{Seq: 1, Role: "system", Kind: proto.KindNotice, Text: "子 Agent · Investigate"},
		{Seq: 2, Role: "user", Kind: proto.KindText, Text: "ignored"},
	}); !sub || text != "" {
		t.Fatalf("zh subagent notice: got (%q, %v), want (\"\", true)", text, sub)
	}
	if text, sub := InspectOriginTranscript([]proto.Item{
		{Seq: 1, Role: "system", Kind: proto.KindNotice, Text: "Subagent · Worker"},
	}); !sub || text != "" {
		t.Fatalf("en subagent notice: got (%q, %v), want (\"\", true)", text, sub)
	}
	if text, sub := InspectOriginTranscript([]proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: "hello"},
		{Seq: 2, Role: "system", Kind: proto.KindNotice, Text: "子 Agent · child"},
	}); sub || text != "hello" {
		t.Fatalf("user chat followed by child notice: got (%q, %v), want (\"hello\", false)", text, sub)
	}
}

func TestFindOfflineSubagents(t *testing.T) {
	got := FindOfflineSubagents(
		context.Background(),
		"main-1",
		map[string]string{"main-1": "m1", "titled": "m1", "agy-sub": "m1", "agy-user": "m1"},
		func(id string) bool { return id == "titled" },
		func(_ context.Context, _, id string) bool { return id == "agy-sub" || id == "main-1" || id == "titled" },
	)
	if !slices.Equal(got, []string{"agy-sub"}) {
		t.Fatalf("got %v, want [agy-sub]", got)
	}
}

func TestMergeMissingSessions(t *testing.T) {
	base := []proto.Session{{SessionID: "s1", Title: "live"}}
	extra := []proto.Session{{SessionID: "s1", Title: "dup"}, {SessionID: "s2", Status: proto.StatusOffline}}
	got := MergeMissingSessions(base, extra)
	if len(got) != 2 || got[0].Title != "live" || got[1].SessionID != "s2" {
		t.Fatalf("got %+v, want [s1(live), s2]", got)
	}
}
