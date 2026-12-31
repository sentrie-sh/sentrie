// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/runfile"
	"github.com/sentrie-sh/sentrie/runtime"
)

// gitSource loads a JSON file of a git repository with the git command. A load
// keeps nothing on disk: it asks for the commit of the ref and, if that is not
// the kept one, fetches the commit and the file into a directory that it removes.
type gitSource struct {
	git     string // path of the command
	url     string
	scheme  string // the only transport that git may use
	refs    []string
	path    string
	header  string // the Authorization header; "" sends none
	timeout time.Duration
	names   []string
	env     []string // of the machine

	last string // the last commit whose file arrived
	kept string // the same if every declaration took it, else ""
}

// gitEnv lists the variables of the machine that reach git: where to find
// things, and certificates. The rest could change what git does or what it sends
// to the source.
var gitEnv = []string{
	"PATH", "TMPDIR", "TMP", "TEMP",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "GIT_SSL_CAINFO", "GIT_SSL_CAPATH",
}

// gitProxyEnv is for https sources only. An http source is on this machine, and
// git would hand the request to the proxy all the same, credentials included.
var gitProxyEnv = []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"}

func newGitSource(p *runfile.Port, b *runfile.Bind, getenv func(string) string) (*gitSource, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("a git port needs the git command: %w", err)
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return nil, err
	}
	header, err := gitHeader(p.Auth, getenv)
	if err != nil {
		return nil, err
	}
	s := &gitSource{
		git: git, url: u.String(), scheme: u.Scheme, refs: []string{p.Ref}, path: b.Path,
		header: header, timeout: time.Duration(p.Timeout), names: b.Data,
	}
	if !strings.HasPrefix(p.Ref, "refs/") {
		s.refs = []string{"refs/heads/" + p.Ref, "refs/tags/" + p.Ref}
	}
	names := gitEnv
	if u.Scheme == "https" {
		names = slices.Concat(gitEnv, gitProxyEnv)
	}
	for _, name := range names {
		if v := getenv(name); v != "" {
			s.env = append(s.env, name+"="+v)
		}
	}
	return s, nil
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
		return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(auth.Basic.User+":"+value)), nil
	}
	return "Authorization: Bearer " + value, nil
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
	dir, err := os.MkdirTemp("", "sentrie-git-")
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// The empty template keeps out hooks that the machine's own may have.
	if _, err := s.run(ctx, dir, "init", "--quiet", "--bare", "--template="); err != nil {
		return nil, "", err
	}
	ref, commit, err := s.resolve(ctx, dir)
	if err != nil || commit == s.kept {
		return nil, commit, err
	}
	// blob:none leaves out the content of every file. git gets that of the one
	// that cat-file reads.
	if _, err := s.run(ctx, dir, "fetch", "--quiet", "--depth=1", "--no-tags", "--filter=blob:none", s.url, ref); err != nil {
		return nil, "", err
	}
	// The ref may have moved since it was resolved.
	out, err := s.run(ctx, dir, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return nil, "", err
	}
	commit = strings.TrimSpace(string(out))
	entry, err := s.run(ctx, dir, "ls-tree", "-z", commit, "--", s.path)
	if err != nil {
		return nil, "", err
	}
	mode, rest, _ := strings.Cut(string(entry), " ")
	_, rest, _ = strings.Cut(rest, " ")
	blob, _, _ := strings.Cut(rest, "\t")
	switch mode {
	case "100644", "100755":
	case "":
		return nil, "", fmt.Errorf("commit %s has no file %q", commit, s.path)
	default:
		return nil, "", fmt.Errorf("%q in commit %s is not a regular file", s.path, commit)
	}
	body, err = s.run(ctx, dir, "cat-file", "blob", blob)
	return body, commit, err
}

// resolve returns the full name of the ref and the commit it is at.
func (s *gitSource) resolve(ctx context.Context, dir string) (ref, commit string, err error) {
	args := []string{"ls-remote", "--quiet", s.url}
	for _, ref := range s.refs {
		args = append(args, ref, ref+"^{}")
	}
	out, err := s.run(ctx, dir, args...)
	if err != nil {
		return "", "", err
	}
	at := map[string]string{}
	for line := range strings.Lines(string(out)) {
		id, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		at[name] = id
	}
	for _, name := range s.refs {
		id := at[name]
		if id == "" {
			continue
		}
		if ref != "" {
			// Whoever can create a tag must not be able to replace a branch.
			return "", "", fmt.Errorf("the repository has both %s and %s; write the full name in ref", ref, name)
		}
		ref, commit = name, id
		if peeled := at[name+"^{}"]; peeled != "" { // an annotated tag points to its commit
			commit = peeled
		}
	}
	if ref == "" {
		return "", "", fmt.Errorf("the repository has no %s", strings.Join(s.refs, " or "))
	}
	return ref, commit, nil
}

// run runs a git command in the repository at dir and returns what it prints.
func (s *gitSource) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	config := []string{
		"--literal-pathspecs",
		"-c", "http.followRedirects=false", // one could send the credentials elsewhere
		"-c", "gc.auto=0", "-c", "maintenance.auto=false", // they outlive the command
		"-c", "http.emptyAuth=false", // on Windows it could send the login of the machine
		// Where killTree cannot end the process that git starts for the network,
		// it ends by itself when the source hangs.
		"-c", "http.lowSpeedLimit=1", "-c", fmt.Sprintf("http.lowSpeedTime=%d", int(s.timeout/time.Second)+1),
	}
	if s.header != "" {
		config = append(config, "--config-env=http.extraHeader=SENTRIE_GIT_HEADER") // not in the process list
	}
	cmd := exec.CommandContext(ctx, s.git, append(config, args...)...)
	cmd.Dir = dir
	cmd.Env = append([]string{
		"GIT_DIR=" + dir,
		"HOME=" + dir, // no .gitconfig and no .netrc
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=" + s.scheme,
		"SENTRIE_GIT_HEADER=" + s.header,
		"LC_ALL=C",
	}, s.env...)
	killTree(cmd)
	cmd.WaitDelay = time.Second // where killTree does nothing, that process holds the pipes
	var stdout, stderr cappedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	switch {
	case stdout.full && args[0] == "cat-file":
		return nil, fmt.Errorf("the dataset is larger than the %d byte limit", loader.MaxDataFileSize)
	case err != nil:
		return nil, gitError(args[0], err, stderr.b.String())
	}
	return stdout.b.Bytes(), nil
}

// cappedBuffer refuses to grow past the size limit of a dataset, which stops the
// command that writes to it.
type cappedBuffer struct {
	b    bytes.Buffer // not embedded: io.Copy would find its ReadFrom and skip Write
	full bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if int64(b.b.Len()+len(p)) > loader.MaxDataFileSize {
		b.full = true
		return 0, errors.New("too much output")
	}
	return b.b.Write(p)
}

// gitError makes an error of a failed command from what it printed.
func gitError(command string, err error, stderr string) error {
	if strings.Contains(stderr, "terminal prompts disabled") {
		return errors.New("the source asks for credentials, or does not accept those of the port")
	}
	if text := strings.Join(strings.Fields(stderr), " "); text != "" {
		const limit = 500
		return fmt.Errorf("git %s: %s", command, strings.ToValidUTF8(text[:min(len(text), limit)], ""))
	}
	return fmt.Errorf("git %s: %w", command, err)
}
