// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runfile

import (
	"strings"
	"time"
)

const (
	okPort = "[port.p]\nadapter = \"https\"\nurl = \"https://config.internal\"\nrefresh = \"5m\"\n"
	okBind = "[bind.b]\nport = \"p\"\npath = \"/teams\"\ndata = [\"a/x\"]\n"
)

func (s *RunfileTestSuite) TestParseReadsPortsAndBinds() {
	r, err := Parse([]byte(`
[port.full]
adapter = "https"
url = "https://config.internal:8443/api"
refresh = "90s"
timeout = "250ms"
auth = { bearer = { env = "CONFIG_TOKEN" } }

[port.bare]
adapter = "https"
url = "http://localhost:1"
refresh = "1s"

[bind.teams]
port = "full"
path = "/teams?full=1"
data = ["a/x", "a/y"]
`))
	s.Require().NoError(err)
	s.Equal(&Port{
		Adapter: AdapterHTTPS, URL: "https://config.internal:8443/api",
		Refresh: Duration(90 * time.Second), Timeout: Duration(250 * time.Millisecond),
		Auth: &Auth{Bearer: &Secret{Env: "CONFIG_TOKEN"}},
	}, r.Ports["full"])
	s.Equal(Duration(DefaultTimeout), r.Ports["bare"].Timeout)
	s.Equal(5*time.Second, DefaultTimeout)
	s.Equal(Duration(time.Second), r.Ports["bare"].Refresh, "the minimum itself is allowed")
	s.Nil(r.Ports["bare"].Auth)
	s.Equal(&Bind{Port: "full", Path: "/teams?full=1", Data: []string{"a/x", "a/y"}}, r.Binds["teams"])
	s.Equal("1m30s", r.Ports["full"].Refresh.String())
}

func (s *RunfileTestSuite) TestPortURLs() {
	port := func(url string) string {
		return "[port.p]\nadapter = \"https\"\nrefresh = \"5m\"\nurl = " + url + "\n"
	}
	for _, url := range []string{
		"https://h", "https://h:1/base/", "HTTPS://h",
		"http://localhost", "http://127.0.0.1:8080", "http://127.8.9.1", "http://[::1]:8080",
	} {
		_, err := Parse([]byte(port(`"` + url + `"`)))
		s.NoError(err, url)
	}
	const (
		full   = "[port.p]: url: must be a full address"
		creds  = "[port.p]: url: must not contain a user name or password; use auth"
		query  = "[port.p]: url: must not have a query or a fragment"
		scheme = "[port.p]: url: must start with https://; http:// is allowed only for localhost"
	)
	for url, want := range map[string]string{
		"":                               "[port.p]: url: is missing",
		"config.internal":                full,
		"/path":                          full,
		"https://":                       full,
		"https://:443":                   full,
		"https:h":                        full,
		"https://user:hunter2@h:port":    full,
		"https://user:hunter2@h":         creds,
		"https://hunter2@h":              creds,
		"https://h?key=hunter2":          query,
		"https://h?":                     query,
		"https://h#f":                    query,
		"http://config.internal":         scheme,
		"http://localhost.example.com":   scheme,
		"http://127.0.0.1.example.com":   scheme,
		"http://10.0.0.1":                scheme,
		"http://[::2]":                   scheme,
		"ftp://localhost":                scheme,
		"file://h/etc":                   scheme,
		"http://user:hunter2@localhost/": creds,
	} {
		_, err := Parse([]byte(port(`"` + url + `"`)))
		s.Require().ErrorContains(err, want, url)
		s.NotContains(err.Error(), "hunter2", url)
	}
}

