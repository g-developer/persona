package agentdelivery_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/agentdelivery"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestConfirmRelayTranscriptPaginationBoundaries(t *testing.T) {
	triedAt := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	pageItem := func(seq int, text string) proto.Item {
		return proto.Item{Seq: seq, Role: "user", Kind: proto.KindText, TS: triedAt.Add(time.Minute), Text: text}
	}

	t.Run("page 5 hasMore with advancing cursor returns truncation error", func(t *testing.T) {
		seqs := []int{500, 400, 300, 200, 100}
		ok, err := agentdelivery.ConfirmRelayTranscript(
			context.Background(), "", "r1", "", "hello", "hello", "", "",
			triedAt, 30*time.Second, false, false, false, 5,
			func(_ context.Context, page, _ int) ([]proto.Item, bool, error) {
				return []proto.Item{pageItem(seqs[page], "other")}, true, nil
			},
		)
		if ok || err == nil || !strings.Contains(err.Error(), "truncated") {
			t.Fatalf("got ok=%v err=%v, want truncation error", ok, err)
		}
	})

	t.Run("stalled cursor with hasMore returns error instead of false miss", func(t *testing.T) {
		ok, err := agentdelivery.ConfirmRelayTranscript(
			context.Background(), "", "r1", "", "hello", "hello", "", "",
			triedAt, 30*time.Second, false, false, false, 5,
			func(_ context.Context, _, _ int) ([]proto.Item, bool, error) {
				return []proto.Item{pageItem(200, "other")}, true, nil
			},
		)
		if ok || err == nil || !strings.Contains(err.Error(), "cursor stalled") {
			t.Fatalf("got ok=%v err=%v, want stalled cursor error", ok, err)
		}
	})

	t.Run("target beyond page cap reports truncation while deeper cap confirms match", func(t *testing.T) {
		fetch := func(_ context.Context, page, _ int) ([]proto.Item, bool, error) {
			seq := 600 - page*100
			if page == 5 {
				return []proto.Item{pageItem(seq, "hello")}, true, nil
			}
			return []proto.Item{pageItem(seq, "other")}, true, nil
		}
		ok, err := agentdelivery.ConfirmRelayTranscript(
			context.Background(), "", "r1", "", "hello", "hello", "", "",
			triedAt, 30*time.Second, false, false, false, 5, fetch,
		)
		if ok || err == nil || !strings.Contains(err.Error(), "truncated") {
			t.Fatalf("maxPages=5: got ok=%v err=%v, want truncation error", ok, err)
		}
		ok, err = agentdelivery.ConfirmRelayTranscript(
			context.Background(), "", "r1", "", "hello", "hello", "", "",
			triedAt, 30*time.Second, false, false, false, 6, fetch,
		)
		if !ok || err != nil {
			t.Fatalf("maxPages=6: got ok=%v err=%v, want ok=true err=nil", ok, err)
		}
	})

	t.Run("empty filtered page with hasMore fails closed instead of false miss", func(t *testing.T) {
		ok, err := agentdelivery.ConfirmRelayTranscript(
			context.Background(), "", "r1", "", "hello", "hello", "", "",
			triedAt, 30*time.Second, false, false, false, 5,
			func(_ context.Context, _, _ int) ([]proto.Item, bool, error) {
				return nil, true, nil
			},
		)
		if ok || err == nil || !strings.Contains(err.Error(), "empty page with has_more") {
			t.Fatalf("got ok=%v err=%v, want empty-page truncation error", ok, err)
		}
	})

	t.Run("stops paging immediately when context expires mid-scan", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		pages := 0
		ok, err := agentdelivery.ConfirmRelayTranscript(
			ctx, "", "r1", "", "hello", "hello", "", "",
			triedAt, 30*time.Second, false, false, false, 10,
			func(_ context.Context, page, _ int) ([]proto.Item, bool, error) {
				pages++
				if page == 0 {
					cancel()
				}
				return []proto.Item{pageItem(500-page*100, "other")}, true, nil
			},
		)
		if ok || !strings.Contains(err.Error(), "context canceled") || pages != 1 {
			t.Fatalf("got ok=%v err=%v pages=%d, want context canceled after 1 page", ok, err, pages)
		}
	})
}
