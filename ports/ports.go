// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

// Package ports gets the datasets that a runfile binds to data declarations, by
// loading them or by taking what writers push, and delivers them to the runtime's
// data store. Policies never fetch: they read the store, and this package fills
// it.
package ports

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/runfile"
	"github.com/sentrie-sh/sentrie/runtime"
)

// maxBackoff is the longest wait before a failed load is tried again, unless
// the port's refresh is shorter.
const maxBackoff = 5 * time.Minute

// Check fails when a bind of rf feeds a name that the pack does not declare.
func Check(rf *runfile.Runfile, idx *index.Index) error {
	declared := map[string]bool{}
	for _, d := range idx.AllData() {
		declared[d.FQN.String()] = true
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(rf.Binds)) {
		for _, data := range rf.Binds[name].Data {
			if !declared[data] {
				errs = append(errs, fmt.Errorf("[bind.%s]: data: the pack does not declare %q", name, data))
			}
		}
	}
	return errors.Join(errs...)
}

// Unfed returns the declarations that have neither a default nor a bind in rf.
// Nothing will ever give them a value.
func Unfed(rf *runfile.Runfile, idx *index.Index) []*index.Data {
	fed := map[string]bool{}
	for _, b := range rf.Binds {
		for _, data := range b.Data {
			fed[data] = true
		}
	}
	return slices.DeleteFunc(idx.AllData(), func(d *index.Data) bool {
		return d.DefaultFile() != "" || fed[d.FQN.String()]
	})
}

// Warnings lists the declarations whose max_age is not longer than the refresh
// of the port that feeds them. Their value goes stale between two loads.
func Warnings(rf *runfile.Runfile, idx *index.Index) []string {
	var out []string
	for _, d := range idx.AllData() {
		for _, name := range slices.Sorted(maps.Keys(rf.Binds)) {
			b := rf.Binds[name]
			refresh := time.Duration(rf.Ports[b.Port].Refresh)
			if d.MaxAge > 0 && refresh >= d.MaxAge && slices.Contains(b.Data, d.FQN.String()) {
				out = append(out, fmt.Sprintf("data '%s' goes stale between two loads: its max_age is %s and [port.%s] refreshes every %s",
					d.FQN, d.MaxAge, b.Port, refresh))
			}
		}
	}
	return out
}

// source gets one dataset from outside.
type source interface {
	// load returns the dataset, or an Unchanged delivery if it is the one that
	// every declaration took last time.
	load(ctx context.Context) (runtime.DataDelivery, error)
	// taken says whether every declaration took what load returned. If not,
	// some may hold an older version, so the next load returns the whole
	// dataset again.
	taken(all bool)
}

// feed is one bind and its source. One goroutine at a time uses it.
type feed struct {
	bind    string
	port    string
	data    []string
	refresh time.Duration
	source  source
}

// Loader loads the binds of one runfile that are not pushed.
type Loader struct {
	feeds   []*feed
	pushed  []string // the binds that are
	started sync.WaitGroup
}

// New prepares the binds of rf. For those on a push port, see NewReceiver. It
// reads the credentials they name through getenv, and fails when one is not set.
func New(rf *runfile.Runfile, getenv func(string) string) (*Loader, error) {
	l := &Loader{}
	for _, name := range slices.Sorted(maps.Keys(rf.Binds)) {
		b := rf.Binds[name]
		p := rf.Ports[b.Port]
		if p.Adapter == runfile.AdapterPush {
			l.pushed = append(l.pushed, name)
			continue
		}
		src, err := newSource(rf, name, getenv)
		if err != nil {
			return nil, err
		}
		l.feeds = append(l.feeds, &feed{
			bind: name, port: b.Port, data: b.Data, refresh: time.Duration(p.Refresh), source: src,
		})
	}
	return l, nil
}

