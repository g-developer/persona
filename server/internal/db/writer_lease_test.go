package db

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestSettingsRevisionAndCompareSettingRevision(t *testing.T) {
	d := open(t)
	other := connectTestDB(t)
	ctx := t.Context()

	// Missing key starts at revision 0.
	var initial []string
	rev, ok, err := d.SettingWithRevision(ctx, "assistant.tasks.test", &initial)
	if err != nil || ok || rev != 0 {
		t.Fatalf("missing key: rev=%d ok=%v err=%v", rev, ok, err)
	}

	// CAS create (expectedRev=0) works for JSON arrays without altering the stored JSON shape.
	rev1, saved, err := d.CompareSettingRevision(ctx, "assistant.tasks.test", 0, []string{"task-a"})
	if err != nil || !saved || rev1 != 1 {
		t.Fatalf("create CAS: rev=%d saved=%v err=%v", rev1, saved, err)
	}
	// Stale create (expectedRev=0) is rejected.
	if r, saved, err := other.CompareSettingRevision(ctx, "assistant.tasks.test", 0, []string{"stale"}); err != nil || saved || r != 0 {
		t.Fatalf("stale create CAS: rev=%d saved=%v err=%v", r, saved, err)
	}

	// Concurrent CAS across independent pools: exactly one writer wins.
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pool := d
			if i%2 == 1 {
				pool = other
			}
			_, ok, err := pool.CompareSettingRevision(ctx, "assistant.tasks.test", rev1, []string{"winner"})
			if err != nil {
				t.Errorf("concurrent CAS: %v", err)
				return
			}
			if ok {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("concurrent CAS winners = %d, want 1", wins)
	}

	// Raw UPDATE (simulating a rolled-back older binary) still advances revision via trigger.
	if _, err := other.pool.Exec(ctx, `UPDATE settings SET value = '["older-binary"]'::jsonb, updated_at = now() WHERE key = $1`, "assistant.tasks.test"); err != nil {
		t.Fatal(err)
	}
	var afterOlder []string
	revAfterOlder, ok, err := d.SettingWithRevision(ctx, "assistant.tasks.test", &afterOlder)
	if err != nil || !ok || revAfterOlder != 3 || len(afterOlder) != 1 || afterOlder[0] != "older-binary" {
		t.Fatalf("after older binary update: rev=%d ok=%v val=%v err=%v", revAfterOlder, ok, afterOlder, err)
	}

	// CompareSettingsRevisions rolls back the whole batch if any checked key has a stale revision.
	if revs, saved, err := d.CompareSettingsRevisions(ctx,
		map[string]int64{"assistant.tasks.test": revAfterOlder - 1, "assistant.runs.test": 0},
		map[string]any{"assistant.tasks.test": []string{"bad"}, "assistant.runs.test": []string{"run-bad"}}); err != nil || saved || revs != nil {
		t.Fatalf("stale batch CAS should fail cleanly: revs=%v saved=%v err=%v", revs, saved, err)
	}
	var runsCheck []string
	if _, found, err := d.SettingWithRevision(ctx, "assistant.runs.test", &runsCheck); err != nil || found {
		t.Fatalf("failed batch CAS must not write companion key: found=%v val=%v err=%v", found, runsCheck, err)
	}

	// Matching batch CAS commits both keys atomically and returns their new revisions.
	revs, saved, err := d.CompareSettingsRevisions(ctx,
		map[string]int64{"assistant.tasks.test": revAfterOlder, "assistant.runs.test": 0},
		map[string]any{"assistant.tasks.test": []string{"good"}, "assistant.runs.test": []string{"run-good"}})
	if err != nil || !saved || revs["assistant.tasks.test"] != revAfterOlder+1 || revs["assistant.runs.test"] != 1 {
		t.Fatalf("batch CAS: revs=%v saved=%v err=%v", revs, saved, err)
	}
}

