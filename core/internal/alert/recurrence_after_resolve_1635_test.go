package alert_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/alert"
)

type recurrenceSink struct {
	every time.Duration

	holdDeliver chan struct{}
	holdRefresh chan struct{}
	delivers    atomic.Int32
	refreshes   atomic.Int32

	mu     sync.Mutex
	events []seen
}

func (s *recurrenceSink) note(kind, scope string) {
	s.mu.Lock()
	s.events = append(s.events, seen{kind, scope})
	s.mu.Unlock()
}

func (s *recurrenceSink) Deliver(ctx context.Context, a alert.Alert) error {
	if s.delivers.Add(1) == 1 && s.holdDeliver != nil {
		select {
		case <-s.holdDeliver:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.note("deliver", a.Scope)
	return nil
}

func (s *recurrenceSink) RefreshInterval() time.Duration { return s.every }

func (s *recurrenceSink) Refresh(ctx context.Context, a alert.Alert, _ time.Time) error {
	if s.refreshes.Add(1) == 1 && s.holdRefresh != nil {
		select {
		case <-s.holdRefresh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.note("refresh", a.Scope)
	return nil
}

func (s *recurrenceSink) Resolve(_ context.Context, a alert.Alert, _ time.Time) error {
	s.note("resolve", a.Scope)
	return nil
}

func (s *recurrenceSink) order(scope string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.events {
		if e.scope == scope {
			out = append(out, e.kind)
		}
	}
	return out
}

type observer struct {
	d      *alert.Dispatcher
	passes sync.WaitGroup
}

func (o *observer) start(ctx context.Context, conditions []alert.Condition, now time.Time) {
	o.passes.Add(1)
	go func() {
		defer o.passes.Done()
		o.d.Observe(ctx, conditions, nil, now)
	}()
}

func (o *observer) finish(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() { o.passes.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("an Observe pass never returned")
	}
}

func firingCount(d *alert.Dispatcher) func() bool {
	return func() bool { return len(d.FiringSnapshot()) == 1 }
}

func firingNone(d *alert.Dispatcher) func() bool {
	return func() bool { return len(d.FiringSnapshot()) == 0 }
}

func TestRecurrenceWaitsForTheResolveOfAFirstDeliveryInFlight_1635(t *testing.T) {
	sink := &recurrenceSink{every: time.Minute, holdDeliver: make(chan struct{})}
	d := alert.NewDispatcher(sink, nil)
	o := &observer{d: d}
	c := conds(1)
	scope := c[0].Scope
	now := time.Now()

	o.start(context.Background(), c, now)
	waitFor(t, "the first delivery to be out", 5*time.Second, func() bool { return sink.delivers.Load() >= 1 })
	o.start(context.Background(), nil, now)
	waitFor(t, "the resolving pass to forget the alert", 5*time.Second, firingNone(d))
	o.start(context.Background(), c, now)
	waitFor(t, "the recurrence to be observed", 5*time.Second, firingCount(d))
	close(sink.holdDeliver)
	o.finish(t)

	want := []string{"deliver", "resolve", "deliver"}
	if got := sink.order(scope); !slices.Equal(got, want) {
		t.Errorf("the receiver saw %v, want %v: its last event must be the recurrence's deliver", got, want)
	}
}

func TestRecurrenceWaitsForTheResolveOfARefreshInFlight_1635(t *testing.T) {
	sink := &recurrenceSink{every: time.Minute, holdRefresh: make(chan struct{})}
	d := alert.NewDispatcher(sink, nil)
	o := &observer{d: d}
	c := conds(1)
	scope := c[0].Scope
	start := time.Now()
	later := start.Add(2 * time.Minute)

	d.Observe(context.Background(), c, nil, start)
	o.start(context.Background(), c, later)
	waitFor(t, "the refresh to be out", 5*time.Second, func() bool { return sink.refreshes.Load() >= 1 })
	o.start(context.Background(), nil, later)
	waitFor(t, "the resolving pass to forget the alert", 5*time.Second, firingNone(d))
	o.start(context.Background(), c, later)
	waitFor(t, "the recurrence to be observed", 5*time.Second, firingCount(d))
	close(sink.holdRefresh)
	o.finish(t)

	want := []string{"deliver", "refresh", "resolve", "deliver"}
	if got := sink.order(scope); !slices.Equal(got, want) {
		t.Errorf("the receiver saw %v, want %v: its last event must be the recurrence's deliver", got, want)
	}
}

func TestRecurrenceDeliversAtOnceWhenNothingWasInFlight_1635(t *testing.T) {
	sink := &recurrenceSink{every: time.Minute}
	d := alert.NewDispatcher(sink, nil)
	c := conds(1)
	now := time.Now()

	d.Observe(context.Background(), c, nil, now)
	d.Observe(context.Background(), nil, nil, now)
	d.Observe(context.Background(), c, nil, now)

	want := []string{"deliver", "resolve", "deliver"}
	if got := sink.order(c[0].Scope); !slices.Equal(got, want) {
		t.Errorf("the receiver saw %v, want %v", got, want)
	}
}

func TestRecurrenceIsNotHeldByAResolveThatWasCancelled_1635(t *testing.T) {
	sink := &recurrenceSink{every: time.Minute, holdDeliver: make(chan struct{})}
	d := alert.NewDispatcher(sink, nil)
	o := &observer{d: d}
	c := conds(1)
	scope := c[0].Scope
	now := time.Now()

	o.start(context.Background(), c, now)
	waitFor(t, "the first delivery to be out", 5*time.Second, func() bool { return sink.delivers.Load() >= 1 })
	resolveCtx, cancelResolve := context.WithCancel(context.Background())
	o.start(resolveCtx, nil, now)
	waitFor(t, "the resolving pass to forget the alert", 5*time.Second, firingNone(d))
	o.start(context.Background(), c, now)
	waitFor(t, "the recurrence to be observed", 5*time.Second, firingCount(d))
	cancelResolve()
	waitFor(t, "the recurrence to reach the receiver", 5*time.Second, func() bool { return slices.Contains(sink.order(scope), "deliver") })
	close(sink.holdDeliver)
	o.finish(t)

	if slices.Contains(sink.order(scope), "resolve") {
		t.Errorf("the receiver saw %v, but the cancelled pass never sent its resolve", sink.order(scope))
	}
}

func TestRecurrenceStopsWaitingWhenItsOwnPassIsCancelled_1635(t *testing.T) {
	sink := &recurrenceSink{every: time.Minute, holdDeliver: make(chan struct{})}
	d := alert.NewDispatcher(sink, nil)
	o := &observer{d: d}
	c := conds(1)
	scope := c[0].Scope
	now := time.Now()

	o.start(context.Background(), c, now)
	waitFor(t, "the first delivery to be out", 5*time.Second, func() bool { return sink.delivers.Load() >= 1 })
	o.start(context.Background(), nil, now)
	waitFor(t, "the resolving pass to forget the alert", 5*time.Second, firingNone(d))
	recurrenceCtx, stopRecurrence := context.WithCancel(context.Background())
	recurrence := &observer{d: d}
	recurrence.start(recurrenceCtx, c, now)
	waitFor(t, "the recurrence to be observed", 5*time.Second, firingCount(d))
	stopRecurrence()
	recurrence.finish(t)

	if got := sink.delivers.Load(); got != 1 {
		t.Errorf("the receiver got %d deliveries, want only the first: a stopped pass must not send the recurrence", got)
	}
	for key, delivered := range d.FiringSnapshot() {
		if delivered {
			t.Errorf("the recurrence %s reads as delivered after its pass stopped, so no later pass would retry it", key)
		}
	}
	close(sink.holdDeliver)
	o.finish(t)

	want := []string{"deliver", "resolve"}
	if got := sink.order(scope); !slices.Equal(got, want) {
		t.Errorf("the receiver saw %v, want %v", got, want)
	}
}
