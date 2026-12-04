package assistant

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

const (
	defaultWriterLeaseTTL            = 15 * time.Second
	defaultWriterLeaseRetry          = 250 * time.Millisecond
	defaultWriterLeaseReleaseTimeout = 3 * time.Second
	defaultShutdownDrainTimeout      = 5 * time.Second
)

// managerWriterLeaseStore is the subset of *db.DB used to coordinate a single active manager writer epoch.
type managerWriterLeaseStore interface {
	AcquireManagerWriterLease(ctx context.Context, holder string, ttl time.Duration) (*db.ManagerWriterLease, error)
	TakeoverManagerWriterLease(ctx context.Context, holder string, ttl time.Duration) (*db.ManagerWriterLease, error)
	RenewManagerWriterLease(ctx context.Context, lease *db.ManagerWriterLease, ttl time.Duration) error
	ReleaseManagerWriterLease(ctx context.Context, lease *db.ManagerWriterLease) error
	SetWriterLease(lease *db.ManagerWriterLease)
}

// settingRevisionCAS is the row-revision compare-and-set interface exposed by *db.DB and repositorystore.Store.
type settingRevisionCAS interface {
	SettingWithRevision(ctx context.Context, key string, out any) (int64, bool, error)
	CompareSettingRevision(ctx context.Context, key string, expectedRev int64, value any) (int64, bool, error)
}

// settingBatchRevisionCAS extends settingRevisionCAS with atomic multi-key revision-checked writes.
type settingBatchRevisionCAS interface {
	settingRevisionCAS
	CompareSettingsRevisions(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error)
}

func writerLeaseHolderID(managerID string) string {
	if managerID == "" {
		managerID = "assistant"
	}
	return fmt.Sprintf("%s-%s", managerID, randomHex(8))
}

func writerLeaseSlowThreshold(ttl time.Duration) time.Duration {
	interval := max(ttl/3, 50*time.Millisecond)
	return min(max(interval/2, 25*time.Millisecond), time.Second)
}

func writerLeasePoolName(role db.PoolRole) string {
	if name := role.String(); name != "" {
		return name
	}
	return "primary"
}

func writerLeaseDiag(timing *db.WriterLeaseTiming, err error, total time.Duration) string {
	var wlErr *db.WriterLeaseError
	if errors.As(err, &wlErr) {
		return fmt.Sprintf("phase=%s pool=%s acquire=%s sql_exec=%s total=%s",
			wlErr.Phase, writerLeasePoolName(wlErr.PoolRole),
			wlErr.AcquireDur.Round(time.Millisecond),
			wlErr.ExecDur.Round(time.Millisecond),
			total.Round(time.Millisecond))
	}
	if timing != nil && (timing.AcquireDur > 0 || timing.ExecDur > 0 || timing.PoolRole != (db.PoolRole{})) {
		phase := db.WriterLeasePhasePoolAcquire
		if timing.ExecDur > timing.AcquireDur {
			phase = db.WriterLeasePhaseSQLExec
		}
		return fmt.Sprintf("phase=%s pool=%s acquire=%s sql_exec=%s total=%s",
			phase, writerLeasePoolName(timing.PoolRole),
			timing.AcquireDur.Round(time.Millisecond),
			timing.ExecDur.Round(time.Millisecond),
			total.Round(time.Millisecond))
	}
	if errors.Is(err, db.ErrPoolSaturated) {
		return fmt.Sprintf("phase=%s total=%s", db.WriterLeasePhasePoolAcquire, total.Round(time.Millisecond))
	}
	return fmt.Sprintf("phase=unknown total=%s", total.Round(time.Millisecond))
}

