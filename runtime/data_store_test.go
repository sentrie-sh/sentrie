// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/builtins"
	"github.com/sentrie-sh/sentrie/trinary"
	"github.com/sentrie-sh/sentrie/xerr"
	"github.com/stretchr/testify/require"
)

const dataHook = "test_data_hook"

// onDataHook makes the builtin test_data_hook() run fn, so that a test can
// deliver data at a chosen point inside a decision. Call it before building
// the executor.
func (s *RuntimeTestSuite) onDataHook(fn func()) {
	original, had := builtins.Table[dataHook]
	builtins.Table[dataHook] = &builtins.Decl{
		Name:       dataHook,
		DeriveSafe: true,
		Sig:        builtins.Sig{Variadic: &builtins.ParamSig{Name: "args"}},
		Impl: func(context.Context, builtins.Env, ...box.Value) (box.Value, error) {
			fn()
			return box.Number(0), nil
		},
	}
	s.T().Cleanup(func() {
		if had {
			builtins.Table[dataHook] = original
			return
		}
		delete(builtins.Table, dataHook)
	})
}

func (s *RuntimeTestSuite) storeExecutor(files map[string]string) *executorImpl {
	exec, err := s.buildDataExecutor(files)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = exec.Close() })
	return exec.(*executorImpl)
}

func delivery(version string, at time.Time, values map[string]any) DataDelivery {
	d := DataDelivery{Bind: "feed", Version: version, At: at, Values: map[string]box.Value{}}
	for name, v := range values {
		d.Values[name] = box.FromBoundaryAny(v)
	}
	return d
}

func (s *RuntimeTestSuite) deliver(exec Executor, version string, values map[string]any) {
	s.Require().NoError(exec.Data().Deliver(context.Background(), delivery(version, time.Now(), values)))
}

func (s *RuntimeTestSuite) tracedDataOf(out *ExecutorOutput) []tracedData {
	s.Require().NotNil(out.RuleNode)
	list, _ := out.RuleNode.Meta["data"].([]tracedData)
	return list
}

// A decision sees the data it started with in the rule that was running, in
// the policies it imports afterwards and in derive bodies.
func (s *RuntimeTestSuite) TestDataDecisionKeepsItsVersionAcrossImportsAndDerives() {
	var exec *executorImpl
	next := 1
	s.onDataHook(func() {
		next++
		s.deliver(exec, fmt.Sprint(next), map[string]any{"a/x": next})
	})
	exec = s.storeExecutor(map[string]string{
		"x.json": `1`,
		"a.sentrie": `namespace a
data x: number default "x.json"
derive read = () => { yield data x }
policy other {
  rule r = { yield data x }
  export decision of r
}
policy p {
  let held = () => { yield data x }
  rule imported = import decision r from a/other
  rule all = [data x, test_data_hook(), data x, read(), held(), imported.value]
  export decision of all
}
`,
	})
	ctx := s.T().Context()
	for want := 1; want <= 2; want++ {
		out, err := exec.ExecRule(ctx, "a", "p", "all", nil)
		s.Require().NoError(err)
		n := want
		s.Equal(fmt.Sprint([]int{n, 0, n, n, n, n}), fmt.Sprint(out.Decision.Value.Any()))
		list := s.tracedDataOf(out)
		s.Require().Len(list, 1)
		if want == 2 {
			s.Equal(tracedData{Name: "a/x", Bind: "feed", Version: "2"}, list[0])
		}
	}
}

// Every rule of a policy reads the version pinned when the policy started,
// though each rule delivers a new one before it reads.
func (s *RuntimeTestSuite) TestDataExecPolicyPinsOnceForAllRules() {
	var exec *executorImpl
	var mu sync.Mutex
	next := 1
	s.onDataHook(func() {
		mu.Lock()
		defer mu.Unlock()
		next++
		s.deliver(exec, fmt.Sprint(next), map[string]any{"a/x": next})
	})
	src := "namespace a\ndata x: number default \"x.json\"\npolicy p {\n"
	const rules = 40
	for i := range rules {
		src += fmt.Sprintf("  rule r%d = [test_data_hook(), data x]\n  export decision of r%d\n", i, i)
	}
	exec = s.storeExecutor(map[string]string{"x.json": `1`, "a.sentrie": src + "}\n"})

	outputs, err := exec.ExecPolicy(s.T().Context(), "a", "p", nil)
	s.Require().NoError(err)
	s.Require().Len(outputs, rules)
	for _, out := range outputs {
		s.Equal("[0 1]", fmt.Sprint(out.Decision.Value.Any()), out.RuleName)
		list := s.tracedDataOf(out)
		s.Require().Len(list, 1)
		s.Equal(DefaultBind, list[0].Bind, out.RuleName)
	}
	// The deliveries happened; the next decision sees the last one.
	s.Equal(rules+1, next)
}

