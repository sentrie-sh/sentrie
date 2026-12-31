// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/runfile"
	"github.com/sentrie-sh/sentrie/runtime"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type PortsTestSuite struct {
	suite.Suite
}

func TestPortsTestSuite(t *testing.T) {
	suite.Run(t, new(PortsTestSuite))
}

const testPack = "[schema]\nversion = 1\n\n[pack]\nname = \"ports-test\"\nversion = \"0.0.1\"\n"

const testPolicy = `namespace a
data x
data y: number
data fixed default "d.json"
policy p {
  rule x = data x
  rule y = data y
  export decision of x
  export decision of y
}
`

// executor loads a pack with the given policy and a d.json of 0.
func (s *PortsTestSuite) executor(policy string) runtime.Executor {
	ctx := s.T().Context()
	dir := s.T().TempDir()
	for name, content := range map[string]string{loader.PackFileName: testPack, "a.sentrie": policy, "d.json": "0"} {
		s.Require().NoError(os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	packFile, err := loader.LoadPack(ctx, dir)
	s.Require().NoError(err)
	programs, err := loader.LoadPrograms(ctx, packFile)
	s.Require().NoError(err)
	idx := index.CreateIndex()
	s.Require().NoError(idx.SetPack(ctx, packFile))
	for _, program := range programs {
		s.Require().NoError(idx.AddProgram(ctx, program))
	}
	s.Require().NoError(idx.Validate(ctx))
	exec, err := runtime.NewExecutor(idx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = exec.Close() })
	return exec
}

func (s *PortsTestSuite) quiet() *logs {
	l := &logs{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, nil)))
	s.T().Cleanup(func() { slog.SetDefault(old) })
	return l
}

type logs struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (s *PortsTestSuite) bubble(fn func(ctx context.Context, r *require.Assertions)) {
	synctest.Test(s.T(), func(t *testing.T) { fn(t.Context(), require.New(t)) })
}

type outcome struct {
	takes   time.Duration
	version string
	err     error
}

// script is a source that answers from a list; the last answer repeats. With
// hang it blocks until its ctx ends.
type script struct {
	mu      sync.Mutex
	answers []outcome
	hang    bool
	start   time.Time
	calls   []time.Duration // when each load began, from start
	all     []bool          // what taken was told
}

func (f *script) load(ctx context.Context) (runtime.DataDelivery, error) {
	f.mu.Lock()
	f.calls = append(f.calls, time.Since(f.start))
	a := f.answers[0]
	if len(f.answers) > 1 {
		f.answers = f.answers[1:]
	}
	f.mu.Unlock()
	if f.hang {
		<-ctx.Done()
		return runtime.DataDelivery{}, ctx.Err()
	}
	select {
	case <-time.After(a.takes): // how long the fake source takes, on the fake clock
	case <-ctx.Done():
		return runtime.DataDelivery{}, ctx.Err()
	}
	if a.err != nil {
		return runtime.DataDelivery{}, a.err
	}
	return runtime.DataDelivery{At: time.Now(), Version: a.version, Values: map[string]box.Value{"a/y": box.Number(1)}}, nil
}

func (f *script) taken(all bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.all = append(f.all, all)
}

func (f *script) began() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Duration(nil), f.calls...)
}

func loaderOf(bind string, refresh time.Duration, f *script) *Loader {
	f.start = time.Now()
	return &Loader{feeds: []*feed{{bind: bind, port: "p", data: []string{"a/y"}, refresh: refresh, source: f}}}
}

func secondsOf(seconds ...int) []time.Duration {
	out := make([]time.Duration, len(seconds))
	for i, v := range seconds {
		out[i] = time.Duration(v) * time.Second
	}
	return out
}

// run starts the loader, lets d pass and stops it.
func run(ctx context.Context, l *Loader, store *runtime.DataStore, d time.Duration) {
	ctx, cancel := context.WithCancel(ctx)
	l.Start(ctx, store)
	time.Sleep(d)
	cancel()
	synctest.Wait()
}