func TestManagerWriterLeaseEpochAndFencing(t *testing.T) {
	p1 := open(t)
	p2 := connectTestDB(t)
	ctx := t.Context()

	// Pool 1 acquires epoch 1.
	l1, err := p1.AcquireManagerWriterLease(ctx, "mgr-1", 5*time.Second)
	if err != nil || l1 == nil || l1.Epoch != 1 {
		t.Fatalf("p1 acquire: lease=%+v err=%v", l1, err)
	}
	p1.SetWriterLease(l1)

	// Pool 2 cannot steal a live lease via non-preemptive Acquire.
	if got, err := p2.AcquireManagerWriterLease(ctx, "mgr-2", 5*time.Second); err != nil || got != nil {
		t.Fatalf("expected p2 acquire blocked while l1 live, got %+v %v", got, err)
	}

	// Pool 1 renews and writes cleanly.
	if err := p1.RenewManagerWriterLease(ctx, l1, 5*time.Second); err != nil {
		t.Fatalf("p1 renew: %v", err)
	}
	if err := p1.PutSetting(ctx, "assistant.tasks.lease", []string{"from-p1"}); err != nil {
		t.Fatalf("p1 PutSetting under live lease: %v", err)
	}

	// Pool 1 releases cleanly; Pool 2 acquires epoch 2 (epoch strictly increases across release).
	if err := p1.ReleaseManagerWriterLease(ctx, l1); err != nil {
		t.Fatalf("p1 release: %v", err)
	}
	if err := p1.ReclaimManagerWriterLease(ctx, l1, 5*time.Second); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("released p1 reclaim err = %v, want ErrWriterLeaseLost", err)
	}
	l2, err := p2.AcquireManagerWriterLease(ctx, "mgr-2", 5*time.Second)
	if err != nil || l2 == nil || l2.Epoch != 2 {
		t.Fatalf("p2 acquire after release: lease=%+v err=%v", l2, err)
	}
	p2.SetWriterLease(l2)
	if err := p2.PutSetting(ctx, "assistant.tasks.lease", []string{"from-p2"}); err != nil {
		t.Fatalf("p2 PutSetting under epoch 2: %v", err)
	}

	// Stale Pool 1 (still bound to epoch 1) is atomically fenced on every setting write path.
	if err := p1.PutSetting(ctx, "assistant.tasks.lease", []string{"stale-put"}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale PutSetting err = %v, want ErrWriterLeaseLost", err)
	}
	if err := p1.PutSettings(ctx, map[string]any{"assistant.tasks.lease": []string{"stale-batch"}}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale PutSettings err = %v, want ErrWriterLeaseLost", err)
	}
	if _, err := p1.UpdateSetting(ctx, "assistant.tasks.lease", func(raw json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`["stale-update"]`), nil
	}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale UpdateSetting err = %v, want ErrWriterLeaseLost", err)
	}
	if _, err := p1.CompareSetting(ctx, "assistant.obj.lease", 0, map[string]int{"revision": 1}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale CompareSetting err = %v, want ErrWriterLeaseLost", err)
	}
	if err := p1.PutSettingIfUnset(ctx, "assistant.unset.lease", []string{"stale-unset"}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale PutSettingIfUnset err = %v, want ErrWriterLeaseLost", err)
	}
	var taken []string
	if _, err := p1.TakeSetting(ctx, "assistant.tasks.lease", &taken); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale TakeSetting err = %v, want ErrWriterLeaseLost", err)
	}
	rev2, _, err := p2.SettingWithRevision(ctx, "assistant.tasks.lease", &[]string{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p1.CompareSettingRevision(ctx, "assistant.tasks.lease", rev2, []string{"stale-cas"}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale CompareSettingRevision err = %v, want ErrWriterLeaseLost", err)
	}
	if _, _, err := p1.CompareSettingsRevisions(ctx, map[string]int64{"assistant.tasks.lease": rev2}, map[string]any{"assistant.tasks.lease": []string{"stale-batch-cas"}}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale CompareSettingsRevisions err = %v, want ErrWriterLeaseLost", err)
	}
	if _, _, err := p1.CommitTodoAnswer(ctx, "todo-1", []TodoDecisionRow{{
		ID: "dec-1", TodoID: "todo-1", Question: "Q", Choice: "A", Source: DecisionManual, CreatedAt: time.Now().UTC(),
	}}, map[string]any{"assistant.tasks.lease": []string{"stale-commit"}}, time.Now().UTC()); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale CommitTodoAnswer err = %v, want ErrWriterLeaseLost", err)
	}
	if err := p1.RenewManagerWriterLease(ctx, l1, 5*time.Second); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale RenewManagerWriterLease err = %v, want ErrWriterLeaseLost", err)
	}

	// Pool 2's value stayed untouched.
	var stored []string
	if ok, err := p2.Setting(ctx, "assistant.tasks.lease", &stored); err != nil || !ok || len(stored) != 1 || stored[0] != "from-p2" {
		t.Fatalf("p2 data corrupted: ok=%v stored=%v err=%v", ok, stored, err)
	}

	// Takeover advances epoch to 3 and immediately fences Pool 2.
	l3, err := p1.TakeoverManagerWriterLease(ctx, "mgr-1-takeover", 80*time.Millisecond)
	if err != nil || l3 == nil || l3.Epoch != 3 {
		t.Fatalf("p1 takeover: lease=%+v err=%v", l3, err)
	}
	p1.SetWriterLease(l3)
	if err := p2.PutSetting(ctx, "assistant.tasks.lease", []string{"stale-p2"}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("fenced p2 PutSetting err = %v, want ErrWriterLeaseLost", err)
	}
	if err := p2.RenewManagerWriterLease(ctx, l2, 5*time.Second); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("fenced p2 Renew err = %v, want ErrWriterLeaseLost", err)
	}
	if err := p2.ReclaimManagerWriterLease(ctx, l2, 5*time.Second); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("p2 reclaim after takeover err = %v, want ErrWriterLeaseLost", err)
	}

	// Once l3 expires (80ms TTL), Pool 2 can acquire epoch 4 via normal non-preemptive Acquire.
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	var l4 *ManagerWriterLease
	for l4 == nil {
		got, err := p2.AcquireManagerWriterLease(ctx, "mgr-2-after-expiry", 5*time.Second)
		if err != nil {
			t.Fatalf("p2 acquire after expiry: %v", err)
		}
		if got != nil {
			l4 = got
			break
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("p2 did not acquire lease after short TTL expired")
		}
	}
	if l4.Epoch != 4 {
		t.Fatalf("expected epoch 4 after expiry takeover, got %d", l4.Epoch)
	}
	if err := p1.ReclaimManagerWriterLease(ctx, l3, 5*time.Second); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("p1 reclaim after p2 acquired expired lease err = %v, want ErrWriterLeaseLost", err)
	}
	if err := p1.PutSetting(ctx, "assistant.tasks.lease", []string{"expired-p1"}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("expired p1 PutSetting err = %v, want ErrWriterLeaseLost", err)
	}
}