// Under -race: deliveries and decisions at once. Both declarations are always
// delivered together, so every rule of one decision must answer the same pair.
func (s *RuntimeTestSuite) TestDataDeliveriesConcurrentWithDecisions() {
	exec := s.storeExecutor(map[string]string{
		"x.json": `0`,
		"a.sentrie": `namespace a
data x: number default "x.json"
data y: number default "x.json"
data w default "x.json"
derive both = () => { yield [data x, data y] }
policy p {
  rule first = [data x, data y]
  rule second = both()
  rule third = both()!60
  export decision of first
  export decision of second
  export decision of third
}
`,
	})
	ctx := s.T().Context()
	const rounds = 150
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 1; i <= rounds; i++ {
			s.NoError(exec.Data().Deliver(ctx, delivery(fmt.Sprint(i), time.Now(), map[string]any{"a/x": i, "a/y": i})))
		}
	})
	// A second writer of another declaration must not undo the first one's.
	wg.Go(func() {
		for i := 1; i <= rounds; i++ {
			s.NoError(exec.Data().Deliver(ctx, delivery(fmt.Sprint(i), time.Now(), map[string]any{"a/w": i})))
		}
	})
	for range 8 {
		wg.Go(func() {
			for range 40 {
				outputs, err := exec.ExecPolicy(ctx, "a", "p", nil)
				if !s.NoError(err) || !s.Len(outputs, 3) {
					return
				}
				pair, _ := outputs[0].Decision.Value.Any().([]any)
				if !s.Len(pair, 2) {
					return
				}
				s.Equal(pair[0], pair[1])
				for _, out := range outputs[1:] {
					s.Equal(outputs[0].Decision.Value.Any(), out.Decision.Value.Any())
				}
			}
		})
	}
	wg.Wait()
	for _, st := range exec.Data().Status() {
		s.Equal(fmt.Sprint(rounds), st.Version, st.Name)
	}
}

func (s *RuntimeTestSuite) TestDataDeliverPublishesWhatPassesItsType() {
	exec := s.storeExecutor(map[string]string{
		"n.json": `1`,
		"a.sentrie": `namespace a
data good: number default "n.json"
data bad: number default "n.json"
data tags: set[string]
policy p {
  rule good = data good
  rule bad = data bad
  rule tags = data tags
  export decision of good
  export decision of bad
  export decision of tags
}
`,
	})
	ctx := s.T().Context()
	get := func(rule string) any { return s.dataDecision(exec, "a", "p", rule, nil) }
	before := exec.data.Status()

	err := exec.data.Deliver(ctx, delivery("v2", time.Now(), map[string]any{
		"a/good": 2, "a/bad": "two", "a/tags": []any{"b", "a"}, "a/nope": 1,
	}))
	s.Require().Error(err)
	s.Contains(err.Error(), "value of data 'a/bad' from bind 'feed' does not match its declared type")
	s.Contains(err.Error(), "bind 'feed' delivers data 'a/nope', which the pack does not declare")
	s.NotContains(err.Error(), "a/good")
	s.EqualValues(2, get("good"))
	s.EqualValues(1, get("bad"))
	s.Equal([]any{"a", "b"}, get("tags"), "a delivered list binds as the declared set")

	after := exec.data.Status()
	s.Require().Len(after, 3)
	s.Equal([]string{"a/bad", "a/good", "a/tags"}, []string{after[0].Name, after[1].Name, after[2].Name})
	s.Equal(before[0], after[0], "the failing declaration keeps its last version")
	s.Equal(DataStatus{Name: "a/good", Bind: "feed", Version: "v2", Ready: true}, after[1])
	s.Equal(DataStatus{Name: "a/tags", Bind: "feed", Version: "v2", Ready: true}, after[2])

	published := exec.data.current.Load()
	s.Require().Error(exec.data.Deliver(ctx, delivery("v3", time.Now(), map[string]any{"a/good": "x", "a/nope": 1})))
	s.Require().Error(exec.data.Deliver(ctx, delivery("v3", time.Now(), map[string]any{"a/tags": []any{"a", "a"}})))
	s.Require().NoError(exec.data.Deliver(ctx, delivery("v3", time.Now(), nil)))
	s.Same(published, exec.data.current.Load(), "nothing accepted, nothing published")
}