func (s *RunfileTestSuite) TestPortAndBindErrors() {
	port := func(lines string) string { return "[port.p]\n" + lines }
	const head = "adapter = \"https\"\nurl = \"https://h\"\n"
	bind := func(lines string) string { return okPort + "[bind.b]\n" + lines }
	path := func(p string) string { return bind("port = \"p\"\ndata = [\"a/x\"]\npath = " + p) }
	const (
		auth     = `[port.p]: auth: write { bearer = { env = "NAME" } }, where NAME is`
		slash    = `[bind.b]: path: must start with "/", such as "/flags"`
		double   = `[bind.b]: path: must not contain "//"`
		notAPort = `not a positive duration`
	)
	for _, c := range []struct{ name, src, want string }{
		{"no adapter", port("url = \"https://h\"\nrefresh = \"5m\""), `[port.p]: adapter is missing; use "https"`},
		{"other adapter", port("adapter = \"oci\""), `[port.p]: adapter: "oci" is not supported; use "https", "git" or "push"`},
		{"adapter in another case", port("adapter = \"HTTPS\""), `"HTTPS" is not supported`},
		{"no url", port("adapter = \"https\""), "[port.p]: url: is missing"},
		{"no refresh", port(head), "[port.p]: refresh is missing"},
		{"short refresh", port(head + "refresh = \"999ms\""), "[port.p]: refresh: 999ms is shorter than the minimum of 1s"},
		{"zero refresh", port(head + "refresh = \"0s\""), notAPort},
		{"negative refresh", port(head + "refresh = \"-5m\""), notAPort},
		{"refresh without a unit", port(head + "refresh = \"5\""), notAPort},
		{"empty refresh", port(head + "refresh = \"\""), notAPort},
		{"refresh is a number", port(head + "refresh = 300"), ""},
		{"zero timeout", port(head + "refresh = \"5m\"\ntimeout = \"0s\""), notAPort},
		{"negative timeout", port(head + "refresh = \"5m\"\ntimeout = \"-1s\""), notAPort},
		{"timeout is a number", port(head + "refresh = \"5m\"\ntimeout = 5"), ""},
		{"empty auth", port(head + "refresh = \"5m\"\nauth = {}"), auth},
		{"empty bearer", port(head + "refresh = \"5m\"\nauth = { bearer = {} }"), auth},
		{"blank variable", port(head + "refresh = \"5m\"\nauth = { bearer = { env = \" \" } }"), auth},
		{"token for a name", port(head + "refresh = \"5m\"\nauth = { bearer = { env = \"sk-hunter2.x\" } }"), auth},
		{"name starts with a digit", port(head + "refresh = \"5m\"\nauth = { bearer = { env = \"1TOKEN\" } }"), auth},
		{"name with a space", port(head + "refresh = \"5m\"\nauth = { bearer = { env = \"hunter2 \" } }"), auth},
		{"token in place of the table", port(head + "refresh = \"5m\"\nauth = { bearer = \"tok\" }"), ""},

		{"reserved bind", okPort + "[bind.default]\nport = \"p\"", `[bind.default]: "default" is the name of values that no bind delivers`},
		{"reserved bind for --data-file", okPort + "[bind.data-file]\nport = \"p\"", `[bind.data-file]: "data-file" is the name of values that no bind delivers`},
		{"no port", bind("path = \"/x\"\ndata = [\"a/x\"]"), "[bind.b]: port is missing"},
		{"unknown port", bind("port = \"q\""), "[bind.b]: port: there is no [port.q]"},
		{"no path", bind("port = \"p\"\ndata = [\"a/x\"]"), slash},
		{"relative path", path(`"teams"`), slash},
		{"two slashes", path(`"//other.host/x"`), double},
		{"two slashes later", path(`"/a//b"`), double},
		{"trailing two slashes", path(`"/a//"`), double},
		{"two slashes before a query", path(`"/a//b?x=1"`), double},
		{"empty bind name", okPort + "[bind.\"\"]\nport = \"p\"\npath = \"/x\"\ndata = [\"a/x\"]", `[bind.]: the name is empty`},
		{"address for a path", path(`"https://other.host/x"`), slash},
		{"fragment", path(`"/x#f"`), "[bind.b]: path: must not have a fragment"},
		{"bad escape", path(`"/%zz"`), "[bind.b]: path: is not a valid path"},
		{"dot", path(`"/a/./b"`), `[bind.b]: path: must not contain "."`},
		{"dot dot", path(`"/a/../b"`), `must not contain ".."`},
		{"trailing dot dot", path(`"/a/.."`), `must not contain ".."`},
		{"encoded dots", path(`"/%2e%2e/b"`), `must not contain ".."`},
		{"encoded dots, upper case", path(`"/a/%2E%2E"`), `must not contain ".."`},
		{"half encoded dots", path(`"/.%2e/b"`), `must not contain ".."`},
		{"encoded slash around dots", path(`"/a%2f..%2fb"`), `must not contain ".."`},
		{"encoded dot", path(`"/%2e"`), `must not contain "."`},
		{"no data", bind("port = \"p\"\npath = \"/x\""), "[bind.b]: data is missing"},
		{"empty data", bind("port = \"p\"\npath = \"/x\"\ndata = []"), "[bind.b]: data is missing"},
		{"data is a string", bind("port = \"p\"\npath = \"/x\"\ndata = \"a/x\""), ""},
		{"twice in one bind", bind("port = \"p\"\npath = \"/x\"\ndata = [\"a/x\", \"a/x\"]"), `[bind.b]: data: "a/x" is already fed by [bind.b]`},
		{"in two binds", okPort + okBind + "[bind.c]\nport = \"p\"\npath = \"/y\"\ndata = [\"a/y\", \"a/x\"]", `[bind.c]: data: "a/x" is already fed by [bind.b]; a declaration has one source`},

		{"unknown port key", okPort + "retries = 3", `[port.p]: unknown key "retries"; allowed: adapter, auth, max_body, ref, refresh, timeout, url`},
		{"port key in another case", okPort + "Timeout = \"1s\"", `[port.p]: unknown key "Timeout"`},
		{"url in another case", port("adapter = \"https\"\nURL = \"https://h\"\nrefresh = \"5m\""), `[port.p]: unknown key "URL"`},
		{"unknown bind key", okPort + okBind + "Data = []", `[bind.b]: unknown key "Data"; allowed: data, path, port`},
		{"unknown auth key", okPort + "auth = { digest = {}, bearer = { env = \"T\" } }", `[port.p.auth]: unknown key "digest"; allowed: basic, bearer`},
		{"auth key in another case", okPort + "auth = { Bearer = { env = \"T\" } }", `[port.p.auth]: unknown key "Bearer"`},
		{"token in the file", okPort + "auth = { bearer = { token = \"s\" } }", `[port.p.auth.bearer]: unknown key "token"; allowed: env`},
		{"env in another case", okPort + "auth = { bearer = { Env = \"T\" } }", `[port.p.auth.bearer]: unknown key "Env"`},
		{"ports in another case", "[Port.p]\nadapter = \"https\"", `unknown table "Port"`},
		{"binds plural", "[binds.b]\nport = \"p\"", `unknown table "binds"`},
	} {
		s.Run(c.name, func() {
			r, err := Parse([]byte(c.src))
			s.Require().Error(err)
			s.Contains(err.Error(), c.want)
			s.NotContains(err.Error(), "hunter2")
			s.Nil(r)
		})
	}
}

