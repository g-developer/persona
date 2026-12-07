package agentdelivery

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// RelayWords strips context blocks from a transcript or relay message so the core text can be compared.
func RelayWords(s string) string {
	return strings.TrimSpace(compat.StripContextBlocks(s, "", true))
}

// ConfirmRelayTranscript walks up to maxPages of transcript items backward until it finds the relay or proves an older turn precedes it.
func ConfirmRelayTranscript(
	ctx context.Context,
	onceID, replayID, from, text, want, todoDeliveryID, eventIDPrefix string,
	triedAt time.Time,
	clockSlack time.Duration,
	supervision, approvalResult, fromConv bool,
	maxPages int,
	fetch func(ctx context.Context, page, beforeSeq int) (items []proto.Item, hasMore bool, err error),
) (bool, error) {
	if maxPages <= 0 {
		maxPages = 5
	}
	var nextBefore int
	for page := range maxPages {
		if page > 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		items, hasMore, err := fetch(ctx, page, nextBefore)
		if err != nil {
			return false, err
		}
		sawOlder := false
		for _, it := range items {
			if !it.TS.IsZero() && it.TS.Before(triedAt.Add(-clockSlack)) {
				sawOlder = true
			}
			if it.Role != "user" || it.Kind != proto.KindText {
				continue
			}
			if !it.TS.IsZero() && it.TS.Before(triedAt.Add(-clockSlack)) {
				continue
			}
			// New supervision sends carry a delivery ID. A different attempt with the same rendered words cannot confirm this one.
			// Item.Queued is a Claude Code queued_command absorbed mid-turn: the prompt is already in the transcript,
			// so a matching relay id is delivery. It is not the RPC queued:true flag, which has no transcript item yet (#19292).
			markedSupervision := supervision && prompts.RelayMessageID(it.Text) != ""
			if todoDeliveryID != "" || markedSupervision {
				if prompts.RelayMessageID(it.Text) == replayID {
					return true, nil
				}
				continue
			}
			if fromConv {
				if src := prompts.ItemSource(it); src == nil || src.Kind != proto.SourceConversation || src.ConversationID != from {
					continue
				}
			}
			if strings.Contains(it.Text, `"expand_event":{"id":"`+eventIDPrefix) &&
				prompts.RelayMessageID(it.Text) == replayID {
				return true, nil // An event summary carries the original delivery identity.
			}
			if want == "" {
				if id := prompts.RelayMessageID(it.Text); id != "" {
					if id == onceID && it.ClientMsgID == "" {
						return true, nil
					}
					continue
				}
				// A relay sent before ids were kept in the transcript must match its rendered context.
				if text == "" || !strings.HasSuffix(strings.TrimSpace(it.Text), text) {
					continue
				}
			}
			got := RelayWords(it.Text)
			if approvalResult {
				if it.From != "" || prompts.UserAuthoredContext(it.Text) ||
					it.ClientMsgID != "" && it.ClientMsgID != proto.SegmentOnceIDPrefix+replayID {
					continue
				}
				got = strings.TrimSpace(prompts.ApprovalResultBody(got))
			}
			if got == want {
				return true, nil
			}
		}
		if !hasMore || sawOlder || (len(items) > 0 && items[0].Seq <= 1) {
			return false, nil
		}
		if len(items) == 0 {
			return false, fmt.Errorf("transcript verification truncated before %s (empty page with has_more)", triedAt.Format(time.RFC3339))
		}
		if nextBefore > 0 && items[0].Seq >= nextBefore {
			return false, fmt.Errorf("transcript verification cursor stalled before %s (seq=%d)", triedAt.Format(time.RFC3339), items[0].Seq)
		}
		if page == maxPages-1 {
			return false, fmt.Errorf("transcript verification truncated before %s (has_more)", triedAt.Format(time.RFC3339))
		}
		nextBefore = items[0].Seq
	}
	return false, nil
}
