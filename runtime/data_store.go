// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/index"
)

// ErrDataNotReady is the error of a rule that reads data with no value, or with
// one older than the declaration's max_age, when no fetch is running that could
// bring one or the fetch it waited for failed. It is an error and not the
// value `unknown` because the language answers `x not in unknown` and
// `unknown != x` with true: a deny list that has not arrived would allow
// everyone. The failed rule reports `unknown`.
var ErrDataNotReady = errors.New("data is not ready")

// DefaultBind is the DataStatus.Bind of a value that came from the pack.
const DefaultBind = "default"

// DataStore holds the current value of every data declaration of one executor.
// A delivery replaces the snapshot and never changes one, so a decision that
// pinned a snapshot sees the same values until it ends.
type DataStore struct {
	exec    *executorImpl
	writing sync.Mutex // serializes deliveries; readers only load current
	current atomic.Pointer[dataSnapshot]

	fetchesMu sync.Mutex
	fetches   map[string]*dataFetch // the running fetch of each bind
}

// dataFetch is one running attempt to get a bind's dataset. err is set before
// done is closed.
type dataFetch struct {
	names []string // the declarations it feeds, by FQN
	done  chan struct{}
	err   error
}

// Fetch loads the dataset of a bind and delivers it. While it runs, a read of a
// named declaration that is not ready waits for it instead of failing.
//
// Only one load of a bind runs at a time: a call made during one waits for it
// and returns its result, the starting call's cancellation included. So ctx must
// be the engine's and never a request's. A rule that waited is told only that
// the load failed: clients see its error, and load's can hold hosts or data. The
// caller logs it.
func (s *DataStore) Fetch(ctx context.Context, bind string, names []string, load func(context.Context) (DataDelivery, error)) (err error) {
	s.fetchesMu.Lock()
	if running := s.fetches[bind]; running != nil {
		s.fetchesMu.Unlock()
		select {
		case <-running.done:
			return running.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f := &dataFetch{names: names, done: make(chan struct{})}
	if s.fetches == nil {
		s.fetches = map[string]*dataFetch{}
	}
	s.fetches[bind] = f
	s.fetchesMu.Unlock()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("load of bind '%s' panicked: %v", bind, r)
		}
		s.fetchesMu.Lock()
		delete(s.fetches, bind)
		s.fetchesMu.Unlock()
		f.err = err
		close(f.done)
	}()
	d, err := load(ctx)
	if err != nil {
		return err
	}
	d.Bind = bind
	return s.Deliver(ctx, d)
}

// fetching returns a running fetch that feeds d, or nil.
func (s *DataStore) fetching(d *index.Data) *dataFetch {
	s.fetchesMu.Lock()
	defer s.fetchesMu.Unlock()
	for _, f := range s.fetches {
		if slices.Contains(f.names, d.FQN.String()) {
			return f
		}
	}
	return nil
}

// dataSnapshot is immutable once published.
type dataSnapshot struct {
	seq      uint64 // the same in two snapshots with the same values
	versions map[*index.Data]*dataVersion
}

// dataVersion is one accepted value of one declaration, immutable except for
// the cache.
type dataVersion struct {
	bind    string
	id      string
	value   box.Value
	at      time.Time // DataDelivery.At; zero for a default
	expires time.Time // zero when the value never goes stale

	// typed caches the value bound to the type of each let that reads it, so a
	// large dataset is checked once per version and type. The keys come from
	// the pack's source, which bounds it.
	typed *sync.Map // letType -> box.Value
}

func (v *dataVersion) stale(at time.Time) bool {
	return !v.expires.IsZero() && at.After(v.expires)
}

// DataDelivery is a new dataset from outside the pack.
type DataDelivery struct {
	Bind    string               // the name of the bind it came through
	Version string               // the source's own version, such as an ETag
	At      time.Time            // when the source produced or confirmed it; max_age counts from here
	Values  map[string]box.Value // by the declaration's FQN

	// Fixed says that the values never go stale. At is then not needed.
	Fixed bool

	// AllOrNothing says that no declaration takes its value unless all do.
	AllOrNothing bool

	// Unchanged says that the bind's last delivery, with the same Version, is
	// still what the source has. Values is then ignored: the values stay, and so
	// does everything cached for them, and their max_age counts from At.
	Unchanged bool
}