// acquireManagerWriterLease waits until no other live manager holds the writer lease, acquires a new strictly
// increasing epoch, and binds it on store so all subsequent setting writes are atomically fenced.
func acquireManagerWriterLease(ctx context.Context, store managerWriterLeaseStore, holder string, ttl, retry time.Duration, logf func(string, ...any)) (*db.ManagerWriterLease, error) {
	if ttl <= 0 {
		ttl = defaultWriterLeaseTTL
	}
	if retry <= 0 {
		retry = defaultWriterLeaseRetry
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	ctlCtx := db.Control(ctx)
	slowThreshold := writerLeaseSlowThreshold(ttl)
	loggedWait := false
	var ticker *time.Ticker
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()
	for {
		var timing db.WriterLeaseTiming
		callCtx := db.WithWriterLeaseTiming(ctlCtx, &timing)
		callStart := time.Now()
		lease, err := store.AcquireManagerWriterLease(callCtx, holder, ttl)
		totalDur := time.Since(callStart)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			logf("writer lease acquire failed (retrying, %s): %v", writerLeaseDiag(&timing, err, totalDur), err)
		} else if lease != nil {
			if totalDur >= slowThreshold {
				logf("writer lease acquire slow (epoch %d, %s)", lease.Epoch, writerLeaseDiag(&timing, nil, totalDur))
			}
			store.SetWriterLease(lease)
			return lease, nil
		} else {
			if totalDur >= slowThreshold {
				logf("writer lease acquire probe slow (%s)", writerLeaseDiag(&timing, nil, totalDur))
			}
			if !loggedWait {
				loggedWait = true
				logf("writer lease held by another active manager; waiting for release or expiry")
			}
		}
		if ticker == nil {
			ticker = time.NewTicker(retry)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// startWriterLeaseRenewal keeps lease extended until stop is called or ctx ends. If the lease is lost
// (superseded by a newer epoch or expired), onLost is invoked immediately so the stale manager stops.
func startWriterLeaseRenewal(ctx context.Context, store managerWriterLeaseStore, lease *db.ManagerWriterLease, ttl time.Duration, onLost func(), logf func(string, ...any)) func() {
	if ttl <= 0 {
		ttl = defaultWriterLeaseTTL
	}
	interval := max(ttl/3, 50*time.Millisecond)
	slowThreshold := writerLeaseSlowThreshold(ttl)
	if logf == nil {
		logf = func(string, ...any) {}
	}
	renewCtx, cancel := context.WithCancel(db.Control(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-t.C:
			}
			var timing db.WriterLeaseTiming
			callCtx, callCancel := context.WithTimeout(db.WithWriterLeaseTiming(renewCtx, &timing), min(interval, 5*time.Second))
			callStart := time.Now()
			err := store.RenewManagerWriterLease(callCtx, lease, ttl)
			totalDur := time.Since(callStart)
			callCancel()
			if err == nil {
				if totalDur >= slowThreshold {
					logf("writer lease renew slow (epoch %d, %s)", lease.Epoch, writerLeaseDiag(&timing, nil, totalDur))
				}
				continue
			}
			if errors.Is(err, db.ErrWriterLeaseLost) {
				logf("writer lease lost (epoch %d superseded or expired, %s): stopping manager", lease.Epoch, writerLeaseDiag(&timing, err, totalDur))
				if onLost != nil {
					onLost()
				}
				return
			}
			if renewCtx.Err() != nil {
				return
			}
			logf("writer lease renew failed (epoch %d, %s): %v", lease.Epoch, writerLeaseDiag(&timing, err, totalDur), err)
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// releaseManagerWriterLease marks lease as released in Postgres (preserving epoch monotonicity) and clears the pool fence.
func releaseManagerWriterLease(store managerWriterLeaseStore, lease *db.ManagerWriterLease, logf func(string, ...any)) {
	if store == nil || lease == nil {
		return
	}
	var timing db.WriterLeaseTiming
	relCtx, cancel := context.WithTimeout(db.WithWriterLeaseTiming(db.Control(context.Background()), &timing), defaultWriterLeaseReleaseTimeout)
	defer cancel()
	callStart := time.Now()
	if err := store.ReleaseManagerWriterLease(relCtx, lease); err != nil && logf != nil {
		logf("writer lease release (epoch %d, %s): %v", lease.Epoch, writerLeaseDiag(&timing, err, time.Since(callStart)), err)
	}
	store.SetWriterLease(nil)
}

func (s *Service) setWriterLeaseLostHandler(fn func()) {
	if fn == nil {
		s.onWriterLeaseLost.Store(nil)
		return
	}
	s.onWriterLeaseLost.Store(&fn)
}

func (s *Service) observeStoreWriteErr(err error) {
	if !errors.Is(err, db.ErrWriterLeaseLost) {
		return
	}
	s.writerLeaseLostOnce.Do(func() {
		s.logf("writer lease lost during state write: stopping manager")
		if fn := s.onWriterLeaseLost.Load(); fn != nil && *fn != nil {
			(*fn)()
		}
	})
}

func (s *Service) shutdownDrainBudget() time.Duration {
	if s.shutdownDrain > 0 {
		return s.shutdownDrain
	}
	return defaultShutdownDrainTimeout
}

// drainInflight marks stopping, disarms relay/supervise timers, and waits up to timeout for tracked work.
func (s *Service) drainInflight(timeout time.Duration) bool {
	s.stopping.Store(true)
	b := &s.relays
	b.mu.Lock()
	for id, t := range b.holds {
		if t != nil {
			t.Stop()
		}
		delete(b.holds, id)
	}
	b.mu.Unlock()
	s.supervise.mu.Lock()
	s.supervise.stopped = true
	if s.supervise.timer != nil {
		s.supervise.timer.Stop()
		s.supervise.timer, s.supervise.timerAt = nil, time.Time{}
	}
	s.supervise.mu.Unlock()
	if timeout <= 0 {
		timeout = defaultShutdownDrainTimeout
	}
	done := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		wg.Go(s.sched.inflight.Wait)
		wg.Go(s.relays.inflight.Wait)
		wg.Go(s.stopSuperviseTimers)
		wg.Go(func() { s.parkWatchSweep.Lock(); s.parkWatchSweep.Unlock() })
		wg.Go(s.notifs.deliveryWG.Wait)
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		s.logf("shutdown: timed out after %s waiting for in-flight work (%d scheduled task(s), %d relay handler(s) still running)",
			timeout, s.sched.inflightCount.Load(), s.relays.inflightCount.Load())
		return false
	}
}