func poolAcquireCount(d *DB, role PoolRole) int64 {
	for _, p := range d.PoolStats().Pools {
		if p.Role == role.String() {
			return p.AcquireCount
		}
	}
	return -1
}

func TestManagerWriterLeaseUsesControlPoolUnderForegroundSaturation(t *testing.T) {
	_ = open(t)
	ctx := t.Context()

	m1, _ := guardedTestDB(t, ManagerSet,
		WithPoolRole(PoolForeground), WithMaxConns(1),
		WithRolePool(PoolControl, 1))
	m2, _ := guardedTestDB(t, ManagerSet,
		WithPoolRole(PoolForeground), WithMaxConns(1),
		WithRolePool(PoolControl, 1))

	const ttl = 160 * time.Millisecond
	fgBefore := poolAcquireCount(m1, PoolForeground)
	ctlBefore := poolAcquireCount(m1, PoolControl)

	l1, err := m1.AcquireManagerWriterLease(ctx, "mgr-ctl-1", ttl)
	if err != nil || l1 == nil || l1.Epoch != 1 {
		t.Fatalf("m1 acquire: lease=%+v err=%v", l1, err)
	}
	m1.SetWriterLease(l1)
	if gotFG, gotCTL := poolAcquireCount(m1, PoolForeground), poolAcquireCount(m1, PoolControl); gotFG != fgBefore || gotCTL != ctlBefore+1 {
		t.Fatalf("acquire pool counts: fg=%d->%d ctl=%d->%d, want ctl+1 only", fgBefore, gotFG, ctlBefore, gotCTL)
	}

	// Saturate m1's only foreground connection longer than TTL.
	fgHeld, fgRelease := make(chan struct{}), make(chan struct{})
	fgDone := make(chan error, 1)
	go func() {
		fgDone <- m1.Transaction(ctx, func(pgx.Tx) error {
			close(fgHeld)
			<-fgRelease
			return nil
		})
	}()
	<-fgHeld

	// Renew repeatedly across > TTL while fg stays completely blocked.
	for i := range 4 {
		time.Sleep(55 * time.Millisecond)
		var timing WriterLeaseTiming
		if err := m1.RenewManagerWriterLease(WithWriterLeaseTiming(ctx, &timing), l1, ttl); err != nil {
			close(fgRelease)
			<-fgDone
			t.Fatalf("renew %d failed while fg saturated: %v", i+1, err)
		}
		if timing.PoolRole != PoolControl {
			close(fgRelease)
			<-fgDone
			t.Fatalf("renew %d ran on pool %q, want %q", i+1, timing.PoolRole, PoolControl)
		}
	}
	if gotCTL := poolAcquireCount(m1, PoolControl); gotCTL != ctlBefore+5 {
		close(fgRelease)
		<-fgDone
		t.Fatalf("ctl AcquireCount = %d, want %d", gotCTL, ctlBefore+5)
	}

	close(fgRelease)
	if err := <-fgDone; err != nil {
		t.Fatalf("fg holder tx: %v", err)
	}

	// Lease stayed alive through >220ms of fg saturation (longer than 160ms TTL).
	if err := m1.PutSetting(ctx, "assistant.tasks.ctl-alive", []string{"ok"}); err != nil {
		t.Fatalf("PutSetting after fg saturation failed: %v", err)
	}

	// Takeover and Release also route through Control when fg is saturated.
	fg2Held, fg2Release := make(chan struct{}), make(chan struct{})
	fg2Done := make(chan error, 1)
	go func() {
		fg2Done <- m2.Transaction(ctx, func(pgx.Tx) error {
			close(fg2Held)
			<-fg2Release
			return nil
		})
	}()
	<-fg2Held
	defer func() {
		close(fg2Release)
		<-fg2Done
	}()

	ctl2Before := poolAcquireCount(m2, PoolControl)
	l2, err := m2.TakeoverManagerWriterLease(ctx, "mgr-ctl-2", 5*time.Second)
	if err != nil || l2 == nil || l2.Epoch != 2 {
		t.Fatalf("m2 takeover under fg saturation: lease=%+v err=%v", l2, err)
	}
	if err := m2.ReleaseManagerWriterLease(ctx, l2); err != nil {
		t.Fatalf("m2 release under fg saturation: %v", err)
	}
	if gotCTL2 := poolAcquireCount(m2, PoolControl); gotCTL2 != ctl2Before+2 {
		t.Fatalf("m2 ctl AcquireCount = %d, want %d", gotCTL2, ctl2Before+2)
	}
}