func (s *RunfileTestSuite) TestURLOf() {
	for _, c := range []struct{ base, path, want string }{
		{"https://h", "/teams", "https://h/teams"},
		{"https://h/", "/teams", "https://h/teams"},
		{"https://h:1/api/v1", "/teams", "https://h:1/api/v1/teams"},
		{"https://h/api/", "/teams/", "https://h/api/teams/"},
		{"https://h/api", "/teams?a=1&b=x%20y&a=2", "https://h/api/teams?a=1&b=x%20y&a=2"},
		{"https://h/api", "/a%2Fb/c%20d", "https://h/api/a%2Fb/c%20d"},
		{"https://h/a%20b", "/x", "https://h/a%20b/x"},
		{"https://h/api", "/%252e%252e", "https://h/api/%252e%252e"},
		{"https://h/api", "/@other.host", "https://h/api/@other.host"},
		{"https://h/api", "/x?next=//other", "https://h/api/x?next=//other"},
	} {
		r := &Runfile{Ports: map[string]*Port{"p": {URL: c.base}}}
		u, err := r.URLOf(&Bind{Port: "p", Path: c.path})
		s.Require().NoError(err, c.path)
		s.Equal(c.want, u.String())
	}
	r := &Runfile{Ports: map[string]*Port{"p": {URL: "nope"}, "q": {URL: "https://h"}}}
	_, err := r.URLOf(&Bind{Port: "p", Path: "/x"})
	s.Error(err)
	_, err = r.URLOf(&Bind{Port: "q", Path: "x"})
	s.Error(err)
}