func (s *RuntimeTestSuite) TestDataMaxAge() {
	exec := s.storeExecutor(map[string]string{
		"n.json": `1`,
		"a.sentrie": `namespace a
data fed: number max_age "1h"
data bundled: number default "n.json" max_age "1ns"
policy p {
  rule fed = data fed
  rule bundled = data bundled
  export decision of fed
  export decision of bundled
}
`,
	})
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		send := func(version string, at time.Time, v int) {
			r.NoError(exec.data.Deliver(ctx, delivery(version, at, map[string]any{"a/fed": v})))
		}
		get := func(rule string) (*ExecutorOutput, error) { return exec.ExecRule(ctx, "a", "p", rule, nil) }
		send("v1", time.Now(), 2)

		time.Sleep(time.Hour) // exactly max_age old is still fresh
		out, err := get("fed")
		r.NoError(err)
		r.EqualValues(2, out.Decision.Value.Any())

		time.Sleep(time.Nanosecond)
		out, err = get("fed")
		r.ErrorIs(err, ErrDataNotReady)
		r.ErrorContains(err, "its value is older than its max_age of 1h")
		r.Equal(trinary.Unknown, out.Decision.State)

		out, err = get("bundled")
		r.NoError(err, "a default never goes stale")
		r.EqualValues(1, out.Decision.Value.Any())

		// max_age counts from the delivery's own time, not from its arrival.
		send("v2", time.Now().Add(-2*time.Minute), 3)
		_, err = get("fed")
		r.NoError(err)
		time.Sleep(58*time.Minute + time.Nanosecond)
		_, err = get("fed")
		r.ErrorIs(err, ErrDataNotReady)
		status := exec.data.Status()[1]
		r.False(status.Ready)
		r.Equal("v2", status.Version, "a stale value is still reported")
		r.Contains(status.Problem, "older than its max_age")

		send("v3", time.Now(), 4)
		out, err = get("fed")
		r.NoError(err)
		r.EqualValues(4, out.Decision.Value.Any())
		r.True(exec.data.Status()[1].Ready)
	})
}

// Data that has not arrived, or has gone stale, fails the rule whatever is done
// with it: no operator may turn it into a definite answer.
func (s *RuntimeTestSuite) TestDataNotReadyFailsEveryOperator() {
	exprs := []string{
		`data x`,
		`data x == 1`,
		`data x != 1`,
		`1 != data x`,
		`1 in data x`,
		`1 not in data x`,
		`data x in [1]`,
		`data x not in [1]`,
		`data x contains 1`,
		`data x not contains 1`,
		`data x is defined`,
		`data x is not defined`,
		`data x.field is not defined`,
		`data x is empty`,
		`data x is not empty`,
		`data x is number`,
		`data x is not number`,
		`not data x`,
		`not (data x is defined)`,
		`data x ? true : false`,
		`data x ?: true`,
		`data x and true`,
		`true and data x`,
		`data x or false`,
		`data x or true`,
		`false or data x`,
		`[data x]`,
		`[1, data x] is not empty`,
		`{"k": data x} is defined`,
		`count(data x) == 0`,
		`data x |> count(#)`,
		`count(filter([1], (n) => { yield n not in data x })) == 1`,
		`any([1], (n) => { yield n in data x })`,
		`all([1], (n) => { yield n not in data x })`,
		`count([data x]) > 0`,
		`absent(1)`,
		`absent(1)!60`,
		`held(1)`,
		`imported.value != 1`,
		`defaulted.value`,
		`typed != 1`,
		`when_guard.value`,
	}
	src := `namespace a
data x
data x2 max_age "1h"
derive absent = (n: number) => { yield n not in data x }
policy other {
  rule plain = { yield data x != 1 }
  rule defaulted = default true when data x { yield false }
  export decision of plain
  export decision of defaulted
}
policy p {
  let typed: number = data x
  let held = (n: number) => { yield n not in data x }
  rule imported = import decision plain from a/other
  rule defaulted = import decision defaulted from a/other
  rule when_guard = default true when data x { yield false }
  rule short = true or data x
  export decision of short
`
	for i, e := range exprs {
		src += fmt.Sprintf("  rule r%d = { yield %s }\n  export decision of r%d\n", i, e, i)
	}
	exec := s.storeExecutor(map[string]string{"a.sentrie": src + "}\n"})

	check := func() {
		for i, e := range exprs {
			out, err := exec.ExecRule(s.T().Context(), "a", "p", fmt.Sprintf("r%d", i), nil)
			s.Require().ErrorIs(err, ErrDataNotReady, e)
			s.Equal(trinary.Unknown, out.Decision.State, e)
			s.Equal(http.StatusServiceUnavailable, ErrorStatus(err), e)
		}
		s.Equal(true, s.dataDecision(exec, "a", "p", "short", nil), "true or x does not read x")
	}
	s.Run("never delivered", check)
	s.Run("stale", func() {
		// x is declared without max_age, so give it one for this pack.
		x := exec.index.Namespaces["a"].Data["x"]
		x.MaxAge = time.Hour
		x.Statement.MaxAge = exec.index.Namespaces["a"].Data["x2"].Statement.MaxAge
		s.Require().NoError(exec.data.Deliver(s.T().Context(), delivery("old", time.Now().Add(-2*time.Hour), map[string]any{"a/x": []any{1}})))
		s.Require().False(exec.data.Status()[0].Ready)
		check()
	})
}

