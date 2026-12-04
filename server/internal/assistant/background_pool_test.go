package assistant

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

type roleSearchStore struct {
	*memSearch
	mu      sync.Mutex
	fgHeld  bool
	release chan struct{}
	roles   map[string][]db.PoolRole
	indexed chan struct{}
	once    sync.Once
}

func newRoleSearchStore(fgHeld bool) *roleSearchStore {
	return &roleSearchStore{
		memSearch: newMemSearch(),
		fgHeld:    fgHeld,
		release:   make(chan struct{}),
		roles:     map[string][]db.PoolRole{},
		indexed:   make(chan struct{}),
	}
}

func (s *roleSearchStore) gate(ctx context.Context, op string) error {
	role := db.PoolRoleFromContext(ctx)
	s.mu.Lock()
	s.roles[op] = append(s.roles[op], role)
	fgHeld := s.fgHeld
	s.mu.Unlock()
	if fgHeld && role != db.PoolBackground {
		select {
		case <-s.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (s *roleSearchStore) SearchReset(ctx context.Context) (int64, error) {
	if err := s.gate(ctx, "SearchReset"); err != nil {
		return 0, err
	}
	return s.memSearch.SearchReset(ctx)
}

func (s *roleSearchStore) SearchCursors(ctx context.Context) ([]db.SearchCursorRow, error) {
	if err := s.gate(ctx, "SearchCursors"); err != nil {
		return nil, err
	}
	return s.memSearch.SearchCursors(ctx)
}

func (s *roleSearchStore) PutSearchItems(ctx context.Context, machine, session, history string, after int, items []db.SearchItemRow, reset bool) error {
	if err := s.gate(ctx, "PutSearchItems"); err != nil {
		return err
	}
	err := s.memSearch.PutSearchItems(ctx, machine, session, history, after, items, reset)
	s.once.Do(func() { close(s.indexed) })
	return err
}

func (s *roleSearchStore) SearchAssistantItems(ctx context.Context, machines, sessions, words []string, per int) ([]db.SearchHitRow, error) {
	if err := s.gate(ctx, "SearchAssistantItems"); err != nil {
		return nil, err
	}
	return s.memSearch.SearchAssistantItems(ctx, machines, sessions, words, per)
}

func (s *roleSearchStore) rolesFor(op string) []db.PoolRole {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.roles[op])
}

func TestSearchLoopUsesBackgroundPoolWhenForegroundSaturated(t *testing.T) {
	t.Run("role-checked store and foreground isolation", func(t *testing.T) {
		f := newFakeHub()
		f.setSessions("box", proto.Session{
			MachineID: "box",
			SessionID: "chat-1",
			Assistant: true,
			Rev:       1,
			Status:    proto.StatusIdle,
			UpdatedAt: time.Now(),
		})
		s := newStorelessService(t, f)
		st := newRoleSearchStore(true)
		defer close(st.release)
		s.search.store = st
		s.search.fetch = func(context.Context, string, string, int) (searchPage, error) {
			return searchPage{
				History: "h1",
				Items: []proto.Item{{
					Seq:  1,
					ID:   "m1",
					Kind: proto.KindText,
					Role: "user",
					TS:   time.Now(),
					Text: "hello background pool",
				}},
			}, nil
		}

		ctx, cancel := context.WithCancel(db.WithRole(context.Background(), db.PoolForeground))
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.searchLoop(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		select {
		case <-st.indexed:
		case <-time.After(5 * time.Second):
			t.Fatal("searchLoop blocked while PoolForeground was saturated")
		}
		for _, op := range []string{"SearchReset", "SearchCursors", "PutSearchItems"} {
			roles := st.rolesFor(op)
			if len(roles) == 0 || slices.Contains(roles, db.PoolForeground) {
				t.Fatalf("%s roles = %v, want only %v", op, roles, db.PoolBackground)
			}
		}

		// Foreground searchChats must stay on PoolForeground.
		st.mu.Lock()
		st.fgHeld = false
		st.mu.Unlock()
		fgCtx := db.WithRole(context.Background(), db.PoolForeground)
		ans := s.searchChats(fgCtx, "hello", searchLimit)
		if len(ans.Results) != 1 {
			t.Fatalf("foreground searchChats results = %+v", ans)
		}
		if roles := st.rolesFor("SearchAssistantItems"); len(roles) != 1 || roles[0] != db.PoolForeground {
			t.Fatalf("foreground SearchAssistantItems roles = %v, want [%v]", roles, db.PoolForeground)
		}
	})

	t.Run("postgres pool", func(t *testing.T) {
		base := os.Getenv(dbtest.Env)
		if base == "" {
			t.Skip(dbtest.Env + " not set")
		}
		ctx := t.Context()
		url, cleanup, err := dbtest.Own(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cleanup)
		database, err := db.Open(ctx, url, db.ManagerSet,
			db.WithPoolRole(db.PoolForeground), db.WithMaxConns(1),
			db.WithRolePool(db.PoolBackground, 1), db.WithRolePool(db.PoolControl, 1),
			db.WithLogf(t.Logf))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(database.Close)

		s, f := newQuietServiceOn(t, database)
		f.setSessions("box", proto.Session{
			MachineID: "box",
			SessionID: "pg-chat",
			Assistant: true,
			Rev:       1,
			Status:    proto.StatusIdle,
			UpdatedAt: time.Now(),
		})
		indexed := make(chan struct{})
		var once sync.Once
		s.search.fetch = func(context.Context, string, string, int) (searchPage, error) {
			once.Do(func() { close(indexed) })
			return searchPage{
				History: "h1",
				Items: []proto.Item{{
					Seq:  1,
					ID:   "m1",
					Kind: proto.KindText,
					Role: "user",
					TS:   time.Now(),
					Text: "postgres background index",
				}},
			}, nil
		}

		// Saturate the sole PoolForeground connection after service bootstrap before starting searchLoop.
		held, release := make(chan struct{}), make(chan struct{})
		holding := make(chan error, 1)
		go func() {
			holding <- database.Transaction(context.Background(), func(pgx.Tx) error {
				close(held)
				<-release
				return nil
			})
		}()
		<-held
		defer func() {
			close(release)
			if err := <-holding; err != nil {
				t.Errorf("foreground holder tx: %v", err)
			}
		}()

		loopCtx, cancel := context.WithCancel(db.WithRole(ctx, db.PoolForeground))
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.searchLoop(loopCtx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		select {
		case <-indexed:
		case <-time.After(5 * time.Second):
			t.Fatal("searchLoop timed out while PoolForeground was saturated")
		}
		// Wait briefly for PutSearchItems commit via searchSweep on db.Background.
		s.searchSweep(db.Background(ctx))
		hits, err := database.SearchAssistantItems(db.Background(ctx), []string{"box"}, []string{"pg-chat"}, []string{"postgres"}, 5)
		if err != nil || len(hits) != 1 {
			t.Fatalf("SearchAssistantItems hits=%v err=%v", hits, err)
		}
	})
}

type roleSourceSyncOutbox struct {
	mu      sync.Mutex
	fgHeld  bool
	release chan struct{}
	roles   map[string][]db.PoolRole
	dropped chan struct{}
	once    sync.Once
}

func newRoleSourceSyncOutbox(fgHeld bool) *roleSourceSyncOutbox {
	return &roleSourceSyncOutbox{
		fgHeld:  fgHeld,
		release: make(chan struct{}),
		roles:   map[string][]db.PoolRole{},
		dropped: make(chan struct{}),
	}
}

func (o *roleSourceSyncOutbox) gate(ctx context.Context, op string) error {
	role := db.PoolRoleFromContext(ctx)
	o.mu.Lock()
	o.roles[op] = append(o.roles[op], role)
	fgHeld := o.fgHeld
	o.mu.Unlock()
	if fgHeld && role != db.PoolBackground {
		select {
		case <-o.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (o *roleSourceSyncOutbox) OutboxAdd(ctx context.Context, _ db.OutboxItem, _ int, _ time.Time) error {
	return o.gate(ctx, "OutboxAdd")
}
func (o *roleSourceSyncOutbox) OutboxItemsAfter(ctx context.Context, _ int64, _ int) ([]db.OutboxItem, error) {
	return nil, o.gate(ctx, "OutboxItemsAfter")
}
func (o *roleSourceSyncOutbox) OutboxCount(ctx context.Context) (int, error) {
	return 0, o.gate(ctx, "OutboxCount")
}
func (o *roleSourceSyncOutbox) OutboxDone(ctx context.Context, _ []string) error {
	return o.gate(ctx, "OutboxDone")
}
func (o *roleSourceSyncOutbox) OutboxDropSourcePushes(ctx context.Context, _ string, _ time.Time, _ []string) error {
	if err := o.gate(ctx, "OutboxDropSourcePushes"); err != nil {
		return err
	}
	o.once.Do(func() { close(o.dropped) })
	return nil
}

func (o *roleSourceSyncOutbox) rolesFor(op string) []db.PoolRole {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.roles[op])
}

type roleSourceSyncExt struct {
	ExtensionTools
	started chan struct{}
	mu      sync.Mutex
	fgHeld  bool
	release chan struct{}
	roles   map[string][]db.PoolRole
}

func newRoleSourceSyncExt(fgHeld bool) *roleSourceSyncExt {
	started := make(chan struct{})
	close(started)
	return &roleSourceSyncExt{
		started: started,
		fgHeld:  fgHeld,
		release: make(chan struct{}),
		roles:   map[string][]db.PoolRole{},
	}
}

func (e *roleSourceSyncExt) gate(ctx context.Context, op string) error {
	role := db.PoolRoleFromContext(ctx)
	e.mu.Lock()
	e.roles[op] = append(e.roles[op], role)
	fgHeld := e.fgHeld
	e.mu.Unlock()
	if fgHeld && role != db.PoolBackground {
		select {
		case <-e.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (e *roleSourceSyncExt) Started() <-chan struct{} { return e.started }
func (e *roleSourceSyncExt) SourceSyncIncidents(ctx context.Context) ([]connectorwire.SyncIncident, error) {
	return nil, e.gate(ctx, "SourceSyncIncidents")
}
func (e *roleSourceSyncExt) QueueSourceSyncNotices(ctx context.Context, _ time.Time, _ func(connectorwire.SyncNotice) assistantwire.Notification) error {
	return e.gate(ctx, "QueueSourceSyncNotices")
}
func (e *roleSourceSyncExt) rolesFor(op string) []db.PoolRole {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.roles[op])
}

func TestSourceSyncLoopUsesBackgroundPoolWhenForegroundSaturated(t *testing.T) {
	t.Run("role-checked store and foreground isolation", func(t *testing.T) {
		outboxStore := newRoleSourceSyncOutbox(true)
		defer close(outboxStore.release)
		ext := newRoleSourceSyncExt(true)
		defer close(ext.release)

		f := newFakeHub()
		b := NewBusHub(BusOptions{Outbox: outboxStore})
		s := newServiceOnOpts(t, f, nil, Options{Hub: b})
		s.SetExtensions(ext)
		b.svc = s
		close(b.helloed)

		ctx, cancel := context.WithCancel(db.WithRole(context.Background(), db.PoolForeground))
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.sourceSyncLoop(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		select {
		case <-outboxStore.dropped:
		case <-time.After(5 * time.Second):
			t.Fatal("sourceSyncLoop blocked while PoolForeground was saturated")
		}
		waitFor(t, "sourceSyncLoop outbox count refresh", func() bool {
			return len(outboxStore.rolesFor("OutboxCount")) > 0
		})

		for _, op := range []string{"OutboxDropSourcePushes", "OutboxCount"} {
			if roles := outboxStore.rolesFor(op); len(roles) == 0 || slices.Contains(roles, db.PoolForeground) {
				t.Fatalf("%s roles = %v, want only %v", op, roles, db.PoolBackground)
			}
		}
		for _, op := range []string{"SourceSyncIncidents", "QueueSourceSyncNotices"} {
			if roles := ext.rolesFor(op); len(roles) == 0 || slices.Contains(roles, db.PoolForeground) {
				t.Fatalf("%s roles = %v, want only %v", op, roles, db.PoolBackground)
			}
		}

		// Foreground readSourceSyncFacts must stay on PoolForeground.
		ext.mu.Lock()
		ext.fgHeld = false
		ext.roles["SourceSyncIncidents"] = nil
		ext.mu.Unlock()
		fgCtx := db.WithRole(context.Background(), db.PoolForeground)
		if _, err := s.readSourceSyncFacts(fgCtx, time.Now(), "en", false); err != nil {
			t.Fatalf("readSourceSyncFacts: %v", err)
		}
		if roles := ext.rolesFor("SourceSyncIncidents"); len(roles) != 1 || roles[0] != db.PoolForeground {
			t.Fatalf("foreground readSourceSyncFacts roles = %v, want [%v]", roles, db.PoolForeground)
		}
	})

	t.Run("postgres pool", func(t *testing.T) {
		base := os.Getenv(dbtest.Env)
		if base == "" {
			t.Skip(dbtest.Env + " not set")
		}
		ctx := t.Context()
		url, cleanup, err := dbtest.Own(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cleanup)
		database, err := db.Open(ctx, url, db.ManagerSet,
			db.WithPoolRole(db.PoolForeground), db.WithMaxConns(1),
			db.WithRolePool(db.PoolBackground, 1), db.WithRolePool(db.PoolControl, 1),
			db.WithLogf(t.Logf))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(database.Close)

		ext := newRoleSourceSyncExt(false)
		b := NewBusHub(BusOptions{Outbox: database})
		s, _ := newQuietServiceWithOpts(t, database, shortSuperviseTimings, Options{Hub: b})
		s.SetExtensions(ext)
		b.svc = s
		close(b.helloed)

		// Saturate the sole PoolForeground connection after service bootstrap before running sweeps.
		held, release := make(chan struct{}), make(chan struct{})
		holding := make(chan error, 1)
		go func() {
			holding <- database.Transaction(context.Background(), func(pgx.Tx) error {
				close(held)
				<-release
				return nil
			})
		}()
		<-held
		defer func() {
			close(release)
			if err := <-holding; err != nil {
				t.Errorf("foreground holder tx: %v", err)
			}
		}()

		if err := s.sweepSourceSync(db.Background(ctx), b, ext, database, ext); err != nil {
			t.Fatalf("sweepSourceSync(db.Background) failed while PoolForeground saturated: %v", err)
		}
		loopCtx, cancel := context.WithCancel(db.WithRole(ctx, db.PoolForeground))
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.sourceSyncLoop(loopCtx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})
		waitFor(t, "sourceSyncLoop postgres sweep", func() bool {
			return len(ext.rolesFor("QueueSourceSyncNotices")) >= 2
		})
	})
}

type roleSuperviseStore struct {
	*fleetMem
	mu      sync.Mutex
	fgHeld  bool
	release chan struct{}
	roles   []db.PoolRole
	seenBG  chan struct{}
	once    sync.Once
}

func (s *roleSuperviseStore) gate(ctx context.Context) error {
	role := db.PoolRoleFromContext(ctx)
	s.mu.Lock()
	s.roles = append(s.roles, role)
	fgHeld := s.fgHeld
	s.mu.Unlock()
	if fgHeld && role != db.PoolBackground {
		select {
		case <-s.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if role == db.PoolBackground {
		s.once.Do(func() { close(s.seenBG) })
	}
	return nil
}

func (s *roleSuperviseStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if err := s.gate(ctx); err != nil {
		return false, err
	}
	return s.fleetMem.Setting(ctx, key, out)
}

func (s *roleSuperviseStore) PutSetting(ctx context.Context, key string, v any) error {
	if err := s.gate(ctx); err != nil {
		return err
	}
	return s.fleetMem.PutSetting(ctx, key, v)
}

func TestSuperviseLoopUsesBackgroundPoolWhenForegroundSaturated(t *testing.T) {
	oldTick := superviseTick
	superviseTick = 10 * time.Millisecond
	t.Cleanup(func() { superviseTick = oldTick })

	fm := newFleetMem()
	st := &roleSuperviseStore{
		fleetMem: fm,
		release:  make(chan struct{}),
		seenBG:   make(chan struct{}),
	}
	defer close(st.release)

	s, _ := newQuietServiceOn(t, st)
	st.mu.Lock()
	st.fgHeld = true
	st.roles = nil
	st.mu.Unlock()
	ctx, cancel := context.WithCancel(db.WithRole(context.Background(), db.PoolForeground))
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.superviseLoop(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	select {
	case <-st.seenBG:
	case <-time.After(5 * time.Second):
		t.Fatal("superviseLoop blocked while PoolForeground was saturated")
	}
	// Wait for at least one full superviseWatch pass after the first tick.
	waitFor(t, "superviseLoop background reads", func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return len(st.roles) >= 2
	})
	st.mu.Lock()
	roles := slices.Clone(st.roles)
	st.mu.Unlock()
	if slices.Contains(roles, db.PoolForeground) {
		t.Fatalf("superviseLoop roles = %v, want no %v", roles, db.PoolForeground)
	}
}
