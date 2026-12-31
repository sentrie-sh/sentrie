// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runfile

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The transports of a port.
const (
	AdapterHTTPS = "https" // Sentrie loads the data, again and again
	AdapterPush  = "push"  // writers send the data to a running serve
)

// DefaultTimeout bounds one load of a port that sets no timeout. It is below
// the default evaluation deadline, so a decision that waits for a source that
// hangs fails with that reason instead of running out of time.
const DefaultTimeout = 5 * time.Second

// minRefresh keeps a typo such as "1ms" from flooding the source.
const minRefresh = time.Second

// reservedBinds are what traces and /health/deep call values that no bind
// delivered: from the pack, and from --data-file.
var reservedBinds = []string{"default", "data-file"}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Port is a connection to a source of data.
type Port struct {
	Adapter string `toml:"adapter"`
	Auth    *Auth  `toml:"auth"`

	// Of an https port.
	URL     string   `toml:"url"`
	Refresh Duration `toml:"refresh"`
	Timeout Duration `toml:"timeout"` // DefaultTimeout when left out

	// Of a push port.
	MaxBody Size `toml:"max_body"` // 0 when left out
}

// Auth is what Sentrie sends to the source of an https port, and what the
// writers of a push port must present.
type Auth struct {
	Bearer *Secret `toml:"bearer"`
}

// Secret names the environment variable that holds a credential. The value is
// never in the runfile, so that the file is safe to commit.
type Secret struct {
	Env string `toml:"env"`
}

// Bind is one dataset: where it is on a port, and the data declarations it
// feeds, by full name. On a push port it has no path.
type Bind struct {
	Port string   `toml:"port"`
	Path string   `toml:"path"`
	Data []string `toml:"data"`
}

// Duration is a positive duration written like "30s" or "5m".
type Duration time.Duration

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil || v <= 0 {
		return fmt.Errorf("%q is not a positive duration such as \"30s\" or \"5m\"", text)
	}
	*d = Duration(v)
	return nil
}

func (d Duration) String() string { return time.Duration(d).String() }

// URLOf returns the address of the dataset of b, a bind of r on an https port.
func (r *Runfile) URLOf(b *Bind) (*url.URL, error) {
	base, err := parsePortURL(r.Ports[b.Port].URL)
	if err != nil {
		return nil, err
	}
	ref, err := parseBindPath(b.Path)
	if err != nil {
		return nil, err
	}
	u := base.JoinPath(ref.EscapedPath())
	u.RawQuery = ref.RawQuery
	return u, nil
}

// checkPorts checks the port and bind tables and fills in default timeouts.
func (r *Runfile) checkPorts() error {
	for _, name := range slices.Sorted(maps.Keys(r.Ports)) {
		if err := r.Ports[name].check(); err != nil {
			return fmt.Errorf("[port.%s]: %w", name, err)
		}
	}
	fedBy := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(r.Binds)) {
		b := r.Binds[name]
		if err := r.checkBind(name, b); err != nil {
			return fmt.Errorf("[bind.%s]: %w", name, err)
		}
		for _, data := range b.Data {
			if first, ok := fedBy[data]; ok {
				return fmt.Errorf("[bind.%s]: data: %q is already fed by [bind.%s]; a declaration has one source", name, data, first)
			}
			fedBy[data] = name
		}
	}
	return nil
}

func (p *Port) check() error {
	switch p.Adapter {
	case AdapterHTTPS:
		if err := p.checkHTTPS(); err != nil {
			return err
		}
	case AdapterPush:
		if err := p.checkPush(); err != nil {
			return err
		}
	case "":
		return fmt.Errorf("adapter is missing; use %q or %q", AdapterHTTPS, AdapterPush)
	default:
		return fmt.Errorf("adapter: %q is not supported; use %q or %q", p.Adapter, AdapterHTTPS, AdapterPush)
	}
	// The text is not repeated: it may be the token itself, written here by
	// mistake.
	if p.Auth != nil && (p.Auth.Bearer == nil || !envName.MatchString(p.Auth.Bearer.Env)) {
		return errors.New("auth: write { bearer = { env = \"NAME\" } }, where NAME is the environment variable that holds the token")
	}
	return nil
}