// A fact default that reads data which is not ready is the server's failure
// (503), not the caller's (400).
func (s *RuntimeTestSuite) TestDataNotReadyInAFactDefault() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data x
policy p {
  fact limit?: number default data x
  rule r = limit != 1
  export decision of r
}
`,
	})
	_, one := exec.ExecRule(s.T().Context(), "a", "p", "r", nil)
	_, all := exec.ExecPolicy(s.T().Context(), "a", "p", nil)
	for _, err := range []error{one, all} {
		s.Require().ErrorIs(err, ErrDataNotReady)
		s.ErrorContains(err, "default value of fact 'limit'")
		s.NotErrorIs(err, xerr.InvalidInvocationError{})
		s.Equal(http.StatusServiceUnavailable, ErrorStatus(err))
	}
	out, err := exec.ExecRule(s.T().Context(), "a", "p", "r", map[string]any{"limit": 2})
	s.Require().NoError(err)
	s.Equal(true, out.Decision.Value.Any())
}

// A memoized derive and a let-bound lambda (which cannot be memoized) both
// follow deliveries and stop answering once the data is stale.
func (s *RuntimeTestSuite) TestDataMemoizedCallsFollowTheData() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data x: number max_age "1h"
derive read = () => { yield data x }
policy p {
  let held = () => { yield data x }
  rule viaDerive = read()!3600
  rule viaLet = held()
  export decision of viaDerive
  export decision of viaLet
}
`,
	})
	for _, rule := range []string{"viaDerive", "viaLet"} {
		s.Run(rule, func() {
			exec.data = &DataStore{exec: exec} // nothing delivered yet
			s.bubble(func(ctx context.Context, r *require.Assertions) {
				out, err := exec.ExecRule(ctx, "a", "p", rule, nil)
				// The failure is not cached, and still lists what it read.
				r.ErrorIs(err, ErrDataNotReady)
				r.Equal([]tracedData{{Name: "a/x"}}, out.RuleNode.Meta["data"])

				for _, v := range []int{1, 2} {
					version := fmt.Sprint(rule, v)
					r.NoError(exec.data.Deliver(ctx, delivery(version, time.Now(), map[string]any{"a/x": v})))
					for range 2 { // a miss, then a hit
						out, err = exec.ExecRule(ctx, "a", "p", rule, nil)
						r.NoError(err)
						r.EqualValues(v, out.Decision.Value.Any())
						r.Equal([]tracedData{{Name: "a/x", Bind: "feed", Version: version}}, out.RuleNode.Meta["data"])
					}
				}
				time.Sleep(2 * time.Hour)
				_, err = exec.ExecRule(ctx, "a", "p", rule, nil)
				r.ErrorIs(err, ErrDataNotReady, "the cache must not answer for stale data")
			})
		})
	}
}

func (s *RuntimeTestSuite) TestDataTraceListsWhatTheDecisionRead() {
	exec := s.storeExecutor(map[string]string{
		"n.json": `1`,
		"a.sentrie": `namespace a
data b default "n.json"
data c default "n.json"
data d default "n.json"
data unread default "n.json"
derive viaDerive = () => { yield data b }
policy other {
  rule r = data c
  export decision of r
}
policy p {
  rule imported = import decision r from a/other
  rule all = [data d, data d, viaDerive(), imported.value]
  rule none = true
  export decision of all
  export decision of none
}
`,
	})
	out, err := exec.ExecRule(s.T().Context(), "a", "p", "all", nil)
	s.Require().NoError(err)
	version := exec.data.Status()[0].Version
	s.Contains(version, "sha256:")
	encoded, err := json.Marshal(out.RuleNode.Meta["data"])
	s.Require().NoError(err)
	entry := `{"name":"a/%s","bind":"default","version":"` + version + `"}`
	s.JSONEq("["+fmt.Sprintf(entry, "b")+","+fmt.Sprintf(entry, "c")+","+fmt.Sprintf(entry, "d")+"]", string(encoded))

	out, err = exec.ExecRule(s.T().Context(), "a", "p", "none", nil)
	s.Require().NoError(err)
	s.NotContains(out.RuleNode.Meta, "data")
}