const okPush = "[port.f]\nadapter = \"push\"\nauth = { bearer = { env = \"T\" } }\n"

func (s *RunfileTestSuite) TestParseReadsAPushPort() {
	r, err := Parse([]byte(okPush + "max_body = \"10MB\"\n[port.g]\nadapter = \"push\"\nauth = { bearer = { env = \"T\" } }\n[bind.b]\nport = \"f\"\ndata = [\"a/x\"]\n"))
	s.Require().NoError(err)
	s.Equal(&Port{Adapter: AdapterPush, MaxBody: 10_000_000, Auth: &Auth{Bearer: &Secret{Env: "T"}}}, r.Ports["f"])
	s.Zero(r.Ports["g"].MaxBody)
	s.Zero(r.Ports["g"].Timeout, "no default timeout on a push port")
	s.Equal(&Bind{Port: "f", Data: []string{"a/x"}}, r.Binds["b"])
}

func (s *RunfileTestSuite) TestSizes() {
	for text, want := range map[string]Size{
		"1KB": 1000, "1KiB": 1024, "2MB": 2_000_000, "2MiB": 2 << 20, "3GB": 3_000_000_000, "3GiB": 3 << 30,
		"9223372036854775KB": 9223372036854775000, "8589934591GiB": 8589934591 << 30,
	} {
		r, err := Parse([]byte(okPush + "max_body = \"" + text + "\""))
		s.Require().NoError(err, text)
		s.Equal(want, r.Ports["f"].MaxBody, text)
	}
	for _, text := range []string{
		"", "0KB", "0MiB", "-1KB", "10", "10B", "KB", "MiB", "10mb", "10 MB", " 10MB", "10MB ", "1.5MB", "10TB", "0x10KB",
		"9223372036854776KB", "8589934592GiB", "99999999999999999999KB",
	} {
		_, err := Parse([]byte(okPush + "max_body = \"" + text + "\""))
		s.ErrorContains(err, "is not a size", "%q", text)
	}
	// Only a string is a size: a bare number would be bytes, unchecked.
	for _, value := range []string{"100", "-1", "0", "1.5", "true", "[]"} {
		r, err := Parse([]byte(okPush + "max_body = " + value))
		s.Error(err, "max_body = %s gave %+v", value, r)
	}
}

