//persona:layer application
package conversationhistory

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// IsSubagentNotice reports whether an item is a leading internal subagent notice from runtime adapters.
func IsSubagentNotice(it proto.Item) bool {
	if it.Role != "system" || it.Kind != proto.KindNotice {
		return false
	}
	t := strings.TrimSpace(it.Text)
	return strings.HasPrefix(t, "子 Agent") || strings.HasPrefix(strings.ToLower(t), "subagent")
}

// InspectOriginTranscript returns the first non-empty user text, or subagent=true when a subagent notice appears first.
func InspectOriginTranscript(items []proto.Item) (firstText string, subagent bool) {
	for _, it := range items {
		if IsSubagentNotice(it) {
			return "", true
		}
		if it.Role == "user" && it.Kind == proto.KindText && strings.TrimSpace(it.Text) != "" {
			return it.Text, false
		}
	}
	return "", false
}

// FindOfflineSubagents returns offline backfilled user IDs (keys of sessionMachine) whose transcript starts with a subagent notice.
func FindOfflineSubagents(
	ctx context.Context,
	mainID string,
	sessionMachine map[string]string,
	hasHubTitle func(id string) bool,
	isSubagent func(ctx context.Context, machine, id string) bool,
) []string {
	var out []string
	for sid, machine := range sessionMachine {
		if sid == "" || sid == mainID {
			continue
		}
		if hasHubTitle != nil && hasHubTitle(sid) {
			continue
		}
		if isSubagent != nil && isSubagent(ctx, machine, sid) {
			out = append(out, sid)
		}
	}
	return out
}

// MergeMissingSessions appends sessions from extra whose SessionID is absent from base.
func MergeMissingSessions(base, extra []proto.Session) []proto.Session {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]struct{}, len(base))
	for _, s := range base {
		if s.SessionID != "" {
			seen[s.SessionID] = struct{}{}
		}
	}
	out := append([]proto.Session(nil), base...)
	for _, s := range extra {
		if s.SessionID == "" {
			continue
		}
		if _, ok := seen[s.SessionID]; !ok {
			seen[s.SessionID] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