func (s *RuntimeTestSuite) TestDataTypedLetIsCheckedOncePerVersion() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data x
policy p {
  let names: list[string] = data x
  rule r = names
  export decision of r
}
`,
	})
	ctx := s.T().Context()
	decl := exec.index.Namespaces["a"].Data["x"]
	cached := func() (keys []any) {
		exec.data.current.Load().versions[decl].typed.Range(func(k, _ any) bool {
			keys = append(keys, k)
			return true
		})
		return keys
	}

	s.deliver(exec, "bad", map[string]any{"a/x": []any{1}})
	for range 2 {
		_, err := exec.ExecRule(ctx, "a", "p", "r", nil)
		s.Require().ErrorContains(err, "invalid value for let declaration names")
		s.Empty(cached(), "a failed check is not cached")
	}

	s.deliver(exec, "v1", map[string]any{"a/x": []any{"a"}})
	s.Equal([]any{"a"}, s.dataDecision(exec, "a", "p", "r", nil))
	keys := cached()
	s.Require().Len(keys, 1)
	// Replace the cached result: a second check of the same version would not
	// return it.
	exec.data.current.Load().versions[decl].typed.Store(keys[0], box.FromBoundaryAny([]any{"cached"}))
	s.Equal([]any{"cached"}, s.dataDecision(exec, "a", "p", "r", nil))
	s.Len(cached(), 1)

	s.deliver(exec, "v2", map[string]any{"a/x": []any{2}})
	_, err := exec.ExecRule(ctx, "a", "p", "r", nil)
	s.Require().ErrorContains(err, "invalid value for let declaration names", "a new version is checked again")
}

// The cache shares one call between the decisions waiting for it, and each of
// them lists what it read, though it failed.
func (s *RuntimeTestSuite) TestDataSharedFailingMemoizedCallListsItsReads() {
	const decisions = 8
	release := make(chan struct{})
	entered := make(chan struct{}, decisions)
	var calls atomic.Int32
	s.onDataHook(func() {
		calls.Add(1)
		entered <- struct{}{}
		<-release
	})
	exec := s.storeExecutor(map[string]string{
		"n.json": `1`,
		"a.sentrie": `namespace a
data here default "n.json"
derive read = () => { yield [test_data_hook(), data here, error("boom")] }
policy p {
  rule r = read()!
  export decision of r
}
`,
	})
	outputs := make([]*ExecutorOutput, decisions)
	errs := make([]error, decisions)
	var wg sync.WaitGroup
	run := func(i int) {
		outputs[i], errs[i] = exec.ExecRule(context.Background(), "a", "p", "r", nil)
	}
	wg.Go(func() { run(0) })
	<-entered
	for i := 1; i < decisions; i++ {
		wg.Go(func() { run(i) })
	}
	// Nothing reports that a decision is waiting on the call, so give them time
	// to reach it. A late one makes its own call, which passes all the same.
	time.Sleep(200 * time.Millisecond)
	close(release)
	wg.Wait()

	s.Less(int(calls.Load()), decisions, "no decision shared a call, so this proved nothing")
	for i := range decisions {
		s.Require().ErrorContains(errs[i], "boom")
		list := s.tracedDataOf(outputs[i])
		s.Require().Len(list, 1, "decision %d", i)
		s.Equal("a/here", list[0].Name, "decision %d", i)
	}
}

// The facts are a map, so the answer must not depend on the order they are
// visited in: a missing, null or wrongly typed fact is reported whatever a
// default would have done.
func (s *RuntimeTestSuite) TestDataNotReadyDefaultDoesNotHideACallerError() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data later
policy p {
  fact who: string
  fact d1?: number default data later
  fact d2?: number default data later
  fact d3?: number default data later
  rule r = who == "x"
  export decision of r
}
`,
	})
	ctx := s.T().Context()
	for want, facts := range map[string]map[string]any{
		"who":                       {},
		"fact 'who' cannot be null": {"who": nil},
		"'who'":                     {"who": 1},
		"d3":                        {"who": "x", "d3": "not a number"},
	} {
		for range 100 {
			_, one := exec.ExecRule(ctx, "a", "p", "r", facts)
			_, all := exec.ExecPolicy(ctx, "a", "p", facts)
			for _, err := range []error{one, all} {
				s.Require().Error(err)
				s.Require().ErrorContains(err, want)
				s.Require().NotErrorIs(err, ErrDataNotReady)
				s.Require().Equal(http.StatusBadRequest, ErrorStatus(err), err.Error())
			}
		}
	}
}

