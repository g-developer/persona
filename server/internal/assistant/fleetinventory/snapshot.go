package fleetinventory

import (
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// SameListView compares the snapshot fields that drive a conversation's list refresh.
// The caller matches session IDs. Direction belongs to the leader snapshot.
func SameListView(a, b assistantwire.SessionView) bool {
	return a.MachineID == b.MachineID && a.Title == b.Title && a.Archived == b.Archived &&
		a.Origin == b.Origin && a.OriginRef == b.OriginRef && a.OpenedBy == b.OpenedBy && a.Supervising == b.Supervising &&
		slices.Equal(a.Tags, b.Tags) && slices.Equal(a.Queued, b.Queued) &&
		slices.EqualFunc(a.Undelivered, b.Undelivered, sameUndelivered) && sameModelPick(a.ModelPick, b.ModelPick)
}

func sameModelPick(a, b *proto.ModelPick) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func sameUndelivered(a, b proto.UndeliveredMessage) bool {
	if !a.At.Equal(b.At) || !a.Since.Equal(b.Since) || !a.Deadline.Equal(b.Deadline) {
		return false
	}
	if a.NextAt != b.NextAt && (a.NextAt == nil || b.NextAt == nil || !a.NextAt.Equal(*b.NextAt)) {
		return false
	}
	a.At, a.Since, a.Deadline, a.NextAt = time.Time{}, time.Time{}, time.Time{}, nil
	b.At, b.Since, b.Deadline, b.NextAt = time.Time{}, time.Time{}, time.Time{}, nil
	return a == b
}
