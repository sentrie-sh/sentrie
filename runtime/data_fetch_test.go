// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// bubble runs fn with a fake clock, where synctest.Wait returns once every
// goroutine of fn is blocked. The executor is built outside it.
func (s *RuntimeTestSuite) bubble(fn func(ctx context.Context, r *require.Assertions)) {
	synctest.Test(s.T(), func(t *testing.T) { fn(t.Context(), require.New(t)) })
}

// requireLoadFailed: a decision's error says that the load failed but not why,
// since API clients see it.
func requireLoadFailed(r *require.Assertions, err error, why string) {
	r.ErrorContains(err, ", and loading it failed; the log says why")
	r.NotContains(err.Error(), why)
}

type loaded struct {
	values map[string]any
	err    error
	panics bool
}

// heldFetch is a Fetch whose load returns when the test says so.
type heldFetch struct {
	calls  atomic.Int32
	answer chan loaded
	done   chan error // what Fetch returned
}

func newHeldFetch() *heldFetch {
	return &heldFetch{answer: make(chan loaded), done: make(chan error, 1)}
}

func (h *heldFetch) load(ctx context.Context) (DataDelivery, error) {
	h.calls.Add(1)
	select {
	case a := <-h.answer:
		if a.panics {
			panic("load panicked")
		}
		// The bind is Fetch's, and the time is that of the answer.
		return delivery(fmt.Sprint("v", h.calls.Load()), time.Now(), a.values), a.err
	case <-ctx.Done():
		return DataDelivery{}, ctx.Err()
	}
}

// startFetch starts a fetch and returns once it is running.
func startFetch(ctx context.Context, exec *executorImpl, bind string, names ...string) *heldFetch {
	h := newHeldFetch()
	go func() { h.done <- exec.data.Fetch(ctx, bind, names, h.load) }()
	synctest.Wait()
	return h
}

// end answers the load and returns what Fetch returned.
func (h *heldFetch) end(a loaded) error {
	h.answer <- a
	return <-h.done
}

type ruleResult struct {
	out *ExecutorOutput
	err error
}

func startRule(ctx context.Context, exec *executorImpl, policy, rule string) <-chan ruleResult {
	ch := make(chan ruleResult, 1)
	go func() {
		out, err := exec.ExecRule(ctx, "a", policy, rule, nil)
		ch <- ruleResult{out, err}
	}()
	return ch
}

func requireWaiting[T any](r *require.Assertions, ch <-chan T) {
	synctest.Wait()
	select {
	case got := <-ch:
		r.FailNow("answered instead of waiting", "%+v", got)
	default:
	}
}

func requireValue(r *require.Assertions, want any, got ruleResult) {
	r.NoError(got.err)
	r.Equal(fmt.Sprint(want), fmt.Sprint(got.out.Decision.Value.Any()))
}

const fetchPack = `namespace a
data x: number
data aged: number max_age "1h"
data here: number default "n.json"
policy p {
  fact limit?: number default data x
  rule r = data x
  rule aged = data aged
  rule here = data here
  rule other = true
  export decision of r
  export decision of aged
  export decision of here
  export decision of other
}
policy mixed {
  fact who: string
  fact limit?: number default data x
  rule r = limit
  export decision of r
}
policy facts {
  fact limit?: number default data x
  rule r = limit + 1
  export decision of r
}
`

func (s *RuntimeTestSuite) fetchExecutor(opts ...NewExecutorOption) *executorImpl {
	exec := s.newTempPackExecutor(map[string]string{"n.json": `0`, "a.sentrie": fetchPack}, opts...)
	s.T().Cleanup(func() { _ = exec.Close() })
	return exec
}

func (s *RuntimeTestSuite) TestDataReadWaitsForARunningFetch() {
	exec := s.fetchExecutor()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		fetch := startFetch(ctx, exec, "feed", "a/x")
		read := startRule(ctx, exec, "p", "r")
		requireWaiting(r, read)

		r.NoError(fetch.end(loaded{values: map[string]any{"a/x": 7}}))
		got := <-read
		requireValue(r, 7, got)
		r.Equal([]tracedData{{Name: "a/x", Bind: "feed", Version: "v1"}}, got.out.RuleNode.Meta["data"])
	})
}