// Deliver checks each value against its declaration's type and publishes those
// that pass, together. A declaration whose value fails keeps its last version,
// and with AllOrNothing so do the others; the returned error names every one that
// failed. A value older than the one its bind delivered before is dropped without
// an error, so a slow fetch cannot undo a newer one.
func (s *DataStore) Deliver(ctx context.Context, d DataDelivery) error {
	if d.Fixed {
		d.At = time.Time{}
	} else if d.At.IsZero() {
		return fmt.Errorf("delivery from bind '%s' has no time", d.Bind)
	}
	if now := time.Now(); d.At.After(now) {
		// A source with a fast clock would otherwise outlive its max_age and
		// make its own next deliveries look old.
		d.At = now
	}
	s.writing.Lock()
	defer s.writing.Unlock()

	if d.Unchanged {
		confirmed := map[*index.Data]*dataVersion{}
		for decl, cur := range s.pin().versions {
			if cur.bind == d.Bind && cur.id == d.Version && d.At.After(cur.at) {
				confirmed[decl] = newDataVersion(decl, d, cur.value)
				confirmed[decl].typed = cur.typed
			}
		}
		s.publish(confirmed, false)
		return nil
	}

	declared := map[string]*index.Data{}
	for _, decl := range s.exec.index.AllData() {
		declared[decl.FQN.String()] = decl
	}
	accepted := map[*index.Data]*dataVersion{}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(d.Values)) {
		decl, ok := declared[name]
		if !ok {
			errs = append(errs, fmt.Errorf("bind '%s' delivers data '%s', which the pack does not declare", d.Bind, name))
			continue
		}
		if cur := s.pin().versions[decl]; cur != nil && cur.bind == d.Bind && !d.Fixed && d.At.Before(cur.at) {
			continue
		}
		value, err := s.exec.checkDataValue(ctx, decl, d.Values[name])
		if err != nil {
			errs = append(errs, fmt.Errorf("value of data '%s' from bind '%s' does not match its declared type: %s", name, d.Bind, shorten(err.Error())))
			continue
		}
		accepted[decl] = newDataVersion(decl, d, value)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(errs) == 0 || !d.AllOrNothing {
		s.publish(accepted, true)
	}
	return errors.Join(errs...)
}

// shorten cuts the text of a type error, which quotes the value and so could be
// as long as the dataset.
func shorten(text string) string {
	const limit = 500
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "... (cut)"
}

func newDataVersion(decl *index.Data, d DataDelivery, value box.Value) *dataVersion {
	v := &dataVersion{bind: d.Bind, id: d.Version, value: value, at: d.At, typed: &sync.Map{}}
	if decl.MaxAge > 0 && !d.At.IsZero() { // fixed values and defaults have no time
		v.expires = d.At.Add(decl.MaxAge)
	}
	return v
}

// publish makes a snapshot with the changed versions current. newValues says
// that some value differs, which ends the life of memoized calls. The caller
// holds writing, or has not shared the store yet.
func (s *DataStore) publish(changed map[*index.Data]*dataVersion, newValues bool) {
	if len(changed) == 0 {
		return
	}
	next := &dataSnapshot{seq: 1, versions: map[*index.Data]*dataVersion{}}
	if cur := s.current.Load(); cur != nil {
		next.seq = cur.seq
		if newValues {
			next.seq++
		}
		maps.Copy(next.versions, cur.versions)
	}
	maps.Copy(next.versions, changed)
	s.current.Store(next)
}

// DataStatus is the state of one data declaration.
type DataStatus struct {
	Name    string // FQN
	Bind    string // "" when there is no value
	Version string
	Ready   bool
	Problem string // why it is not ready
}

// Status reports every declaration, sorted by name.
func (s *DataStore) Status() []DataStatus {
	pin := s.pin()
	var out []DataStatus
	for _, d := range s.exec.index.AllData() {
		st := DataStatus{Name: d.FQN.String(), Problem: pin.problem(d)}
		st.Ready = st.Problem == ""
		if v := pin.versions[d]; v != nil {
			st.Bind, st.Version = v.bind, v.id
		}
		out = append(out, st)
	}
	return out
}

// dataPin is the data one decision sees: a snapshot, and the time that decides
// which of its values are stale. A declaration that was not ready then gets the
// first ready value the decision reads, and keeps it.
type dataPin struct {
	*dataSnapshot
	at time.Time

	mu   sync.Mutex // the rules of a policy share the pin and run concurrently
	late map[*index.Data]*dataVersion
}

func (s *DataStore) pin() *dataPin {
	snapshot := s.current.Load()
	if snapshot == nil {
		snapshot = &dataSnapshot{}
	}
	return &dataPin{dataSnapshot: snapshot, at: time.Now(), late: map[*index.Data]*dataVersion{}}
}