func (s *RunfileTestSuite) TestPushErrors() {
	for _, c := range []struct{ name, src, want string }{
		{"url", okPush + "url = \"https://h\"", "[port.f]: url: a push port has none"},
		{"refresh", okPush + "refresh = \"5m\"", "[port.f]: refresh: a push port has none"},
		{"timeout", okPush + "timeout = \"5s\"", "[port.f]: timeout: a push port has none"},
		{"no auth", "[port.f]\nadapter = \"push\"", "[port.f]: auth is missing; writers must present a token"},
		{"empty auth", "[port.f]\nadapter = \"push\"\nauth = {}", "[port.f]: auth: write { bearer"},
		{"token for a name", "[port.f]\nadapter = \"push\"\nauth = { bearer = { env = \"sk-hunter2.x\" } }", "[port.f]: auth: write { bearer"},
		{"path on a push bind", okPush + "[bind.b]\nport = \"f\"\npath = \"/x\"\ndata = [\"a/x\"]", "[bind.b]: path: a bind on a push port has none"},
		{"no data", okPush + "[bind.b]\nport = \"f\"", "[bind.b]: data is missing"},
		{"max_body on https", okPort + "max_body = \"1MB\"", "[port.p]: max_body: only a push port has one"},
		{"fed by both", okPush + okPort + okBind + "[bind.c]\nport = \"f\"\ndata = [\"a/x\"]", "is already fed by"},
		{"key in another case", okPush + "Max_Body = \"1MB\"", `unknown key "Max_Body"`},
	} {
		s.Run(c.name, func() {
			_, err := Parse([]byte(c.src))
			s.Require().ErrorContains(err, c.want)
			s.NotContains(err.Error(), "hunter2")
		})
	}
}

const okGit = "[port.g]\nadapter = \"git\"\nurl = \"https://git.internal/data.git\"\nref = \"main\"\nrefresh = \"5m\"\n"

func (s *RunfileTestSuite) TestParseReadsAGitPort() {
	r, err := Parse([]byte(okGit + "timeout = \"2s\"\nauth = { basic = { user = \"x-token\", password = { env = \"T\" } } }\n" +
		"[port.h]\nadapter = \"git\"\nurl = \"http://localhost:1\"\nref = \"v1.0\"\nrefresh = \"1s\"\nauth = { bearer = { env = \"B\" } }\n" +
		"[bind.b]\nport = \"g\"\npath = \"data/a b?#%.json\"\ndata = [\"a/x\"]\n"))
	s.Require().NoError(err)
	s.Equal(&Port{
		Adapter: AdapterGit, URL: "https://git.internal/data.git", Ref: "main",
		Refresh: Duration(5 * time.Minute), Timeout: Duration(2 * time.Second),
		Auth: &Auth{Basic: &Basic{User: "x-token", Password: &Secret{Env: "T"}}},
	}, r.Ports["g"])
	s.Equal(Duration(DefaultGitTimeout), r.Ports["h"].Timeout)
	s.Equal(30*time.Second, DefaultGitTimeout)
	s.Equal(&Auth{Bearer: &Secret{Env: "B"}}, r.Ports["h"].Auth)
	s.Equal("data/a b?#%.json", r.Binds["b"].Path, "a file path is not a URL")

	for _, ref := range []string{"main", "release/1.2", "refs/heads/main", "refs/tags/v1.0", "v1.0", "a-b_c", "@"} {
		_, err := Parse([]byte(strings.Replace(okGit, `"main"`, `"`+ref+`"`, 1)))
		s.NoError(err, ref)
	}
}