func (p *Port) checkPush() error {
	switch {
	case p.URL != "":
		return errors.New("url: a push port has none; writers send the data to serve")
	case p.Refresh != 0:
		return errors.New("refresh: a push port has none; writers decide when to send data")
	case p.Timeout != 0:
		return errors.New("timeout: a push port has none")
	case p.Auth == nil:
		return errors.New("auth is missing; writers must present a token: { bearer = { env = \"NAME\" } }")
	}
	return nil
}

func (p *Port) checkHTTPS() error {
	if p.MaxBody != 0 {
		return errors.New("max_body: only a push port has one")
	}
	if _, err := parsePortURL(p.URL); err != nil {
		return fmt.Errorf("url: %w", err)
	}
	switch refresh := time.Duration(p.Refresh); {
	case refresh == 0:
		return errors.New("refresh is missing; it says how often to load, such as \"5m\"")
	case refresh < minRefresh:
		return fmt.Errorf("refresh: %s is shorter than the minimum of %s", refresh, minRefresh)
	}
	if p.Timeout == 0 {
		p.Timeout = Duration(DefaultTimeout)
	}
	return nil
}

func (r *Runfile) checkBind(name string, b *Bind) error {
	switch {
	case name == "":
		return errors.New("the name is empty")
	case slices.Contains(reservedBinds, name):
		return fmt.Errorf("%q is the name of values that no bind delivers; choose another", name)
	case b.Port == "":
		return errors.New("port is missing")
	case r.Ports[b.Port] == nil:
		return fmt.Errorf("port: there is no [port.%s]", b.Port)
	}
	if r.Ports[b.Port].Adapter == AdapterPush {
		if b.Path != "" {
			return errors.New("path: a bind on a push port has none; its name is its address")
		}
	} else if _, err := parseBindPath(b.Path); err != nil {
		return fmt.Errorf("path: %w", err)
	}
	if len(b.Data) == 0 {
		return errors.New("data is missing; it lists the declarations to feed, such as \"acme/authz/teams\"")
	}
	return nil
}

// parsePortURL parses a port's url. Its errors do not repeat the text, which
// may hold a password that someone wrote there by mistake.
func parsePortURL(text string) (*url.URL, error) {
	u, err := url.Parse(text)
	switch {
	case text == "":
		return nil, errors.New("is missing")
	case err != nil || u.Hostname() == "":
		return nil, errors.New("must be a full address such as \"https://config.internal\"")
	case u.User != nil:
		return nil, errors.New("must not contain a user name or password; use auth")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return nil, errors.New("must not have a query or a fragment; a query goes into the path of a bind")
	case u.Scheme == "http" && isLoopback(u.Hostname()):
	case u.Scheme != "https":
		return nil, errors.New("must start with https://; http:// is allowed only for localhost")
	}
	return u, nil
}

// parseBindPath parses the path of a bind, which may have a query. It must stay
// under the port's url.
func parseBindPath(text string) (*url.URL, error) {
	if !strings.HasPrefix(text, "/") {
		return nil, errors.New("must start with \"/\", such as \"/flags\"")
	}
	// Before parsing, which reads the word after a leading "//" as a host.
	if path, _, _ := strings.Cut(text, "?"); strings.Contains(path, "//") {
		return nil, errors.New("must not contain \"//\"")
	}
	u, err := url.Parse(text)
	if err != nil {
		return nil, errors.New("is not a valid path")
	}
	if u.Fragment != "" {
		return nil, errors.New("must not have a fragment")
	}
	for segment := range strings.SplitSeq(u.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, fmt.Errorf("must not contain %q", segment)
		}
	}
	return u, nil
}

func isLoopback(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}