func TestManagerWriterLeaseRenewalDistinguishesPoolSaturationVsSQLLock(t *testing.T) {
	_ = open(t)
	ctx := t.Context()

	m, _ := guardedTestDB(t, ManagerSet,
		WithPoolRole(PoolForeground), WithMaxConns(1),
		WithRolePool(PoolControl, 1),
		WithDefaultAcquireWait(120*time.Millisecond),
		WithSessionTimeouts(5*time.Second, 120*time.Millisecond))

	l, err := m.AcquireManagerWriterLease(ctx, "mgr-diag", 5*time.Second)
	if err != nil || l == nil {
		t.Fatalf("acquire: lease=%+v err=%v", l, err)
	}

	// 1) Pool saturation with caller deadline -> Phase=pool_acquire, context.DeadlineExceeded, NOT ErrWriterLeaseLost.
	ctlConn, err := m.pool.Acquire(Control(ctx))
	if err != nil {
		t.Fatalf("hold ctl conn: %v", err)
	}
	rctx, rcancel := context.WithTimeout(ctx, 80*time.Millisecond)
	err = m.RenewManagerWriterLease(rctx, l, 5*time.Second)
	rcancel()
	if err == nil || errors.Is(err, ErrWriterLeaseLost) || !errors.Is(err, context.DeadlineExceeded) {
		ctlConn.Release()
		t.Fatalf("deadline pool saturation err = %v, want DeadlineExceeded (not ErrWriterLeaseLost)", err)
	}
	var wlErr *WriterLeaseError
	if !errors.As(err, &wlErr) || wlErr.Phase != WriterLeasePhasePoolAcquire || wlErr.PoolRole != PoolControl || wlErr.ExecDur != 0 {
		ctlConn.Release()
		t.Fatalf("deadline pool saturation WriterLeaseError = %+v, want Phase=pool_acquire PoolRole=ctl ExecDur=0", wlErr)
	}

	// 2) Pool saturation without caller deadline -> Phase=pool_acquire, ErrPoolSaturated, NOT ErrWriterLeaseLost.
	err = m.RenewManagerWriterLease(ctx, l, 5*time.Second)
	ctlConn.Release()
	if !errors.Is(err, ErrPoolSaturated) || errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("unbounded pool saturation err = %v, want ErrPoolSaturated (not ErrWriterLeaseLost)", err)
	}
	wlErr = nil
	if !errors.As(err, &wlErr) || wlErr.Phase != WriterLeasePhasePoolAcquire || wlErr.PoolRole != PoolControl {
		t.Fatalf("unbounded pool saturation WriterLeaseError = %+v, want Phase=pool_acquire PoolRole=ctl", wlErr)
	}

	// 3) Pool free, Postgres row lock held on assistant.writer_lease -> Phase=sql_exec, SQLSTATE 55P03, NOT ErrWriterLeaseLost.
	locker := connectTestDB(t)
	rowLocked, releaseRow := make(chan struct{}), make(chan struct{})
	lockDone := make(chan error, 1)
	go func() {
		lockDone <- locker.Transaction(ctx, func(tx pgx.Tx) error {
			var one int
			if err := tx.QueryRow(ctx, `SELECT 1 FROM settings WHERE key = $1 FOR UPDATE`, ManagerWriterLeaseKey).Scan(&one); err != nil {
				return err
			}
			close(rowLocked)
			<-releaseRow
			return nil
		})
	}()
	<-rowLocked

	err = m.RenewManagerWriterLease(ctx, l, 5*time.Second)
	close(releaseRow)
	if lerr := <-lockDone; lerr != nil {
		t.Fatalf("locker tx: %v", lerr)
	}
	if err == nil || errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("SQL lock failure err = %v, want non-lease-lost SQL error", err)
	}
	wlErr = nil
	if !errors.As(err, &wlErr) || wlErr.Phase != WriterLeasePhaseSQLExec || wlErr.PoolRole != PoolControl {
		t.Fatalf("SQL lock WriterLeaseError = %+v, want Phase=sql_exec PoolRole=ctl", wlErr)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("SQL lock error = %v, want SQLSTATE 55P03", err)
	}

	// 4) Lease superseded -> Phase=sql_exec AND errors.Is(err, ErrWriterLeaseLost) preserved.
	if _, err := locker.TakeoverManagerWriterLease(ctx, "mgr-takeover", 5*time.Second); err != nil {
		t.Fatalf("takeover: %v", err)
	}
	err = m.RenewManagerWriterLease(ctx, l, 5*time.Second)
	if !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("superseded renew err = %v, want ErrWriterLeaseLost", err)
	}
	wlErr = nil
	if !errors.As(err, &wlErr) || wlErr.Phase != WriterLeasePhaseSQLExec || wlErr.PoolRole != PoolControl {
		t.Fatalf("superseded renew WriterLeaseError = %+v, want Phase=sql_exec PoolRole=ctl", wlErr)
	}
}