// newSource returns the source of a bind of rf that is not pushed.
func newSource(rf *runfile.Runfile, name string, getenv func(string) string) (source, error) {
	b := rf.Binds[name]
	p := rf.Ports[b.Port]
	if p.Adapter == runfile.AdapterGit {
		src, err := newGitSource(p, b, getenv)
		if err != nil {
			return nil, fmt.Errorf("[port.%s]: %w", b.Port, err)
		}
		return src, nil
	}
	u, err := rf.URLOf(b)
	if err != nil {
		return nil, fmt.Errorf("[bind.%s]: %w", name, err)
	}
	token := ""
	if p.Auth != nil {
		if token, err = credential(p.Auth.Bearer, getenv); err != nil {
			return nil, fmt.Errorf("[port.%s]: %w", b.Port, err)
		}
	}
	return newHTTPSource(u.String(), token, time.Duration(p.Timeout), b.Data), nil
}

// credential reads what the auth of a port names.
func credential(s *runfile.Secret, getenv func(string) string) (string, error) {
	v := getenv(s.Env)
	if v == "" {
		return "", fmt.Errorf("auth: environment variable %s is not set", s.Env)
	}
	return v, nil
}

// LoadOnce loads every bind and waits for all of them. Its error names each
// bind that failed, and each that is pushed: nobody can push to a command that
// evaluates and exits.
func (l *Loader) LoadOnce(ctx context.Context, store *runtime.DataStore) error {
	errs := make([]error, len(l.feeds), len(l.feeds)+len(l.pushed))
	var wg sync.WaitGroup
	for i, f := range l.feeds {
		wg.Go(func() {
			if _, err := f.fetch(ctx, store, func() {}); err != nil {
				errs[i] = fmt.Errorf("loading [bind.%s]: %w", f.bind, err)
			}
		})
	}
	wg.Wait()
	for _, bind := range l.pushed {
		errs = append(errs, fmt.Errorf("[bind.%s] gets its data by push, which only a running serve takes; use --data-file to supply it", bind))
	}
	return errors.Join(errs...)
}

// Start loads every bind that is not pushed, now and then again after every
// refresh, until ctx ends. It returns once the first loads are running, so that a
// decision made after it waits for them.
func (l *Loader) Start(ctx context.Context, store *runtime.DataStore) {
	var running sync.WaitGroup
	for _, f := range l.feeds {
		running.Add(1)
		l.started.Go(func() { f.run(ctx, store, sync.OnceFunc(running.Done)) })
	}
	running.Wait()
}

// Wait returns when the loads that Start began have ended and cleaned up, which
// they do soon after its ctx ends.
func (l *Loader) Wait() { l.started.Wait() }

func (f *feed) run(ctx context.Context, store *runtime.DataStore, started func()) {
	log := slog.With("bind", f.bind, "port", f.port)
	failures, version := 0, ""
	for {
		begin := time.Now()
		loaded, err := f.fetch(ctx, store, started)
		if ctx.Err() != nil {
			return
		}
		// Counted from the beginning of the load, so that slow loads do not
		// stretch the time between two of them.
		wait := max(0, f.refresh-time.Since(begin))
		if err != nil {
			failures++
			wait = retryDelay(failures, f.refresh)
			log.WarnContext(ctx, "Loading data failed", "error", err, "retry_in", wait.String())
		} else {
			if failures > 0 || loaded != version {
				log.InfoContext(ctx, "Data loaded", "data_version", loaded)
			}
			failures, version = 0, loaded
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// fetch loads the bind once and returns the version it got. It calls running
// when reads have begun to wait for the load.
func (f *feed) fetch(ctx context.Context, store *runtime.DataStore, running func()) (string, error) {
	version := ""
	err := store.Fetch(ctx, f.bind, f.data, func(ctx context.Context) (runtime.DataDelivery, error) {
		running()
		d, err := f.source.load(ctx)
		version = d.Version
		return d, err
	})
	f.source.taken(err == nil)
	return version, err
}

// retryDelay is how long to wait after the given number of failures in a row:
// 1s, 2s, 4s and so on, and never longer than refresh.
func retryDelay(failures int, refresh time.Duration) time.Duration {
	return min(time.Second<<min(failures-1, 20), maxBackoff, refresh)
}