func (s *RuntimeTestSuite) TestDataReadFailsWhenTheFetchBringsNoValue() {
	exec := s.fetchExecutor()
	for name, tc := range map[string]struct {
		answer   loaded
		fetchErr string // what Fetch returns, and the read repeats
	}{
		"load fails":  {answer: loaded{err: errors.New("connection refused")}, fetchErr: "connection refused"},
		"name absent": {answer: loaded{values: map[string]any{"a/aged": 1}}},
		"wrong type":  {answer: loaded{values: map[string]any{"a/x": "seven"}}, fetchErr: "does not match its declared type"},
	} {
		s.Run(name, func() {
			exec.data = &DataStore{exec: exec}
			s.bubble(func(ctx context.Context, r *require.Assertions) {
				fetch := startFetch(ctx, exec, "feed", "a/x")
				read := startRule(ctx, exec, "p", "r")
				requireWaiting(r, read)

				err := fetch.end(tc.answer)
				got := <-read
				r.ErrorIs(got.err, ErrDataNotReady)
				r.ErrorContains(got.err, "data 'a/x' cannot be read: it has no value yet")
				r.Equal(http.StatusServiceUnavailable, ErrorStatus(got.err))
				if tc.fetchErr == "" {
					r.NoError(err)
					r.NotContains(got.err.Error(), "loading it failed")
					return
				}
				r.ErrorContains(err, tc.fetchErr)
				requireLoadFailed(r, got.err, tc.fetchErr)
			})
		})
	}
}

func (s *RuntimeTestSuite) TestDataReadWaitsOnlyWhenItIsNeededAndCanHelp() {
	exec := s.fetchExecutor()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		start := time.Now()
		get := func(rule string) (any, error) {
			out, err := exec.ExecRule(ctx, "a", "p", rule, map[string]any{"limit": 0})
			return out.Decision.Value.Any(), err
		}
		_, err := get("r")
		r.ErrorIs(err, ErrDataNotReady, "no fetch is running")
		r.Zero(time.Since(start))

		r.NoError(exec.data.Deliver(ctx, delivery("v0", time.Now(), map[string]any{"a/aged": 1})))
		fetch := startFetch(ctx, exec, "feed", "a/x", "a/aged", "a/here")
		start = time.Now()
		for rule, want := range map[string]string{"here": "0", "aged": "1", "other": "true"} {
			v, err := get(rule)
			r.NoError(err, rule)
			r.Equal(want, fmt.Sprint(v), "%s answers during a fetch", rule)
		}
		r.Zero(time.Since(start), "nothing waited")

		time.Sleep(2 * time.Hour) // aged is stale now
		read := startRule(ctx, exec, "p", "aged")
		requireWaiting(r, read)
		r.NoError(fetch.end(loaded{values: map[string]any{"a/x": 1, "a/aged": 2}}))
		requireValue(r, 2, <-read)

		time.Sleep(2 * time.Hour)
		_, err = get("aged")
		r.ErrorIs(err, ErrDataNotReady, "stale, and the fetch has ended")
	})
}

func (s *RuntimeTestSuite) TestDataWaitEndsWithTheDecision() {
	exec := s.fetchExecutor(WithEvalTimeout(3 * time.Second))
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		fetch := startFetch(ctx, exec, "feed", "a/x")

		start := time.Now()
		_, err := exec.ExecRule(ctx, "a", "p", "r", map[string]any{"limit": 0})
		r.Equal(3*time.Second, time.Since(start))
		r.ErrorIs(err, ErrDataNotReady)
		r.ErrorIs(err, context.DeadlineExceeded)
		r.ErrorContains(err, "data 'a/x' is still being fetched")
		r.Equal(http.StatusServiceUnavailable, ErrorStatus(err))

		callerCtx, cancel := context.WithCancel(ctx)
		read := startRule(callerCtx, exec, "p", "r")
		requireWaiting(r, read)
		cancel()
		got := <-read
		r.ErrorIs(got.err, ErrDataNotReady)
		r.ErrorIs(got.err, context.Canceled)

		r.NoError(fetch.end(loaded{values: map[string]any{"a/x": 1}}), "the load outlives the reads")
	})
}