func TestManagerWriterLeaseFallbackWithoutControlPool(t *testing.T) {
	_ = open(t)
	ctx := t.Context()

	// No WithRolePool(PoolControl, ...): Control(ctx) falls back cleanly to primary pool.
	m, _ := guardedTestDB(t, ManagerSet, WithPoolRole(PoolForeground), WithMaxConns(1))
	fgBefore := poolAcquireCount(m, PoolForeground)

	var timing WriterLeaseTiming
	l, err := m.AcquireManagerWriterLease(WithWriterLeaseTiming(ctx, &timing), "mgr-fallback", 5*time.Second)
	if err != nil || l == nil || l.Epoch != 1 {
		t.Fatalf("fallback acquire: lease=%+v err=%v", l, err)
	}
	if timing.PoolRole != PoolForeground || poolAcquireCount(m, PoolForeground) != fgBefore+1 {
		t.Fatalf("expected fallback onto primary fg pool, timing=%+v fg=%d->%d", timing, fgBefore, poolAcquireCount(m, PoolForeground))
	}
	if err := m.RenewManagerWriterLease(ctx, l, 5*time.Second); err != nil {
		t.Fatalf("fallback renew: %v", err)
	}
	l2, err := m.TakeoverManagerWriterLease(ctx, "mgr-fallback-2", 5*time.Second)
	if err != nil || l2 == nil || l2.Epoch != 2 {
		t.Fatalf("fallback takeover: lease=%+v err=%v", l2, err)
	}
	if err := m.ReleaseManagerWriterLease(ctx, l2); err != nil {
		t.Fatalf("fallback release: %v", err)
	}
}