// problem says why d cannot be read, or "" when it can.
func (p *dataPin) problem(d *index.Data) string {
	switch v := p.versions[d]; {
	case v == nil:
		return "it has no value yet"
	case v.stale(p.at):
		return fmt.Sprintf("its value is older than its max_age of %s", d.Statement.MaxAge.Value)
	}
	return ""
}

// version is the version the decision uses for d, or nil if it has none so far.
func (p *dataPin) version(d *index.Data) *dataVersion {
	if p.problem(d) == "" {
		return p.versions[d]
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.late[d]
}

// settle returns the decision's version of d. If it has none, now supplies it,
// together with every other declaration that was not ready and is now: values
// that arrived in one delivery must not end up mixed with a later one.
func (p *dataPin) settle(d *index.Data, now *dataPin) *dataVersion {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.late[d] == nil {
		for other, v := range now.versions {
			if p.late[other] == nil && p.problem(other) != "" && now.problem(other) == "" {
				p.late[other] = v
			}
		}
	}
	return p.late[d]
}

// read returns the version of d for the decision that holds pin. When d is not
// ready it waits for the running fetch, no longer than ctx allows. It does not
// wait for another attempt after a failed one.
func (s *DataStore) read(ctx context.Context, pin *dataPin, d *index.Data) (*dataVersion, error) {
	if v := pin.version(d); v != nil {
		return v, nil
	}
	// The fetch is looked up before the value: it delivers before it ends, so
	// finding neither means that nothing is coming.
	running := s.fetching(d)
	now := s.pin()
	if now.problem(d) != "" && running != nil {
		select {
		case <-running.done:
			now = s.pin()
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: data '%s' is still being fetched: %w", ErrDataNotReady, d.FQN, ctx.Err())
		}
	}
	problem := now.problem(d)
	if problem == "" {
		return pin.settle(d, now), nil
	}
	if running != nil && running.err != nil {
		problem += ", and loading it failed; the log says why"
	}
	return nil, fmt.Errorf("%w: data '%s' cannot be read: %s", ErrDataNotReady, d.FQN, problem)
}

// allReady reports whether every declaration was ready when the decision began.
// If not, what a read answers is settled during the decision, so its calls
// cannot share the memo cache. If so, seq identifies every answer.
func (p *dataPin) allReady(declared []*index.Data) bool {
	return !slices.ContainsFunc(declared, func(d *index.Data) bool { return p.problem(d) != "" })
}

type (
	dataPinKey   struct{}
	dataReadsKey struct{}
)

// withDataPin fixes the data for everything evaluated under the returned
// context. A context that has a pin keeps it, so the rules of one policy and
// the policies they import agree.
func (s *DataStore) withDataPin(ctx context.Context) context.Context {
	if _, ok := ctx.Value(dataPinKey{}).(*dataPin); ok {
		return ctx
	}
	return context.WithValue(ctx, dataPinKey{}, s.pin())
}

func (s *DataStore) pinned(ctx context.Context) *dataPin {
	if pin, ok := ctx.Value(dataPinKey{}).(*dataPin); ok {
		return pin
	}
	return s.pin()
}

// dataReads collects the declarations read under a context. Each rule, and each
// memoized call, has its own and evaluates on one goroutine.
type dataReads map[*index.Data]bool

func withDataReads(ctx context.Context) (context.Context, dataReads) {
	r := dataReads{}
	return context.WithValue(ctx, dataReadsKey{}, r), r
}

func recordDataReads(ctx context.Context, read ...*index.Data) {
	if r, ok := ctx.Value(dataReadsKey{}).(dataReads); ok {
		for _, d := range read {
			r[d] = true
		}
	}
}

func (r dataReads) list() []*index.Data {
	return slices.SortedFunc(maps.Keys(r), func(a, b *index.Data) int {
		return strings.Compare(a.FQN.String(), b.FQN.String())
	})
}

// tracedData is one entry of the "data" list on a decision's root trace node.
type tracedData struct {
	Name    string `json:"name"`
	Bind    string `json:"bind,omitempty"`
	Version string `json:"version,omitempty"`
}

func (p *dataPin) trace(read []*index.Data) []tracedData {
	out := make([]tracedData, 0, len(read))
	for _, d := range read {
		t := tracedData{Name: d.FQN.String()}
		v := p.version(d)
		if v == nil {
			v = p.versions[d] // stale: the version it refused
		}
		if v != nil {
			t.Bind, t.Version = v.bind, v.id
		}
		out = append(out, t)
	}
	return out
}

// letType identifies the check of one let's declared type.
type letType struct {
	typ   ast.TypeRef
	scope *index.Policy
}