// A read waits for one fetch: once that fails the rule fails, though another
// bind that names the same declaration is still loading.
func (s *RuntimeTestSuite) TestDataReadWaitsForOneFetchOnly() {
	exec := s.fetchExecutor()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		first := startFetch(ctx, exec, "one", "a/x")
		read := startRule(ctx, exec, "p", "r")
		requireWaiting(r, read)
		second := startFetch(ctx, exec, "two", "a/x")

		r.Error(first.end(loaded{err: errors.New("first failed")}))
		got := <-read
		r.ErrorIs(got.err, ErrDataNotReady)
		requireLoadFailed(r, got.err, "first failed")
		requireWaiting(r, second.done)
		r.NoError(second.end(loaded{values: map[string]any{"a/x": 2}}))
	})
}

func (s *RuntimeTestSuite) TestDataReadFailsThoughTheSourceKeepsRetrying() {
	exec := s.fetchExecutor(WithEvalTimeout(time.Minute))
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		sourceCtx, stop := context.WithCancel(ctx)
		stopped := make(chan struct{})
		var attempts atomic.Int32
		go func() {
			defer close(stopped)
			for sourceCtx.Err() == nil {
				_ = exec.data.Fetch(sourceCtx, "feed", []string{"a/x"}, func(context.Context) (DataDelivery, error) {
					attempts.Add(1)
					time.Sleep(time.Second)
					return DataDelivery{}, errors.New("source down")
				})
			}
		}()
		synctest.Wait()

		start := time.Now()
		_, err := exec.ExecRule(ctx, "a", "p", "r", map[string]any{"limit": 0})
		r.Equal(time.Second, time.Since(start), "one attempt, not the deadline")
		r.ErrorIs(err, ErrDataNotReady)
		r.NotErrorIs(err, context.DeadlineExceeded)
		requireLoadFailed(r, err, "source down")

		stop()
		<-stopped
		r.Positive(attempts.Load())
	})
}

// Declarations that were not ready settle together on the first read of one,
// so a later delivery cannot be mixed into an earlier one. A declaration that
// was ready keeps its version, though the same delivery refreshes another.
func (s *RuntimeTestSuite) TestDataLateValuesSettleTogether() {
	var between func()
	s.onDataHook(func() {
		if between != nil {
			between()
		}
	})
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data x: number max_age "1h"
data y: number max_age "1h"
data z: number
policy p {
  rule xFirst = [data x, test_data_hook(), data y, data z]
  rule yFirst = [data y, test_data_hook(), data x, data z]
  export decision of xFirst
  export decision of yFirst
}
`,
	})
	for _, rule := range []string{"xFirst", "yFirst"} {
		for _, zAtStart := range []bool{false, true} {
			s.Run(fmt.Sprintf("%s ready at start %t", rule, zAtStart), func() {
				exec.data = &DataStore{exec: exec}
				s.bubble(func(ctx context.Context, r *require.Assertions) {
					send := func(version string, v int) {
						values := map[string]any{"a/x": v, "a/y": v, "a/z": v}
						r.NoError(exec.data.Deliver(ctx, delivery(version, time.Now(), values)))
					}
					between = func() { send("v3", 3) }
					if zAtStart {
						send("v1", 1)
						time.Sleep(2 * time.Hour) // x and y are stale, z is not
					}
					fetch := startFetch(ctx, exec, "feed", "a/x", "a/y", "a/z")
					read := startRule(ctx, exec, "p", rule)
					requireWaiting(r, read)
					r.NoError(fetch.end(loaded{values: map[string]any{"a/x": 2, "a/y": 2, "a/z": 2}}))

					got := <-read
					r.NoError(got.err)
					// A heldFetch names its delivery v1, as send does the
					// one before it: the values tell them apart.
					want := "[2 0 2 2]"
					if zAtStart {
						want = "[2 0 2 1]"
					}
					r.Equal(want, fmt.Sprint(got.out.Decision.Value.Any()))
					versions := map[string]string{}
					for _, d := range got.out.RuleNode.Meta["data"].([]tracedData) {
						versions[d.Name] = d.Version
					}
					r.Equal(map[string]string{"a/x": "v1", "a/y": "v1", "a/z": "v1"}, versions)
				})
			})
		}
	}
}

// A value that lands during the decision, before the read, is used at once
// though its fetch is still running.
func (s *RuntimeTestSuite) TestDataReadDoesNotWaitForAValueThatHasArrived() {
	var between func()
	s.onDataHook(func() { between() })
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data x: number
policy p {
  rule r = [test_data_hook(), data x]
  export decision of r
}
`,
	})
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		between = func() {
			r.NoError(exec.data.Deliver(ctx, delivery("pushed", time.Now(), map[string]any{"a/x": 3})))
		}
		fetch := startFetch(ctx, exec, "feed", "a/x")
		start := time.Now()
		out, err := exec.ExecRule(ctx, "a", "p", "r", nil)
		requireValue(r, "[0 3]", ruleResult{out, err})
		r.Zero(time.Since(start))
		r.NoError(fetch.end(loaded{}))
	})
}