func TestManagerWriterLeaseReclaimsUnclaimedExpiry(t *testing.T) {
	d := open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	l, err := d.AcquireManagerWriterLease(ctx, "mgr-1", 200*time.Millisecond)
	if err != nil || l == nil {
		t.Fatalf("acquire: lease=%+v err=%v", l, err)
	}
	before := *l
	d.SetWriterLease(l)
	waitForWriterLeaseExpiry(t, ctx, d, before.ExpiresAt)

	if err := d.RenewManagerWriterLease(ctx, l, 5*time.Second); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("renew after expiry err = %v, want ErrWriterLeaseLost", err)
	}
	const key = "assistant.tasks.lease"
	if err := d.PutSetting(ctx, key, []string{"expired"}); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("write before reclaim err = %v, want ErrWriterLeaseLost", err)
	}
	if err := d.ReclaimManagerWriterLease(ctx, l, 5*time.Second); err != nil {
		t.Fatalf("reclaim expired lease: %v", err)
	}
	if l.Epoch != before.Epoch || l.Token != before.Token || l.Holder != before.Holder || !l.ExpiresAt.After(before.ExpiresAt) {
		t.Fatalf("reclaim should only extend expiry: before=%+v after=%+v", before, l)
	}
	if err := d.PutSetting(ctx, key, []string{"reclaimed"}); err != nil {
		t.Fatalf("write after reclaim: %v", err)
	}

	reclaimedExpiry := l.ExpiresAt
	if err := d.ReclaimManagerWriterLease(ctx, l, 200*time.Millisecond); err != nil {
		t.Fatalf("reclaim already extended lease: %v", err)
	}
	if l.ExpiresAt.Before(reclaimedExpiry) {
		t.Fatalf("delayed reclaim shortened expiry from %v to %v", reclaimedExpiry, l.ExpiresAt)
	}
}

