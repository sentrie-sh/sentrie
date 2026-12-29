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

// ErrDataNotReady is the error of a rule that reads data with no value yet, or
// with one older than the declaration's max_age. It is an error and not the
// value `unknown` because the language answers `x not in unknown` and
// `unknown != x` with true: a deny list that has not arrived would allow
// everyone. The failed rule reports `unknown`.
var ErrDataNotReady = errors.New("data is not ready")

// defaultBind is the bind name of a value that came from the pack.
const defaultBind = "default"

// DataStore holds the current value of every data declaration of one executor.
// A delivery replaces the snapshot and never changes one, so a decision that
// pinned a snapshot sees the same values until it ends.
type DataStore struct {
	exec    *executorImpl
	writing sync.Mutex // serializes deliveries; readers only load current
	current atomic.Pointer[dataSnapshot]
}

// dataSnapshot is immutable once published.
type dataSnapshot struct {
	seq      uint64
	versions map[*index.Data]*dataVersion
}

// dataVersion is one accepted value of one declaration, immutable except for
// the cache.
type dataVersion struct {
	bind    string
	id      string
	value   box.Value
	expires time.Time // zero when the value never goes stale

	// typed caches the value bound to the type of each let that reads it, so a
	// large dataset is checked once per version and type. The keys come from
	// the pack's source, which bounds it.
	typed sync.Map // letType -> box.Value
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
}

// Deliver checks each value against its declaration's type and publishes those
// that pass, together. A declaration whose value fails keeps its last version;
// the returned error names every one that did.
func (s *DataStore) Deliver(ctx context.Context, d DataDelivery) error {
	s.writing.Lock()
	defer s.writing.Unlock()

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
		value, err := s.exec.checkDataValue(ctx, decl, d.Values[name])
		if err != nil {
			errs = append(errs, fmt.Errorf("value of data '%s' from bind '%s' does not match its declared type: %w", name, d.Bind, err))
			continue
		}
		v := &dataVersion{bind: d.Bind, id: d.Version, value: value}
		if decl.MaxAge > 0 {
			v.expires = d.At.Add(decl.MaxAge)
		}
		accepted[decl] = v
	}
	s.publish(accepted)
	return errors.Join(errs...)
}

// publish makes a snapshot with the changed versions current. The caller holds
// writing, or has not shared the store yet.
func (s *DataStore) publish(changed map[*index.Data]*dataVersion) {
	if len(changed) == 0 {
		return
	}
	next := &dataSnapshot{seq: 1, versions: map[*index.Data]*dataVersion{}}
	if cur := s.current.Load(); cur != nil {
		next.seq = cur.seq + 1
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
// which of its values are stale.
type dataPin struct {
	*dataSnapshot
	at time.Time
}

func (s *DataStore) pin() dataPin {
	snapshot := s.current.Load()
	if snapshot == nil {
		snapshot = &dataSnapshot{}
	}
	return dataPin{dataSnapshot: snapshot, at: time.Now()}
}

// problem says why d cannot be read, or "" when it can.
func (p dataPin) problem(d *index.Data) string {
	switch v := p.versions[d]; {
	case v == nil:
		return "it has no value yet"
	case v.stale(p.at):
		return fmt.Sprintf("its value is older than its max_age of %s", d.Statement.MaxAge.Value)
	}
	return ""
}

// memoKey identifies what every read answers under this pin. Values of one
// snapshot go stale in a fixed order, so counting them is enough.
func (p dataPin) memoKey() string {
	stale := 0
	for _, v := range p.versions {
		if v.stale(p.at) {
			stale++
		}
	}
	return fmt.Sprintf("%d-%d", p.seq, stale)
}

type (
	dataPinKey   struct{}
	dataReadsKey struct{}
)

// withDataPin fixes the data for everything evaluated under the returned
// context. A context that has a pin keeps it, so the rules of one policy and
// the policies they import agree.
func (s *DataStore) withDataPin(ctx context.Context) context.Context {
	if _, ok := ctx.Value(dataPinKey{}).(dataPin); ok {
		return ctx
	}
	return context.WithValue(ctx, dataPinKey{}, s.pin())
}

func (s *DataStore) pinned(ctx context.Context) dataPin {
	if pin, ok := ctx.Value(dataPinKey{}).(dataPin); ok {
		return pin
	}
	return s.pin()
}

// dataReads collects the declarations read under a context. A decision may
// evaluate on more than one goroutine only through the memo cache, whose
// loader has its own; the lock keeps that an implementation detail.
type dataReads struct {
	mu   sync.Mutex
	seen map[*index.Data]bool
}

func withDataReads(ctx context.Context) (context.Context, *dataReads) {
	r := &dataReads{seen: map[*index.Data]bool{}}
	return context.WithValue(ctx, dataReadsKey{}, r), r
}

func recordDataReads(ctx context.Context, read ...*index.Data) {
	r, ok := ctx.Value(dataReadsKey{}).(*dataReads)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range read {
		r.seen[d] = true
	}
}

func (r *dataReads) list() []*index.Data {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.SortedFunc(maps.Keys(r.seen), func(a, b *index.Data) int {
		return strings.Compare(a.FQN.String(), b.FQN.String())
	})
}

// tracedData is one entry of the "data" list on a decision's root trace node.
type tracedData struct {
	Name    string `json:"name"`
	Bind    string `json:"bind,omitempty"`
	Version string `json:"version,omitempty"`
}

func (p dataPin) trace(read []*index.Data) []tracedData {
	out := make([]tracedData, 0, len(read))
	for _, d := range read {
		t := tracedData{Name: d.FQN.String()}
		if v := p.versions[d]; v != nil {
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