// The same holds for the facts an importing policy passes with `with`.
func (s *RuntimeTestSuite) TestDataNotReadyDefaultDoesNotHideAWithError() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
data later
policy p {
  fact who: string
  fact d1?: number default data later
  fact d2?: number default data later
  fact d3?: number default data later
  rule r = who == "x"
  export decision of r
}
policy c {
  fact raw: document
  rule viaWho = import decision r from a/p with who as raw.who
  rule viaD3 = import decision r from a/p with who as "x" with d3 as raw.who
  export decision of viaWho
  export decision of viaD3
}
`,
	})
	ctx := s.T().Context()
	for name, tc := range map[string]struct {
		rule string
		who  any
		want string
	}{
		"wrong type":                {rule: "viaWho", who: 1, want: "'who'"},
		"null":                      {rule: "viaWho", who: nil, want: "cannot be null"},
		"wrong type beside default": {rule: "viaD3", who: "not a number", want: "'d3'"},
	} {
		for range 100 {
			_, err := exec.ExecRule(ctx, "a", "c", tc.rule, map[string]any{"raw": map[string]any{"who": tc.who}})
			s.Require().Error(err, name)
			s.Require().ErrorContains(err, tc.want, name)
			s.Require().NotErrorIs(err, ErrDataNotReady, name)
			s.Require().Equal(http.StatusBadRequest, ErrorStatus(err), "%s: %v", name, err)
		}
	}
	// ExecPolicy runs both import rules; one bad value fails the request.
	for range 100 {
		_, err := exec.ExecPolicy(ctx, "a", "c", map[string]any{"raw": map[string]any{"who": 1}})
		s.Require().Error(err)
		s.Require().Equal(http.StatusBadRequest, ErrorStatus(err), err.Error())
	}
}

func (s *RuntimeTestSuite) TestDataDeliverOrder() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": "namespace a\ndata x: number\ndata y: number max_age \"1h\"\npolicy p {\n  rule r = data x\n  export decision of r\n}\n",
	})
	ctx := s.T().Context()
	base := time.Now()
	send := func(ctx context.Context, bind, version string, at time.Time, v any) error {
		d := delivery(version, at, map[string]any{"a/x": v})
		d.Bind = bind
		return exec.data.Deliver(ctx, d)
	}
	holds := func(bind, version string, v int) {
		s.T().Helper()
		s.Equal(fmt.Sprint(v), fmt.Sprint(s.dataDecision(exec, "a", "p", "r", nil)))
		st := exec.data.Status()[0]
		s.Equal([2]string{bind, version}, [2]string{st.Bind, st.Version})
	}

	s.Require().NoError(send(ctx, "feed", "v1", base, 1))
	published := exec.data.current.Load()

	s.Require().NoError(send(ctx, "feed", "older", base.Add(-time.Nanosecond), 2), "dropped without an error")
	s.Require().NoError(send(ctx, "feed", "older", base.Add(-time.Hour), "not even checked"))
	s.Same(published, exec.data.current.Load())
	holds("feed", "v1", 1)

	s.Require().NoError(send(ctx, "feed", "same", base, 3))
	holds("feed", "same", 3)

	s.Require().NoError(send(ctx, "other", "o1", base.Add(-time.Hour), 4))
	holds("other", "o1", 4)

	published = exec.data.current.Load()
	err := send(ctx, "feed", "zero", time.Time{}, 5)
	s.Require().ErrorContains(err, "delivery from bind 'feed' has no time")

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	s.Require().ErrorIs(send(cancelled, "feed", "late", base.Add(time.Hour), 6), context.Canceled)
	s.Same(published, exec.data.current.Load())
	holds("other", "o1", 4)

	// A time in the future counts as now: the next delivery at the current time
	// replaces it, and max_age runs from arrival.
	s.Require().NoError(send(ctx, "feed", "future", time.Now().Add(10*time.Hour), 7))
	holds("feed", "future", 7)
	s.Require().NoError(send(ctx, "feed", "current", time.Now(), 8))
	holds("feed", "current", 8)

	y := delivery("fast clock", time.Now().Add(10*time.Hour), map[string]any{"a/y": 1})
	s.Require().NoError(exec.data.Deliver(ctx, y))
	decl := exec.index.Namespaces["a"].Data["y"]
	expires := exec.data.current.Load().versions[decl].expires
	s.False(expires.After(time.Now().Add(time.Hour)), "expires %s", expires)
	s.True(expires.After(base.Add(time.Hour)), "expires %s", expires)
}

// Only a derive can read data among the callees `!` accepts, so a delivery
// leaves a memoized builtin call cached and recomputes a derive call, named
// short or by its full name.
func (s *RuntimeTestSuite) TestDataDeliveryAndTheMemoCache() {
	var calls atomic.Int32
	s.onDataHook(func() { calls.Add(1) })
	exec := s.storeExecutor(map[string]string{
		"lib.sentrie": `namespace acme/lib
data x: number
derive read = () => { yield data x }
export derive read
`,
		"a.sentrie": `namespace a
data x: number
derive read = () => { yield data x }
policy p {
  rule builtin = test_data_hook()!3600
  rule short = read()!3600
  rule full = acme/lib/read()!3600
  export decision of builtin
  export decision of short
  export decision of full
}
`,
	})
	get := func(rule string) string { return fmt.Sprint(s.dataDecision(exec, "a", "p", rule, nil)) }
	run := func(version, v int) {
		s.deliver(exec, fmt.Sprint(version), map[string]any{"a/x": v, "acme/lib/x": v})
		for range 2 {
			s.Equal("0", get("builtin"))
			s.EqualValues(1, calls.Load(), "the builtin runs once in all")
			s.Equal(fmt.Sprint(v), get("short"))
			s.Equal(fmt.Sprint(v), get("full"))
		}
	}
	run(1, 1)
	run(2, 2)
}

// Deliveries made at once all land: none publishes over another.
func (s *RuntimeTestSuite) TestDataConcurrentDeliveriesLoseNothing() {
	const declarations, rounds = 64, 100
	src := "namespace a\n"
	for i := range declarations {
		src += fmt.Sprintf("data d%d\n", i)
	}
	exec := s.storeExecutor(map[string]string{"a.sentrie": src})
	ctx := s.T().Context()
	for round := 1; round <= rounds; round++ {
		version := fmt.Sprint(round)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range declarations {
			wg.Go(func() {
				<-start
				s.NoError(exec.data.Deliver(ctx, delivery(version, time.Now(), map[string]any{fmt.Sprintf("a/d%d", i): round})))
			})
		}
		close(start)
		wg.Wait()
		for _, st := range exec.data.Status() {
			s.Require().Equal(version, st.Version, st.Name)
		}
	}
}

// Fact defaults run in the order the policy writes them, so one that reads
// another gives the same answer on every request.
func (s *RuntimeTestSuite) TestDataFactDefaultsRunInSourceOrder() {
	exec := s.storeExecutor(map[string]string{
		"a.sentrie": `namespace a