func (s *RunfileTestSuite) TestGitPortErrors() {
	noRef := strings.Replace(okGit, "ref = \"main\"\n", "", 1)
	ref := func(v string) string { return noRef + "ref = " + v }
	auth := func(v string) string { return okGit + "auth = " + v }
	path := func(v string) string { return okGit + "[bind.b]\nport = \"g\"\ndata = [\"a/x\"]\npath = " + v }
	const (
		badRef   = "is not the name of a branch or tag"
		userRule = `[port.g]: auth: basic: user must be a name without ":"`
		password = "[port.g]: auth: basic: write { user"
		plain    = "[bind.b]: path: must be a plain path"
		control  = "[bind.b]: path: must not contain control characters"
	)
	cases := []struct{ name, src, want string }{
		{"no ref", noRef, "[port.g]: ref: is missing"},
		{"empty ref", ref(`""`), "[port.g]: ref: is missing"},
		{"ref on https", okPort + "ref = \"main\"", "[port.p]: ref: only a git port has one"},
		{"ref on push", okPush + "ref = \"main\"", "[port.f]: ref: only a git port has one"},
		{"basic on https", okPort + "auth = { basic = { user = \"u\", password = { env = \"T\" } } }", "[port.p]: auth: basic: only a git port has it"},
		{"basic on push", "[port.f]\nadapter = \"push\"\nauth = { basic = { user = \"u\", password = { env = \"T\" } } }", "[port.f]: auth: basic: only a git port has it"},
		{"both auths", auth(`{ bearer = { env = "T" }, basic = { user = "u", password = { env = "T" } } }`), "[port.g]: auth: use either bearer or basic"},
		{"neither auth", auth(`{}`), "[port.g]: auth: write { bearer"},
		{"bad bearer", auth(`{ bearer = { env = "hunter2.x" } }`), "[port.g]: auth: write { bearer"},
		{"no user", auth(`{ basic = { password = { env = "T" } } }`), userRule},
		{"colon in user", auth(`{ basic = { user = "a:b", password = { env = "T" } } }`), userRule},
		{"control in user", auth(`{ basic = { user = "a\nb", password = { env = "T" } } }`), userRule},
		{"no password", auth(`{ basic = { user = "u" } }`), password},
		{"password without env", auth(`{ basic = { user = "u", password = {} } }`), password},
		{"password for a name", auth(`{ basic = { user = "u", password = { env = "hunter2.x" } } }`), password},
		{"password in the file", auth(`{ basic = { user = "u", password = "hunter2" } }`), ""},
		{"password value key", auth(`{ basic = { user = "u", password = { value = "hunter2" } } }`), `unknown key "value"`},
		{"unknown basic key", auth(`{ basic = { user = "u", token = "hunter2" } }`), `[port.g.auth.basic]: unknown key "token"`},
		{"max_body", okGit + "max_body = \"1MB\"", "[port.g]: max_body: only a push port has one"},
		{"no url", strings.Replace(okGit, "url = \"https://git.internal/data.git\"\n", "", 1), "[port.g]: url: is missing"},
		{"ssh url", strings.Replace(okGit, "https://git.internal", "ssh://git.internal", 1), "[port.g]: url: must start with https://"},
		{"remote http", strings.Replace(okGit, "https:", "http:", 1), "[port.g]: url: must start with https://"},
		{"token in url", strings.Replace(okGit, "git.internal", "u:hunter2@git.internal", 1), "[port.g]: url: must not contain a user name or password"},
		{"no refresh", strings.Replace(okGit, "refresh = \"5m\"\n", "", 1), "[port.g]: refresh is missing"},

		{"no path", okGit + "[bind.b]\nport = \"g\"\ndata = [\"a/x\"]", "[bind.b]: path: is missing"},
		{"leading slash", path(`"/a.json"`), plain},
		{"trailing slash", path(`"a/"`), plain},
		{"two slashes", path(`"a//b"`), plain},
		{"dot", path(`"./a"`), plain},
		{"dot dot", path(`"a/../b"`), plain},
		{"only dot dot", path(`".."`), plain},
		{"newline", path(`"a\nb"`), control},
		{"tab", path(`"a\tb"`), control},
		{"nul", path(`"a\u0000b"`), control},
		{"delete", path(`"a\u007fb"`), control},
	}
	for name, bad := range map[string]string{
		"dash": "-x", "plus": "+main", "space": "a b", "tilde": "a~1", "caret": "a^", "colon": "a:b",
		"question": "a?", "star": "a*", "bracket": "a[", "backslash": `a\\b`, "newline": `a\nb`, "nul": `a\u0000`,
		"dots": "a..b", "reflog": "a@{1}", "two slashes": "a//b", "leading slash": "/a", "trailing slash": "a/",
	} {
		cases = append(cases, struct{ name, src, want string }{"ref with " + name, ref(`"` + bad + `"`), badRef})
	}
	for _, c := range cases {
		s.Run(c.name, func() {
			_, err := Parse([]byte(c.src))
			s.Require().Error(err)
			s.Contains(err.Error(), c.want)
			s.NotContains(err.Error(), "hunter2")
		})
	}
}