func TestManagerWriterLeaseReclaimRejectsStaleLeaseForSameHolder(t *testing.T) {
	p1 := open(t)
	p2 := connectTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	const holder = "mgr-1"
	l1, err := p1.AcquireManagerWriterLease(ctx, holder, 200*time.Millisecond)
	if err != nil || l1 == nil {
		t.Fatalf("initial acquire: lease=%+v err=%v", l1, err)
	}
	p1.SetWriterLease(l1)
	waitForWriterLeaseExpiry(t, ctx, p1, l1.ExpiresAt)

	l2, err := p2.AcquireManagerWriterLease(ctx, holder, 5*time.Second)
	if err != nil || l2 == nil {
		t.Fatalf("same-holder acquire after expiry: lease=%+v err=%v", l2, err)
	}
	if l2.Epoch != l1.Epoch+1 {
		t.Fatalf("new lease epoch = %d, want %d", l2.Epoch, l1.Epoch+1)
	}
	if l2.Token == l1.Token {
		t.Fatal("same-holder acquire reused the old token")
	}
	p2.SetWriterLease(l2)

	if err := p1.ReclaimManagerWriterLease(ctx, l1, 5*time.Second); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale reclaim after same-holder acquire err = %v, want ErrWriterLeaseLost", err)
	}
	const key = "assistant.tasks.lease"
	if err := p1.PutSetting(ctx, key, "stale"); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("write under stale lease err = %v, want ErrWriterLeaseLost", err)
	}
	if err := p2.PutSetting(ctx, key, "current"); err != nil {
		t.Fatalf("write under current lease: %v", err)
	}
	if err := p2.ReclaimManagerWriterLease(ctx, l2, 5*time.Second); err != nil {
		t.Fatalf("reclaim current lease: %v", err)
	}
}

func TestManagerWriterLeaseAcquireRacesReclaim(t *testing.T) {
	owner := open(t)
	contender := connectTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lease, err := owner.AcquireManagerWriterLease(ctx, "mgr-1", 200*time.Millisecond)
	if err != nil || lease == nil {
		t.Fatalf("acquire: lease=%+v err=%v", lease, err)
	}
	owner.SetWriterLease(lease)
	waitForWriterLeaseExpiry(t, ctx, owner, lease.ExpiresAt)

	start := make(chan struct{})
	var race sync.WaitGroup
	var next *ManagerWriterLease
	var acquireErr, reclaimErr error
	race.Go(func() {
		<-start
		next, acquireErr = contender.AcquireManagerWriterLease(ctx, "mgr-2", 5*time.Second)
	})
	race.Go(func() {
		<-start
		reclaimErr = owner.ReclaimManagerWriterLease(ctx, lease, 5*time.Second)
	})
	close(start)
	race.Wait()

	if acquireErr != nil {
		t.Fatalf("competing acquire: %v", acquireErr)
	}
	const key = "assistant.tasks.lease"
	if next == nil {
		if reclaimErr != nil {
			t.Fatalf("acquire was blocked but reclaim failed: %v", reclaimErr)
		}
		if err := owner.PutSetting(ctx, key, "reclaimed"); err != nil {
			t.Fatalf("reclaimed writer could not write: %v", err)
		}
		return
	}
	if !errors.Is(reclaimErr, ErrWriterLeaseLost) {
		t.Fatalf("acquire won and reclaim returned %v, want ErrWriterLeaseLost", reclaimErr)
	}
	if err := owner.PutSetting(ctx, key, "expired"); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("write by old owner returned %v, want ErrWriterLeaseLost", err)
	}
	contender.SetWriterLease(next)
	if err := contender.PutSetting(ctx, key, "acquired"); err != nil {
		t.Fatalf("new owner could not write: %v", err)
	}
}

func waitForWriterLeaseExpiry(t *testing.T, ctx context.Context, d *DB, expiry time.Time) {
	t.Helper()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		var expired bool
		if err := d.pool.QueryRow(ctx, `SELECT clock_timestamp() >= $1::timestamptz`, expiry).Scan(&expired); err != nil {
			t.Fatalf("check lease expiry: %v", err)
		}
		if expired {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("lease did not expire")
		}
	}
}