policy earlier {
  fact a?: number default 1
  fact b?: number default a + 1
  fact c?: number default b + 1
  fact d?: number default c + 1
  fact e?: number default d + 1
  rule r = e
  export decision of r
}
policy later {
  fact a?: number default b + 1
  fact b?: number default c + 1
  fact c?: number default d + 1
  fact d?: number default e + 1
  fact e?: number default 1
  rule r = a
  export decision of r
}
`,
	})
	ctx := s.T().Context()
	var first string
	for i := range 100 {
		out, err := exec.ExecRule(ctx, "a", "earlier", "r", nil)
		s.Require().NoError(err)
		s.Require().Equal("5", fmt.Sprint(out.Decision.Value.Any()))

		_, err = exec.ExecRule(ctx, "a", "later", "r", nil)
		s.Require().Error(err)
		if i == 0 {
			first = err.Error()
			// The first default in source order is the one that fails.
			s.Require().ErrorContains(err, "unresolvable fact: a")
		}
		s.Require().Equal(first, err.Error())
	}
}

func unchanged(bind, version string, at time.Time) DataDelivery {
	return DataDelivery{Bind: bind, Version: version, At: at, Unchanged: true}
}

// An unchanged delivery moves only the time max_age counts from: the value, the
// typed let cache and memoized calls stay.
func (s *RuntimeTestSuite) TestDataUnchangedDelivery() {
	var calls atomic.Int32
	s.onDataHook(func() { calls.Add(1) })
	exec := s.storeExecutor(map[string]string{
		"n.json": `0`,
		"a.sentrie": `namespace a