func (s *RuntimeTestSuite) TestDataWrongFactIsReportedWithoutWaiting() {
	exec := s.fetchExecutor()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		fetch := startFetch(ctx, exec, "feed", "a/x")
		start := time.Now()
		_, err := exec.ExecRule(ctx, "a", "mixed", "r", map[string]any{"who": 1})
		r.Equal(http.StatusBadRequest, ErrorStatus(err), "%v", err)
		r.Zero(time.Since(start))
		r.NoError(fetch.end(loaded{values: map[string]any{"a/x": 1}}))
	})
}

// Rules of a policy and the policies they import agree on a value that arrives
// during the decision, though a newer one lands before the last of them reads
// it. Data that was ready at the start keeps the version it had.
func (s *RuntimeTestSuite) TestDataDecisionKeepsTheFirstVersionThatArrives() {
	exec := s.storeExecutor(map[string]string{
		"n.json": `0`,
		"a.sentrie": `namespace a
data x: number
data y: number
data z: number default "n.json"
policy other {
  rule r = [data y, data x, data z]
  export decision of r
}
policy p {
  rule waitsOnX = [data z, data x, data z]
  rule waitsOnY = [data y, data x, data z]
  rule imported = import decision r from a/other
  export decision of waitsOnX
  export decision of waitsOnY
  export decision of imported
}
`,
	})
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		send := func(version string, values map[string]any) {
			r.NoError(exec.data.Deliver(ctx, delivery(version, time.Now(), values)))
		}
		fetchX := startFetch(ctx, exec, "x", "a/x")
		fetchY := startFetch(ctx, exec, "y", "a/y")
		done := make(chan []*ExecutorOutput, 1)
		go func() {
			outputs, err := exec.ExecPolicy(ctx, "a", "p", nil)
			r.NoError(err)
			done <- outputs
		}()
		requireWaiting(r, done)

		// x arrives, and only the two rules that now get past y read it.
		send("v1", map[string]any{"a/x": 1})
		r.NoError(fetchY.end(loaded{values: map[string]any{"a/y": 5}}))
		requireWaiting(r, done)
		// The rule still waiting on the fetch of x wakes to a newer value.
		send("v2", map[string]any{"a/x": 2, "a/z": 9})
		r.Error(fetchX.end(loaded{err: errors.New("late")}))

		outputs := <-done
		r.Len(outputs, 3)
		want := map[string]string{"waitsOnX": "[0 1 0]", "waitsOnY": "[5 1 0]", "imported": "[5 1 0]"}
		for _, out := range outputs {
			r.Equal(want[out.RuleName], fmt.Sprint(out.Decision.Value.Any()), out.RuleName)
			for _, read := range out.RuleNode.Meta["data"].([]tracedData) {
				switch read.Name {
				case "a/x":
					r.Equal("v1", read.Version, out.RuleName)
				case "a/z":
					r.Equal(DefaultBind, read.Bind, out.RuleName)
				}
			}
		}
	})
}

