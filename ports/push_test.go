// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/runtime"
	"github.com/stretchr/testify/require"
)

const pushRunfile = `
[port.one]
adapter = "push"
auth = { bearer = { env = "ONE" } }
max_body = "1KB"
[port.two]
adapter = "push"
auth = { bearer = { env = "TWO" } }
[port.same]
adapter = "push"
auth = { bearer = { env = "ONE" } }
[port.pull]
adapter = "https"
url = "https://h"
refresh = "1h"
auth = { bearer = { env = "PULL" } }
[bind.x]
port = "one"
data = ["a/x", "a/y"]
[bind.other]
port = "two"
data = ["a/z"]
[bind.third]
port = "same"
data = ["a/w"]
[bind.loaded]
port = "pull"
path = "/"
data = ["a/v"]
`

const pushPolicy = `namespace a
data x
data y: dict[number] max_age "1h"
data z default "d.json"
data w
data v
policy p {
  rule x = data x
  rule y = data y
  rule z = data z
  export decision of x
  export decision of y
  export decision of z
}
`

var pushTokens = map[string]string{"ONE": "tok-1", "TWO": "tok-2", "PULL": "tok-3"}

func (s *PortsTestSuite) receiver(exec runtime.Executor) *Receiver {
	r, err := NewReceiver(testRunfile(s, pushRunfile), func(n string) string { return pushTokens[n] }, exec.Data())
	s.Require().NoError(err)
	return r
}

func (s *PortsTestSuite) pushed(r *Receiver, bind, token string) *Pushed {
	p, err := r.Bind(bind, token)
	s.Require().NoError(err)
	return p
}

// read returns the value of a rule of the push policy.
func (s *PortsTestSuite) read(exec runtime.Executor, rule string) (box.Value, error) {
	out, err := exec.ExecRule(s.T().Context(), "a", "p", rule, nil)
	if err != nil {
		return box.Undefined(), err
	}
	return out.Decision.Value, nil
}

func (s *PortsTestSuite) status(exec runtime.Executor, name string) runtime.DataStatus {
	for _, st := range exec.Data().Status() {
		if st.Name == name {
			return st
		}
	}
	s.FailNow("no status", name)
	return runtime.DataStatus{}
}

func (s *PortsTestSuite) TestPushTokens() {
	exec := s.executor(pushPolicy)
	r := s.receiver(exec)
	for _, c := range []struct {
		bind, token string
		want        error
	}{
		{"x", "tok-1", nil},
		{"third", "tok-1", nil}, // two ports with one variable
		{"other", "tok-2", nil},
		{"x", "tok-2", ErrUnknownBind},
		{"other", "tok-1", ErrUnknownBind},
		{"nope", "tok-1", ErrUnknownBind},
		{"loaded", "tok-1", ErrUnknownBind},
		{"loaded", "tok-3", ErrUnauthorized}, // a loaded port's token writes nothing
		{"x", "", ErrUnauthorized},
		{"x", "tok-", ErrUnauthorized},
		{"x", "tok-11", ErrUnauthorized},
		{"x", "TOK-1", ErrUnauthorized},
		{"nope", "bad", ErrUnauthorized},
	} {
		p, err := r.Bind(c.bind, c.token)
		s.ErrorIs(err, c.want, "%s %q", c.bind, c.token)
		s.Equal(c.want == nil, p != nil, "%s %q", c.bind, c.token)
	}
	s.EqualValues(1000, s.pushed(r, "x", "tok-1").MaxBody())
	s.EqualValues(16<<20, s.pushed(r, "other", "tok-2").MaxBody())

	rf := testRunfile(s, pushRunfile)
	for _, missing := range []string{"ONE", "TWO"} {
		_, err := NewReceiver(rf, func(n string) string {
			if n == missing {
				return ""
			}
			return pushTokens[n]
		}, exec.Data())
		s.ErrorContains(err, "environment variable "+missing+" is not set")
	}
	for _, bad := range []string{"q7z\n", "q7 z", " q7z", "q7z\t", "q7z\x7f", "q7zö", "q7z\x00"} {
		_, err := NewReceiver(rf, func(string) string { return bad }, exec.Data())
		s.Require().ErrorContains(err, "that no request can carry", "%q", bad)
		s.NotContains(err.Error(), "q7")
	}
	_, err := NewReceiver(rf, func(string) string { return "!~" }, exec.Data())
	s.NoError(err, "the ends of the printable range")

	none, err := NewReceiver(testRunfile(s, ""), func(string) string { return "" }, exec.Data())
	s.NoError(err)
	s.Nil(none)

	// A loader needs no token of a push port, and names its binds as not loaded.
	var asked []string
	l, err := New(rf, func(n string) string { asked = append(asked, n); return "t" })
	s.Require().NoError(err)
	s.Equal([]string{"PULL"}, asked)
	s.Require().Len(l.feeds, 1)
	err = (&Loader{pushed: l.pushed}).LoadOnce(s.T().Context(), exec.Data())
	s.Require().Error(err)
	for _, bind := range []string{"other", "third", "x"} {
		s.ErrorContains(err, "[bind."+bind+"] gets its data by push")
	}
	s.ErrorContains(err, "--data-file")
}

