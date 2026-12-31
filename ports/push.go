// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/runfile"
	"github.com/sentrie-sh/sentrie/runtime"
)

// Why a write was refused. The dataset is then as it was.
var (
	ErrUnauthorized = errors.New("the bearer token is missing or wrong")
	ErrUnknownBind  = errors.New("the token's port has no such bind")
	ErrMalformed    = errors.New("malformed dataset")
	ErrNoDataset    = errors.New("the bind has no dataset yet; send all of it with PUT first")
	ErrNotKeyed     = errors.New("the dataset is not a JSON object, so it has no keys to change")
	ErrRejected     = errors.New("the dataset was rejected")
)

// Receiver holds the binds of the push ports of one runfile.
type Receiver struct {
	pushed []*Pushed
}

// Pushed is the dataset of one push bind.
type Pushed struct {
	bind    string
	names   []string
	token   [sha256.Size]byte
	maxBody int64
	store   *runtime.DataStore

	mu      sync.Mutex // one write at a time
	value   box.Value  // as written, before any declaration's type applied
	version uint64     // counts the accepted writes; 0 means no dataset yet
}

// NewReceiver prepares the push binds of rf, whose writes go to store. It
// returns nil when there are none. It reads the tokens that writers must present
// through getenv, and fails when one is not set.
func NewReceiver(rf *runfile.Runfile, getenv func(string) string, store *runtime.DataStore) (*Receiver, error) {
	r := &Receiver{}
	for _, name := range slices.Sorted(maps.Keys(rf.Binds)) {
		b := rf.Binds[name]
		p := rf.Ports[b.Port]
		if p.Adapter != runfile.AdapterPush {
			continue
		}
		token, err := credential(p.Auth.Bearer, getenv)
		if err != nil {
			return nil, fmt.Errorf("[port.%s]: %w", b.Port, err)
		}
		if strings.ContainsFunc(token, func(c rune) bool { return c <= ' ' || c > '~' }) {
			return nil, fmt.Errorf("[port.%s]: auth: the token in %s has a space, line break or other character that no request can carry", b.Port, p.Auth.Bearer.Env)
		}
		r.pushed = append(r.pushed, &Pushed{
			bind: name, names: b.Data, token: sha256.Sum256([]byte(token)),
			maxBody: cmp.Or(int64(p.MaxBody), loader.MaxDataFileSize), store: store,
		})
	}
	if len(r.pushed) == 0 {
		return nil, nil
	}
	return r, nil
}

// Bind returns the dataset that a writer with the given token may change. The
// binds of other ports look to it as if they did not exist.
func (r *Receiver) Bind(name, token string) (*Pushed, error) {
	sum := sha256.Sum256([]byte(token))
	known := false
	for _, p := range r.pushed {
		// Digests have one length, so the time says nothing about the token.
		if subtle.ConstantTimeCompare(p.token[:], sum[:]) != 1 {
			continue
		}
		if p.bind == name {
			return p, nil
		}
		known = true
	}
	if known {
		return nil, ErrUnknownBind
	}
	return nil, ErrUnauthorized
}

// MaxBody is the largest request body to read for the dataset, in bytes.
func (p *Pushed) MaxBody() int64 { return p.maxBody }

// Replace makes the JSON document in body the dataset. It returns the new
// version, as do the other writes.
func (p *Pushed) Replace(ctx context.Context, body []byte) (string, error) {
	value, err := loader.DecodeDataJSON(body)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	return p.write(ctx, func() (box.Value, error) { return value, nil })
}

// SetKeys sets each top-level key of the JSON object in body and leaves the
// others as they are. A null is a value like any other.
func (p *Pushed) SetKeys(ctx context.Context, body []byte) (string, error) {
	value, err := loader.DecodeDataJSON(body)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	set, ok := value.DictValue()
	if !ok {
		return "", fmt.Errorf("%w: PATCH takes a JSON object with the keys to set", ErrMalformed)
	}
	return p.changeKeys(ctx, func(keys map[string]box.Value) { maps.Copy(keys, set) })
}

// DeleteKey removes a top-level key. It is no error if there is none, so that a
// writer can repeat a request whose answer it did not get.
func (p *Pushed) DeleteKey(ctx context.Context, key string) (string, error) {
	return p.changeKeys(ctx, func(keys map[string]box.Value) { delete(keys, key) })
}

// changeKeys needs a whole dataset to start from. Without one, a key that is
// only not sent yet would read as one that does not exist, and a deny list would
// let its subject through.
func (p *Pushed) changeKeys(ctx context.Context, change func(map[string]box.Value)) (string, error) {
	return p.write(ctx, func() (box.Value, error) {
		if p.version == 0 {
			return box.Undefined(), ErrNoDataset
		}
		keys, ok := p.value.DictValue()
		if !ok {
			return box.Undefined(), ErrNotKeyed
		}
		keys = maps.Clone(keys) // decisions read the old one
		change(keys)
		return box.Dict(keys), nil
	})
}

// write delivers the value that next makes, if every declaration takes it.
func (p *Pushed) write(ctx context.Context, next func() (box.Value, error)) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	value, err := next()
	if err != nil {
		return "", err
	}
	version := strconv.FormatUint(p.version+1, 10)
	values := make(map[string]box.Value, len(p.names))
	for _, name := range p.names {
		values[name] = value
	}
	err = p.store.Deliver(ctx, runtime.DataDelivery{
		Bind: p.bind, Version: version, At: time.Now(), Values: values, AllOrNothing: true,
	})
	switch {
	case err != nil && ctx.Err() != nil: // the writer went away
		return "", err
	case err != nil:
		return "", fmt.Errorf("%w: %w", ErrRejected, err)
	}
	p.value = value
	p.version++
	return version, nil
}
