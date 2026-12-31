// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/runfile"
	"github.com/sentrie-sh/sentrie/runtime"
)

// gitSource loads a JSON file from a branch or tag of a git repository.
type gitSource struct {
	client  *gitClient
	refs    []string // full names, of which the repository must have one
	path    string
	timeout time.Duration
	names   []string

	last string // the last commit whose file arrived
	kept string // the same if every declaration took it, else ""
}

func newGitSource(p *runfile.Port, b *runfile.Bind, getenv func(string) string) (*gitSource, error) {
	header, err := gitHeader(p.Auth, getenv)
	if err != nil {
		return nil, err
	}
	refs := []string{p.Ref}
	if !strings.HasPrefix(p.Ref, "refs/") {
		refs = []string{"refs/heads/" + p.Ref, "refs/tags/" + p.Ref}
	}
	return &gitSource{
		client: &gitClient{url: strings.TrimRight(p.URL, "/"), header: header, http: newTransport()},
		refs:   refs, path: b.Path, timeout: time.Duration(p.Timeout), names: b.Data,
	}, nil
}

// gitHeader returns the Authorization header that the auth of a port stands for.
func gitHeader(auth *runfile.Auth, getenv func(string) string) (string, error) {
	if auth == nil {
		return "", nil
	}
	named := auth.Bearer
	if auth.Basic != nil {
		named = auth.Basic.Password
	}
	value, err := credential(named, getenv)
	if err != nil {
		return "", err
	}
	if strings.ContainsFunc(value, unicode.IsControl) { // maybe from a file that ends in a line break
		return "", fmt.Errorf("auth: environment variable %s has a line break or other control character in it", named.Env)
	}
	if auth.Basic != nil {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(auth.Basic.User+":"+value)), nil
	}
	return "Bearer " + value, nil
}

func (s *gitSource) taken(all bool) {
	s.kept = ""
	if all {
		s.kept = s.last
	}
}

func (s *gitSource) load(parent context.Context) (runtime.DataDelivery, error) {
	ctx, cancel := context.WithTimeout(parent, s.timeout)
	defer cancel()
	// As for https, max_age counts from before the request.
	d := runtime.DataDelivery{At: time.Now()}
	body, commit, err := s.get(ctx)
	if err != nil {
		if ctx.Err() != nil && parent.Err() == nil {
			return d, fmt.Errorf("the source did not answer in full within the timeout of %s", s.timeout)
		}
		return d, err
	}
	d.Version, s.last = commit, commit
	if commit == s.kept {
		d.Unchanged = true
		return d, nil
	}
	value, err := loader.DecodeDataJSON(body)
	if err != nil {
		return d, err
	}
	d.Values = make(map[string]box.Value, len(s.names))
	for _, name := range s.names {
		d.Values[name] = value
	}
	return d, nil
}

// get returns the file and the commit it is from, or a nil body when that is
// the kept commit.
func (s *gitSource) get(ctx context.Context) (body []byte, commit string, err error) {
	remote, err := s.client.connect(ctx)
	if err != nil {
		return nil, "", err
	}
	found, err := remote.refs(ctx, s.refs)
	switch {
	case err != nil:
		return nil, "", err
	case len(found) == 0:
		return nil, "", fmt.Errorf("the repository has no %s", strings.Join(s.refs, " or "))
	case len(found) > 1:
		// Whoever can create a tag must not be able to replace a branch.
		return nil, "", fmt.Errorf("the repository has both %s; write the full name in ref", strings.Join(s.refs, " and "))
	}
	commit = found[0].id
	if commit == s.kept {
		return nil, commit, nil
	}
	body, err = remote.file(ctx, commit, s.path, loader.MaxDataFileSize)
	return body, commit, err
}