func (s *PortsTestSuite) TestPushWrites() {
	exec := s.executor(pushPolicy)
	r := s.receiver(exec)
	x, other := s.pushed(r, "x", "tok-1"), s.pushed(r, "other", "tok-2")
	ctx := s.T().Context()
	write := func(version string, err error) func(string) {
		return func(want string) {
			s.Require().NoError(err)
			s.Equal(want, version)
		}
	}
	refused := func(want error) func(string, error) {
		return func(version string, err error) {
			s.ErrorIs(err, want)
			s.Empty(version)
		}
	}

	refused(ErrNoDataset)(x.SetKeys(ctx, []byte(`{"a": 1}`)))
	refused(ErrNoDataset)(x.DeleteKey(ctx, "a"))
	refused(ErrMalformed)(x.Replace(ctx, []byte(`{`)))
	refused(ErrMalformed)(x.Replace(ctx, []byte(`{} {}`)))
	refused(ErrMalformed)(x.Replace(ctx, nil))
	refused(ErrMalformed)(x.Replace(ctx, []byte(`{"a": 1, "a": 2}`)))
	refused(ErrMalformed)(x.SetKeys(ctx, []byte(`{"a": 1, "a": 2}`)))
	refused(ErrMalformed)(x.Replace(ctx, []byte(`[1e400]`)))
	refused(ErrRejected)(x.Replace(ctx, []byte(`{"a": "one"}`)))
	_, err := s.read(exec, "x")
	s.ErrorIs(err, runtime.ErrDataNotReady, "x would take it, y does not, so neither does")
	refused(ErrNoDataset)(x.SetKeys(ctx, []byte(`{"a": 1}`)))

	write(x.Replace(ctx, []byte(`{"a": 1, "n": 9007199254740993}`)))("1")
	v, err := s.read(exec, "x")
	s.Require().NoError(err)
	s.Equal(map[string]any{"a": int64(1), "n": int64(9007199254740993)}, v.Any())
	held, ok := v.DictValue()
	s.Require().True(ok)

	write(x.SetKeys(ctx, []byte(`{"b": 2, "a": 3}`)))("2")
	v, err = s.read(exec, "y")
	s.Require().NoError(err)
	s.Equal(map[string]any{"a": int64(3), "b": int64(2), "n": int64(9007199254740993)}, v.Any())
	s.Equal([]string{"a", "n"}, slices.Sorted(maps.Keys(held)), "what a decision holds is not changed")
	s.EqualValues(1, held["a"].Any())

	write(x.SetKeys(ctx, []byte(`{}`)))("3")
	write(x.DeleteKey(ctx, "a"))("4")
	write(x.DeleteKey(ctx, "a"))("5") // gone already
	v, err = s.read(exec, "x")
	s.Require().NoError(err)
	s.Equal(map[string]any{"b": int64(2), "n": int64(9007199254740993)}, v.Any())

	for _, body := range []string{`[1]`, `1`, `null`, `"s"`, `{`, `{"a":1} x`} {
		refused(ErrMalformed)(x.SetKeys(ctx, []byte(body)))
	}
	// y rejects null and strings: nothing changes, for x as well.
	refused(ErrRejected)(x.SetKeys(ctx, []byte(`{"c": 4, "d": "four"}`)))
	refused(ErrRejected)(x.SetKeys(ctx, []byte(`{"c": null}`)))
	refused(ErrRejected)(x.Replace(ctx, []byte(`[1]`)))
	for _, name := range []string{"a/x", "a/y"} {
		s.Equal("5", s.status(exec, name).Version, name)
	}
	v, err = s.read(exec, "x")
	s.Require().NoError(err)
	s.Equal(map[string]any{"b": int64(2), "n": int64(9007199254740993)}, v.Any())
	write(x.SetKeys(ctx, []byte(`{"c": 4}`)))("6") // the refused writes left no trace
	v, err = s.read(exec, "x")
	s.Require().NoError(err)
	s.Equal(map[string]any{"b": int64(2), "c": int64(4), "n": int64(9007199254740993)}, v.Any())

	// The default is replaced by the first PUT, and is no dataset to PATCH.
	refused(ErrNoDataset)(other.SetKeys(ctx, []byte(`{"a": 1}`)))
	v, err = s.read(exec, "z")
	s.Require().NoError(err)
	s.EqualValues(0, v.Any())
	write(other.Replace(ctx, []byte(`{"a": null}`)))("1")
	write(other.SetKeys(ctx, []byte(`{"b": null}`)))("2")
	v, err = s.read(exec, "z")
	s.Require().NoError(err)
	s.Equal(map[string]any{"a": nil, "b": nil}, v.Any(), "null is a value")
	s.Equal("other", s.status(exec, "a/z").Bind)

	for i, body := range []string{`[1, 2]`, `null`, `"s"`, `7`} {
		write(other.Replace(ctx, []byte(body)))(strconv.Itoa(3 + 2*i))
		refused(ErrNotKeyed)(other.SetKeys(ctx, []byte(`{"a": 1}`)))
		refused(ErrNotKeyed)(other.DeleteKey(ctx, "a"))
		write(other.Replace(ctx, []byte(body)))(strconv.Itoa(4 + 2*i))
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	version, err := x.Replace(cancelled, []byte(`{"z": 1}`))
	s.ErrorIs(err, context.Canceled)
	s.NotErrorIs(err, ErrRejected)
	s.Empty(version)
	s.Equal("6", s.status(exec, "a/x").Version)
}

func (s *PortsTestSuite) TestPushMaxAgeCountsFromTheLastWrite() {
	exec := s.executor(pushPolicy)
	r := s.receiver(exec)
	x := s.pushed(r, "x", "tok-1")
	s.bubble(func(ctx context.Context, req *require.Assertions) {
		ready := func() bool { return exec.Data().Status()[3].Ready } // a/y
		_, err := x.Replace(ctx, []byte(`{}`))
		req.NoError(err)
		time.Sleep(50 * time.Minute)
		req.True(ready())
		_, err = x.SetKeys(ctx, []byte(`{"a": 1}`))
		req.NoError(err)
		time.Sleep(time.Hour)
		req.True(ready(), "counted from the PATCH")
		_, err = x.Replace(ctx, []byte(`{"a": "no"}`))
		req.Error(err)
		time.Sleep(time.Nanosecond)
		req.False(ready(), "a refused write confirms nothing")
		_, err = x.DeleteKey(ctx, "nope")
		req.NoError(err)
		req.True(ready())
	})
}

func (s *PortsTestSuite) TestPushConcurrentWritesLoseNothing() {
	exec := s.executor(pushPolicy)
	r := s.receiver(exec)
	x, other := s.pushed(r, "x", "tok-1"), s.pushed(r, "other", "tok-2")
	ctx := s.T().Context()
	for _, p := range []*Pushed{x, other} {
		_, err := p.Replace(ctx, []byte(`{}`))
		s.Require().NoError(err)
	}
	const writers = 40
	var wg sync.WaitGroup
	for i := range writers {
		for _, p := range []*Pushed{x, other} {
			wg.Go(func() {
				_, err := p.SetKeys(ctx, fmt.Appendf(nil, `{"k%d": %d, "gone%d": 0}`, i, i, i))
				s.NoError(err)
				_, err = p.DeleteKey(ctx, fmt.Sprint("gone", i))
				s.NoError(err)
			})
		}
		wg.Go(func() {
			_, err := s.read(exec, "x")
			s.NoError(err)
		})
	}
	wg.Wait()
	for _, rule := range []string{"x", "z"} {
		v, err := s.read(exec, rule)
		s.Require().NoError(err)
		keys, ok := v.DictValue()
		s.Require().True(ok)
		s.Len(keys, writers, rule)
		for k := range keys {
			s.True(strings.HasPrefix(k, "k"), k)
		}
	}
	s.Equal(strconv.Itoa(1+2*writers), s.status(exec, "a/x").Version)
}