// Two decisions that began with nothing ready can settle on different values
// under the same snapshot, so neither may answer for the other from the cache.
func (s *RuntimeTestSuite) TestDataMemoizedCallThatWaitsIsNotCached() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data x: number
data w: number
derive read = () => { yield data x }
policy p {
  rule early = read()!100000
  rule late = [data w, read()!100000]
  export decision of early
  export decision of late
}
`,
	})
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		fetchW := startFetch(ctx, exec, "w", "a/w")
		late := startRule(ctx, exec, "p", "late")
		requireWaiting(r, late)
		fetchX := startFetch(ctx, exec, "x", "a/x")
		early := startRule(ctx, exec, "p", "early")
		requireWaiting(r, early)

		r.NoError(fetchX.end(loaded{values: map[string]any{"a/x": 1}}))
		requireValue(r, 1, <-early)
		r.NoError(exec.data.Deliver(ctx, delivery("newer", time.Now(), map[string]any{"a/x": 2})))
		r.NoError(fetchW.end(loaded{values: map[string]any{"a/w": 0}}))

		got := <-late
		requireValue(r, "[0 2]", got)
		r.Equal([]tracedData{
			{Name: "a/w", Bind: "w", Version: "v1"},
			{Name: "a/x", Bind: "feed", Version: "newer"},
		}, got.out.RuleNode.Meta["data"])
	})
}

func (s *RuntimeTestSuite) TestDataFactDefaultWaits() {
	exec := s.fetchExecutor()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		fetch := startFetch(ctx, exec, "feed", "a/x")
		read := startRule(ctx, exec, "facts", "r")
		requireWaiting(r, read)
		r.NoError(fetch.end(loaded{values: map[string]any{"a/x": 4}}))
		requireValue(r, 5, <-read)
	})
}

func (s *RuntimeTestSuite) TestDataFetchIsSingleFlightPerBind() {
	exec := s.fetchExecutor()
	for name, answer := range map[string]loaded{
		"value": {values: map[string]any{"a/x": 1}},
		"error": {err: errors.New("source down")},
	} {
		s.Run(name, func() {
			exec.data = &DataStore{exec: exec}
			s.bubble(func(ctx context.Context, r *require.Assertions) {
				leader := startFetch(ctx, exec, "feed", "a/x")
				joined := newHeldFetch()
				const callers = 20
				results := make(chan error, callers)
				for range callers {
					go func() { results <- exec.data.Fetch(ctx, "feed", []string{"a/x"}, joined.load) }()
				}
				requireWaiting(r, results)

				err := leader.end(answer)
				for range callers {
					r.Equal(err, <-results)
				}
				r.Equal(answer.err, err)
				r.EqualValues(1, leader.calls.Load())
				r.Zero(joined.calls.Load(), "a joined call does not load")

				next := startFetch(ctx, exec, "feed", "a/x")
				r.EqualValues(1, next.calls.Load(), "a call after the load ended loads again")
				r.NoError(next.end(loaded{}))
			})
		})
	}
}

func (s *RuntimeTestSuite) TestDataFetchOfDifferentBindsAndAJoinedCallerThatLeaves() {
	exec := s.fetchExecutor()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		one := startFetch(ctx, exec, "one", "a/x")
		two := startFetch(ctx, exec, "two", "a/aged")
		r.EqualValues(1, one.calls.Load())
		r.EqualValues(1, two.calls.Load(), "both load at once")

		joinedCtx, cancel := context.WithCancel(ctx)
		joined := make(chan error, 1)
		go func() { joined <- exec.data.Fetch(joinedCtx, "one", []string{"a/x"}, one.load) }()
		requireWaiting(r, joined)
		cancel()
		r.ErrorIs(<-joined, context.Canceled)
		requireWaiting(r, one.done)

		r.NoError(one.end(loaded{values: map[string]any{"a/x": 3}}))
		r.NoError(two.end(loaded{values: map[string]any{"a/aged": 4}}))
		out, err := exec.ExecRule(ctx, "a", "p", "r", nil)
		requireValue(r, 3, ruleResult{out, err})
	})
}

func (s *RuntimeTestSuite) TestDataFetchThatPanicsFailsEveryoneWaiting() {
	exec := s.fetchExecutor()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		leader := startFetch(ctx, exec, "feed", "a/x")
		joined := make(chan error, 1)
		go func() { joined <- exec.data.Fetch(ctx, "feed", []string{"a/x"}, leader.load) }()
		read := startRule(ctx, exec, "p", "r")
		requireWaiting(r, read)
		requireWaiting(r, joined)

		const want = "load of bind 'feed' panicked: load panicked"
		r.EqualError(leader.end(loaded{panics: true}), want)
		r.EqualError(<-joined, want)
		got := <-read
		r.ErrorIs(got.err, ErrDataNotReady)
		requireLoadFailed(r, got.err, "load panicked")
		r.EqualValues(1, leader.calls.Load())

		next := startFetch(ctx, exec, "feed", "a/x")
		r.EqualValues(1, next.calls.Load())
		r.NoError(next.end(loaded{values: map[string]any{"a/x": 1}}))
	})
}

func (s *RuntimeTestSuite) TestDataFetchCancelledByItsCallerFailsTheWaitingReads() {
	exec := s.fetchExecutor()
	// Whether the load honours its context or returns a dataset all the same.
	for name, load := range map[string]func(context.Context) (DataDelivery, error){
		"load honours ctx": func(ctx context.Context) (DataDelivery, error) {
			<-ctx.Done()
			return DataDelivery{}, ctx.Err()
		},
		"load ignores ctx": func(ctx context.Context) (DataDelivery, error) {
			<-ctx.Done()
			return delivery("v1", time.Now(), map[string]any{"a/x": 1}), nil
		},
	} {
		s.Run(name, func() {
			s.bubble(func(ctx context.Context, r *require.Assertions) {
				leaderCtx, cancel := context.WithCancel(ctx)
				done := make(chan error, 1)
				go func() { done <- exec.data.Fetch(leaderCtx, "feed", []string{"a/x"}, load) }()
				synctest.Wait()
				read := startRule(ctx, exec, "p", "r")
				requireWaiting(r, read)

				cancel()
				r.ErrorIs(<-done, context.Canceled)
				got := <-read
				r.ErrorIs(got.err, ErrDataNotReady)
				requireLoadFailed(r, got.err, "context canceled")
				r.False(exec.data.Status()[2].Ready, "nothing was published")
			})
		})
	}
}

// A load delivers before it ends, and a read looks for the fetch before the
// value, so a read that began during a fetch never misses its result, however
// the two interleave.
func (s *RuntimeTestSuite) TestDataReadNeverMissesAFinishingFetch() {
	exec := s.fetchExecutor()
	d := exec.index.Namespaces["a"].Data["x"]
	ctx := s.T().Context()
	value := delivery("v", time.Now(), map[string]any{"a/x": 1})
	for range 20000 {
		store := &DataStore{exec: exec}
		entered, release := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- store.Fetch(ctx, "feed", []string{"a/x"}, func(context.Context) (DataDelivery, error) {
				close(entered)
				<-release
				return value, nil
			})
		}()
		<-entered
		pin := store.pin()
		read := make(chan error, 1)
		go func() {
			_, err := store.read(ctx, pin, d)
			read <- err
		}()
		close(release)
		s.Require().NoError(<-read)
		s.Require().NoError(<-done)
	}
}

// Under -race: fetches that fail now and then, direct deliveries and decisions
// at once, over values that go stale all the time.
func (s *RuntimeTestSuite) TestDataFetchesConcurrentWithDecisions() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data x: number max_age "2ms"
data y: number max_age "2ms"
derive both = () => { yield [data x, data y] }
policy p {
  rule first = [data x, data y]
  rule second = both()
  rule third = both()!100000
  export decision of first
  export decision of second
  export decision of third
}
`,
	})
	ctx := s.T().Context()
	var next, answered atomic.Int64
	load := func(context.Context) (DataDelivery, error) {
		n := next.Add(1)
		time.Sleep(time.Duration(n%3) * time.Millisecond)
		if n%7 == 0 {
			return DataDelivery{}, errors.New("source down")
		}
		return delivery(fmt.Sprint(n), time.Now(), map[string]any{"a/x": n, "a/y": n}), nil
	}
	var wg sync.WaitGroup
	for _, bind := range []string{"one", "one", "one", "two"} {
		wg.Go(func() {
			for range 80 {
				_ = exec.data.Fetch(ctx, bind, []string{"a/x", "a/y"}, load)
			}
		})
	}
	wg.Go(func() {
		for i := range 80 {
			s.NoError(exec.data.Deliver(ctx, delivery("push", time.Now(), map[string]any{"a/x": i})))
			time.Sleep(time.Millisecond)
		}
	})
	for range 8 {
		wg.Go(func() {
			for range 60 {
				outputs, err := exec.ExecPolicy(ctx, "a", "p", nil)
				if err != nil && !s.ErrorIs(err, ErrDataNotReady) {
					return
				}
				var values []string
				for _, out := range outputs {
					if out.Error == nil {
						values = append(values, fmt.Sprint(out.Decision.Value.Any()))
					}
				}
				for _, v := range values {
					answered.Add(1)
					s.Equal(values[0], v, "the rules of one decision disagree")
				}
				_ = exec.data.Status()
			}
		})
	}
	wg.Wait()
	s.Positive(answered.Load(), "no decision answered, so this proved nothing")
}