func (s *PortsTestSuite) TestSchedule() {
	s.quiet()
	down := outcome{err: errors.New("down")}
	for _, c := range []struct {
		name    string
		refresh time.Duration
		answers []outcome
		lasting time.Duration
		want    []time.Duration
	}{
		{"refresh counts from the start of a load", 10 * time.Second,
			[]outcome{{takes: 3 * time.Second}}, 25 * time.Second, secondsOf(0, 10, 20)},
		{"a load longer than refresh is followed at once", 10 * time.Second,
			[]outcome{{takes: 15 * time.Second}}, 40 * time.Second, secondsOf(0, 15, 30)},
		{"retries double up to refresh", 10 * time.Second,
			[]outcome{down}, 36 * time.Second, secondsOf(0, 1, 3, 7, 15, 25, 35)},
		{"retries stop growing at five minutes", time.Hour,
			[]outcome{down}, 1112 * time.Second, secondsOf(0, 1, 3, 7, 15, 31, 63, 127, 255, 511, 811, 1111)},
		{"a success starts the delays again", time.Minute,
			[]outcome{down, down, {}, down, down, {}}, 128 * time.Second, secondsOf(0, 1, 3, 63, 64, 66, 126)},
		{"a retry delay counts from the end of the load", time.Minute,
			[]outcome{{takes: 5 * time.Second, err: down.err}}, 13 * time.Second, secondsOf(0, 6, 13)},
	} {
		s.Run(c.name, func() {
			exec := s.executor(testPolicy)
			s.bubble(func(ctx context.Context, r *require.Assertions) {
				f := &script{answers: c.answers}
				run(ctx, loaderOf("b", c.refresh, f), exec.Data(), c.lasting)
				r.Equal(c.want, f.began())
			})
		})
	}
	s.Equal(time.Second, retryDelay(1, time.Hour))
	s.Equal(maxBackoff, retryDelay(1000, time.Hour))
	s.Equal(time.Second, retryDelay(1000, time.Second))
}

func (s *PortsTestSuite) TestLogsAndTaken() {
	exec := s.executor(testPolicy)
	out := s.quiet()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		down := outcome{err: errors.New("the source is down")}
		f := &script{answers: []outcome{{version: "v1"}, {version: "v1"}, down, {version: "v1"}, {version: "v2"}, {version: "v2"}}}
		run(ctx, loaderOf("feed", 10*time.Second, f), exec.Data(), 45*time.Second)
		r.Equal(secondsOf(0, 10, 20, 21, 31, 41), f.began())
		r.Equal([]bool{true, true, false, true, true, true}, f.all)
	})
	text := out.String()
	// Loaded: the first, the recovery and the new version; not the repeats.
	s.Equal(3, strings.Count(text, `msg="Data loaded"`), text)
	s.Equal(1, strings.Count(text, `msg="Loading data failed"`), text)
	s.Contains(text, `error="the source is down" retry_in=1s`)
	s.Contains(text, "bind=feed port=p")
	s.Contains(text, "data_version=v2")
}

func (s *PortsTestSuite) TestStartReturnsWhenReadsWouldWait() {
	exec := s.executor(testPolicy)
	s.quiet()
	// On one processor the loads cannot begin behind the test's back, so a
	// Start that returned before them would let the read fail.
	procs := goruntime.GOMAXPROCS(1)
	defer goruntime.GOMAXPROCS(procs)
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		ctx, cancel := context.WithCancel(ctx)
		l := loaderOf("slow", time.Hour, &script{answers: []outcome{{takes: 2 * time.Second}}})
		other := &script{answers: []outcome{{takes: time.Second}}, start: time.Now()}
		l.feeds = append(l.feeds, &feed{bind: "other", data: []string{"a/x"}, refresh: time.Hour, source: other})

		begin := time.Now()
		l.Start(ctx, exec.Data())
		r.Zero(time.Since(begin), "Start does not wait for the loads")
		out, err := exec.ExecRule(ctx, "a", "p", "y", nil)
		r.NoError(err)
		r.EqualValues(1, out.Decision.Value.Any())
		r.Equal(2*time.Second, time.Since(begin))
		cancel()
		synctest.Wait()
	})
}