data x max_age "1h"
data bundled default "n.json" max_age "1ns"
derive read = () => { yield [test_data_hook(), data x] }
policy p {
  let names: list[string] = data x
  rule typed = names
  rule memo = read()!100000
  rule bundled = data bundled
  export decision of typed
  export decision of memo
  export decision of bundled
}
`,
	})
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		x := exec.index.Namespaces["a"].Data["x"]
		version := func() *dataVersion { return exec.data.current.Load().versions[x] }
		seq := func() uint64 { return exec.data.current.Load().seq }
		get := func(rule string) (any, error) {
			out, err := exec.ExecRule(ctx, "a", "p", rule, nil)
			if err != nil {
				return nil, err
			}
			return out.Decision.Value.Any(), nil
		}

		r.NoError(exec.data.Deliver(ctx, unchanged("feed", "v1", time.Now())))
		r.False(exec.data.Status()[1].Ready, "there is nothing to confirm")

		r.NoError(exec.data.Deliver(ctx, delivery("v1", time.Now(), map[string]any{"a/x": []any{"a"}})))
		_, err := get("typed")
		r.NoError(err)
		_, err = get("memo")
		r.NoError(err)
		r.EqualValues(1, calls.Load())
		first, firstSeq := version(), seq()
		cachedTypes := 0
		first.typed.Range(func(k, _ any) bool {
			cachedTypes++
			first.typed.Store(k, box.FromBoundaryAny([]any{"cached"}))
			return true
		})
		r.Equal(1, cachedTypes)

		// Past max_age, then confirmed.
		time.Sleep(2 * time.Hour)
		_, err = get("typed")
		r.ErrorIs(err, ErrDataNotReady)
		confirm := unchanged("feed", "v1", time.Now())
		confirm.Values = map[string]box.Value{"a/x": box.FromBoundaryAny([]any{"ignored"})}
		r.NoError(exec.data.Deliver(ctx, confirm))
		r.Equal(firstSeq, seq())
		r.Equal(confirm.At, version().at)

		v, err := get("typed")
		r.NoError(err)
		r.Equal([]any{"cached"}, v, "the typed value of the version is kept")
		v, err = get("memo")
		r.NoError(err)
		r.Equal([]any{box.Number(0).Any(), []any{"a"}}, v)
		r.EqualValues(1, calls.Load(), "the memoized call is still cached")

		time.Sleep(time.Hour)
		_, err = get("typed")
		r.NoError(err, "max_age counts from the confirmation")

		// Nothing confirms another bind, another version, or an older time.
		for name, d := range map[string]DataDelivery{
			"other bind":    unchanged("other", "v1", time.Now()),
			"other version": unchanged("feed", "v0", time.Now()),
			"older":         unchanged("feed", "v1", confirm.At.Add(-time.Minute)),
		} {
			before := version()
			r.NoError(exec.data.Deliver(ctx, d), name)
			r.Same(before, version(), name)
		}
		time.Sleep(time.Nanosecond)
		_, err = get("typed")
		r.ErrorIs(err, ErrDataNotReady)
		r.Error(exec.data.Deliver(ctx, unchanged("feed", "v1", time.Time{})))

		// A default has no time, and confirming under its name would give it one.
		v, err = get("bundled")
		r.NoError(err)
		r.EqualValues(0, v)

		// New values end the life of memoized calls.
		r.NoError(exec.data.Deliver(ctx, delivery("v2", time.Now(), map[string]any{"a/x": []any{"b"}})))
		r.Equal(firstSeq+1, seq())
		_, err = get("memo")
		r.NoError(err)
		r.EqualValues(2, calls.Load())
	})
}

// A type error quotes the value, so it is cut before it reaches the log.
func (s *RuntimeTestSuite) TestDataDeliverShortensATypeError() {
	exec := s.storeExecutor(map[string]string{"a.sentrie": "namespace a\ndata x: number\n"})
	send := func(value string) string {
		err := exec.data.Deliver(s.T().Context(), delivery("v", time.Now(), map[string]any{"a/x": value}))
		s.Require().Error(err)
		return err.Error()
	}
	const head = "value of data 'a/x' from bind 'feed' does not match its declared type: "
	short := send("seven")
	s.Contains(short, "seven")
	s.NotContains(short, "(cut)")

	// The type error's own length around a value, to hit the limit exactly.
	around := len(send("")) - len(head)
	s.NotContains(send(strings.Repeat("v", 500-around)), "(cut)")
	s.Contains(send(strings.Repeat("v", 501-around)), "(cut)")

	// Whoever writes the data must not be able to change the operator's terminal.
	s.Contains(send("a\x1b[2J\nError: \u202eb"), "a [2J Error:  b")

	for _, pad := range []string{"", "a", "ab", "abc"} { // the cut falls inside a rune
		long := send(pad + strings.Repeat("\U0001F600", 4<<10))
		s.True(utf8.ValidString(long))
		s.True(strings.HasSuffix(long, "... (cut)"), long)
		s.LessOrEqual(len(long), len(head)+500+len("... (cut)"))
		s.Greater(len(long), len(head)+490)
	}
}

// Fixed values need no time, take none, and never go stale.
func (s *RuntimeTestSuite) TestDataFixedDelivery() {
	exec := s.storeExecutor(map[string]string{"a.sentrie": `namespace a
data x: number max_age "1ns"
policy p {
  rule r = data x
  export decision of r
}
`})
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		x := exec.index.Namespaces["a"].Data["x"]
		for i, at := range []time.Time{{}, time.Now().Add(-24 * time.Hour), time.Now().Add(24 * time.Hour), {}} {
			d := delivery(fmt.Sprint("v", i), at, map[string]any{"a/x": i})
			d.Fixed = true
			r.NoError(exec.data.Deliver(ctx, d))
			v := exec.data.current.Load().versions[x]
			r.True(v.at.IsZero())
			r.True(v.expires.IsZero())
			time.Sleep(48 * time.Hour)
			out, err := exec.ExecRule(ctx, "a", "p", "r", nil)
			r.NoError(err)
			r.EqualValues(i, out.Decision.Value.Any(), "a later fixed delivery replaces")
			r.True(exec.data.Status()[0].Ready)
		}
		bad := delivery("bad", time.Time{}, map[string]any{"a/x": "seven"})
		bad.Fixed = true
		r.ErrorContains(exec.data.Deliver(ctx, bad), "does not match its declared type")
	})
}

// A fixed delivery replaces timed values of the same bind: it has no time to be
// older by.
func (s *RuntimeTestSuite) TestDataFixedDeliveryReplacesTimedValues() {
	exec := s.storeExecutor(map[string]string{"a.sentrie": `namespace a
data x
policy p {
  rule r = data x
  export decision of r
}
`})
	s.deliver(exec, "timed", map[string]any{"a/x": 1})
	fixed := delivery("fixed", time.Time{}, map[string]any{"a/x": 2})
	fixed.Fixed = true
	s.Require().NoError(exec.data.Deliver(s.T().Context(), fixed))
	s.EqualValues(2, s.dataDecision(exec, "a", "p", "r", nil))
	s.Equal("fixed", exec.data.Status()[0].Version)
}