// The bubble fails the test if a goroutine is left behind.
func (s *PortsTestSuite) TestStopping() {
	exec := s.executor(testPolicy)
	out := s.quiet()
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		for i, f := range []*script{
			{answers: []outcome{{}}, hang: true},
			{answers: []outcome{{}}}, // waiting for the next refresh
			{answers: []outcome{{err: errors.New("down")}}},
		} {
			ctx, cancel := context.WithCancel(ctx)
			loaderOf(fmt.Sprint("b", i), time.Hour, f).Start(ctx, exec.Data())
			synctest.Wait()
			before := len(f.began())
			cancel()
			synctest.Wait()
			time.Sleep(3 * time.Hour)
			r.Len(f.began(), before, "nothing loads after the stop")
		}
	})
	s.Equal(1, strings.Count(out.String(), "Loading data failed"), "a load cut off by the stop is not reported")
}

func (s *PortsTestSuite) TestLoadOnceNamesEveryFailedBind() {
	exec := s.executor(testPolicy)
	s.bubble(func(ctx context.Context, r *require.Assertions) {
		start := time.Now()
		l := &Loader{}
		for bind, err := range map[string]error{"one": errors.New("first"), "two": errors.New("second"), "three": nil} {
			f := &script{answers: []outcome{{takes: time.Second, err: err}}, start: start}
			l.feeds = append(l.feeds, &feed{bind: bind, data: []string{"a/y"}, source: f})
		}
		err := l.LoadOnce(ctx, exec.Data())
		r.Equal(time.Second, time.Since(start), "the binds load at once")
		r.ErrorContains(err, "loading [bind.one]: first")
		r.ErrorContains(err, "loading [bind.two]: second")
		r.NotContains(err.Error(), "three")
		r.NoError((&Loader{}).LoadOnce(ctx, exec.Data()))
	})
}

func testRunfile(s *PortsTestSuite, text string) *runfile.Runfile {
	rf, err := runfile.Parse([]byte(text))
	s.Require().NoError(err)
	return rf
}

func (s *PortsTestSuite) TestCheckUnfedWarnings() {
	exec := s.executor(`namespace a
data short max_age "1m"
data equal max_age "5m"
data long max_age "6m"
data plain
data unbound max_age "1s"
data fixed default "d.json"
`)
	idx := exec.Index()
	rf := testRunfile(s, `
[port.p]
adapter = "https"
url = "https://h"
refresh = "5m"
[bind.b]
port = "p"
path = "/"
data = ["a/short", "a/equal", "a/long", "a/plain"]
`)
	s.NoError(Check(rf, idx))
	unfed := Unfed(rf, idx)
	s.Require().Len(unfed, 1)
	s.Equal("a/unbound", unfed[0].FQN.String())
	s.Equal([]string{
		"data 'a/equal' goes stale between two loads: its max_age is 5m0s and [port.p] refreshes every 5m0s",
		"data 'a/short' goes stale between two loads: its max_age is 1m0s and [port.p] refreshes every 5m0s",
	}, Warnings(rf, idx))

	rf.Binds["c"] = &runfile.Bind{Port: "p", Path: "/", Data: []string{"a/nope", "short"}}
	rf.Binds["a"] = &runfile.Bind{Port: "p", Path: "/", Data: []string{"b/gone"}}
	err := Check(rf, idx)
	s.Require().Error(err)
	s.Equal(`[bind.a]: data: the pack does not declare "b/gone"
[bind.c]: data: the pack does not declare "a/nope"
[bind.c]: data: the pack does not declare "short"`, err.Error())

	empty := testRunfile(s, "")
	s.NoError(Check(empty, idx))
	s.Len(Unfed(empty, idx), 5)
	s.Empty(Warnings(empty, idx))
}

func (s *PortsTestSuite) TestNewNeedsTheToken() {
	rf := testRunfile(s, `
[port.p]
adapter = "https"
url = "https://h"
refresh = "5m"
auth = { bearer = { env = "PORT_TOKEN" } }
[bind.b]
port = "p"
path = "/"
data = ["a/x"]
`)
	var asked []string
	_, err := New(rf, func(name string) string { asked = append(asked, name); return "" })
	s.EqualError(err, "[port.p]: auth: environment variable PORT_TOKEN is not set")
	s.Equal([]string{"PORT_TOKEN"}, asked)
	l, err := New(rf, func(string) string { return "t" })
	s.Require().NoError(err)
	s.Require().Len(l.feeds, 1)
	s.Equal(5*time.Minute, l.feeds[0].refresh)

	rf.Ports["p"].URL = "nope"
	_, err = New(rf, func(string) string { return "t" })
	s.ErrorContains(err, fmt.Sprintf("[bind.%s]: ", "b"))
}
