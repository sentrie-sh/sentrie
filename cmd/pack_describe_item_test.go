// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xeipuuv/gojsonschema"
)

// describedItems names one item of each kind in the fixture pack, with the
// name of its golden files.
//
//nolint:gochecknoglobals
var describedItems = []struct{ golden, fqn, kind string }{
	{"namespace", "acme/access", ""},
	{"policy", "acme/access/gate", ""},
	{"rule", "acme/access/gate/allow", ""},
	{"internal_rule", "acme/access/gate/within", ""},
	{"shape", "acme/access/Account", ""},
	{"alias_shape", "acme/access/Region", ""},
	{"derive", "acme/access/over", ""},
	{"policy_shape", "acme/access/gate/Verdict", "shape"},
	{"policy_derive", "acme/access/gate/double", ""},
}

func (s *CmdTestSuite) describeItem(fqn, kind string, args ...string) string {
	s.T().Helper()
	args = append([]string{fqn}, args...)
	if kind != "" {
		args = append(args, "--kind", kind)
	}
	return s.describe(describeFixture, args...)
}

func (s *CmdTestSuite) TestPackDescribeItemGolden() {
	for _, item := range describedItems {
		for _, format := range []string{"json", "text"} {
			s.Run(item.golden+"."+format, func() {
				out := s.describeItem(item.fqn, item.kind, "--format", format)
				golden := filepath.Join("testdata", "describe", "item", item.golden+".golden."+format)
				if *updateDescribe {
					s.Require().NoError(os.MkdirAll(filepath.Dir(golden), 0o755))
					s.Require().NoError(os.WriteFile(golden, []byte(out), 0o600))
				}
				want, err := os.ReadFile(golden)
				s.Require().NoError(err)
				s.Equal(string(want), out)
			})
		}
	}
}

func (s *CmdTestSuite) TestPackDescribeItemMatchesSchema() {
	raw, err := os.ReadFile("pack_describe.schema.json")
	s.Require().NoError(err)
	var strict map[string]any
	s.Require().NoError(json.Unmarshal(raw, &strict))
	closeObjects(strict)

	for name, loader := range map[string]gojsonschema.JSONLoader{
		"published": gojsonschema.NewBytesLoader(raw),
		"strict":    gojsonschema.NewGoLoader(strict),
	} {
		schema, err := gojsonschema.NewSchema(loader)
		s.Require().NoError(err)
		for _, item := range describedItems {
			s.Run(name+" "+item.golden, func() {
				out := s.describeItem(item.fqn, item.kind, "--format", "json")
				result, err := schema.Validate(gojsonschema.NewStringLoader(out))
				s.Require().NoError(err)
				s.Empty(result.Errors())

				// The entry is checked against its kind, not only as an object.
				var doc map[string]any
				s.Require().NoError(json.Unmarshal([]byte(out), &doc))
				entry, ok := doc["item"].(map[string]any)
				s.Require().True(ok)
				delete(entry, "location")
				result, err = schema.Validate(gojsonschema.NewGoLoader(doc))
				s.Require().NoError(err)
				s.False(result.Valid(), "an entry without its location")

				// children, attachments and reads are null for exactly the other kinds.
				for field, empty := range map[string]any{
					"children": []any{}, "attachments": []any{},
					"reads": map[string]any{"facts": []any{}, "data": []any{}, "rules": []any{}},
				} {
					s.Require().NoError(json.Unmarshal([]byte(out), &doc))
					if doc[field] == nil {
						doc[field] = empty
					} else {
						doc[field] = nil
					}
					result, err = schema.Validate(gojsonschema.NewGoLoader(doc))
					s.Require().NoError(err)
					s.False(result.Valid(), field)
				}
			})
		}
	}
}

// The entry of an item is the one the whole-pack document holds for it.
func (s *CmdTestSuite) TestPackDescribeItemEqualsItsWholePackEntry() {
	var pack struct{ Namespaces []map[string]any }
	s.Require().NoError(json.Unmarshal([]byte(s.describe(describeFixture, "--format", "json")), &pack))
	entries := map[string]any{} // by kind and FQN
	add := func(kind string, items any) {
		list, ok := items.([]any)
		s.Require().True(ok, kind)
		for _, item := range list {
			entry, ok := item.(map[string]any)
			s.Require().True(ok, kind)
			fqn, ok := entry["fqn"].(string)
			s.Require().True(ok, kind)
			entries[kind+" "+fqn] = entry
		}
	}
	for _, ns := range pack.Namespaces {
		add("namespace", []any{ns})
		add("policy", ns["policies"])
		add("shape", ns["shapes"])
		add("derive", ns["derives"])
		policies, ok := ns["policies"].([]any)
		s.Require().True(ok)
		for _, p := range policies {
			policy, ok := p.(map[string]any)
			s.Require().True(ok)
			add("rule", policy["rules"])
			add("shape", policy["shapes"])
			add("derive", policy["derives"])
		}
	}
	s.Require().Len(entries, 14)

	for key, want := range entries {
		s.Run(key, func() {
			kind, fqn, _ := strings.Cut(key, " ")
			var doc struct {
				Kind, FQN string
				Item      any
			}
			s.Require().NoError(json.Unmarshal([]byte(s.describeItem(fqn, kind, "--format", "json")), &doc))
			s.Equal(kind, doc.Kind)
			s.Equal(fqn, doc.FQN)
			s.Equal(want, doc.Item)
		})
	}
}

func (s *CmdTestSuite) writeNestedPack() string {
	s.T().Helper()
	dir := s.writeTestPack("namespace a\npolicy b {\n  rule c = true\n  rule d = true\n  export decision of c\n}\n")
	for name, content := range map[string]string{
		"abc.sentrie":  "namespace a/b/c\nshape S { id: string }\n",
		"abcd.sentrie": "namespace a/b/c/d\nshape S { id: string }\n",
		"x.sentrie":    "namespace a/x\nshape S { id: string }\n",
		"xy.sentrie":   "namespace a/x_y\nshape S { id: string }\n",
		"xz.sentrie":   "namespace a/x/z\nshape S { id: string }\n",
	} {
		s.Require().NoError(os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	return dir
}

func (s *CmdTestSuite) TestPackDescribeAmbiguousItem() {
	dir := s.writeNestedPack()
	out, _, err := s.runPack("describe", "a/b/c", "--pack-location", dir)
	s.ErrorContains(err, "\"a/b/c\" is ambiguous: namespace, rule (in policy a/b). Pass --kind")
	s.Empty(out)
	for _, kind := range []string{"namespace", "rule"} {
		s.True(strings.HasPrefix(s.describe(dir, "a/b/c", "--kind", kind), kind+" a/b/c"), kind)
	}

	_, _, err = s.runPack("describe", "acme/access/gate/Verdict", "--pack-location", describeFixture)
	s.ErrorContains(err, "is ambiguous: rule (in policy acme/access/gate), shape (in policy acme/access/gate)")
	_, _, err = s.runPack("describe", "a/b/c", "--kind", "shape", "--pack-location", dir)
	s.ErrorContains(err, "\"a/b/c\" names no shape; it names: namespace, rule (in policy a/b)")
}

// A child is a namespace with no other namespace in between. a/x_y starts with
// a/x but is not below it.
func (s *CmdTestSuite) TestPackDescribeNamespaceChildren() {
	dir := s.writeNestedPack()
	for fqn, want := range map[string][]string{
		"a":       {"a/b/c", "a/x", "a/x_y"},
		"a/b/c":   {"a/b/c/d"},
		"a/x":     {"a/x/z"},
		"a/x/z":   {},
		"a/b/c/d": {},
	} {
		s.Run(fqn, func() {
			var doc struct{ Children []string }
			s.Require().NoError(json.Unmarshal([]byte(s.describe(dir, fqn, "--kind", "namespace", "--format", "json")), &doc))
			s.Equal(want, doc.Children)
		})
	}
}

func (s *CmdTestSuite) TestPackDescribeItemNotFound() {
	nested := s.writeNestedPack()
	for _, tc := range []struct{ dir, fqn, want string }{
		{
			describeFixture, "acme/access/gat",
			"namespace acme/access has no policy, shape, derive or child namespace named \"gat\"; it has:\n" +
				"  policies: audit, gate\n  shapes: Account, Base, Region\n  derives: over",
		},
		{
			describeFixture, "acme/access/gate/alow",
			"policy acme/access/gate has no rule, shape or derive named \"alow\"; it has:\n" +
				"  rules: Verdict, allow, known, within\n  shapes: Verdict\n  derives: double",
		},
		{describeFixture, "acme/access/gat/allow", "namespace acme/access has no policy, shape, derive or child namespace named \"gat\""},
		{describeFixture, "acme/access/gate/allow/x", "\"acme/access/gate/allow\" names a rule (in policy acme/access/gate), which holds no other item"},
		{describeFixture, "acme", "no namespace of the pack is, or encloses, \"acme\"; it has:\n  namespaces: acme/access"},
		{nested, "a/b/c/x", "namespace a/b/c has no policy, shape, derive or child namespace named \"x\"; it has:\n  shapes: S\n  child namespaces: a/b/c/d"},
		{describeFixture, "acme//access", "is not an FQN"},
		{describeFixture, "acme/access/", "is not an FQN"},
	} {
		s.Run(tc.fqn, func() {
			out, _, err := s.runPack("describe", tc.fqn, "--pack-location", tc.dir)
			s.ErrorContains(err, tc.want)
			s.Empty(out)
		})
	}
}

func (s *CmdTestSuite) TestPackDescribeItemArguments() {
	const fqn = "acme/access/gate"
	want := s.describe(describeFixture, fqn, "--format", "json")
	for _, args := range [][]string{
		{"describe", "--format", "json", fqn, "--pack-location", describeFixture},
		{"describe", "--pack-location", describeFixture, "--format", "json", fqn},
		{"describe", "--kind", "policy", fqn, "--format", "json", "--pack-location", describeFixture},
		{"describe", fqn, "--format", "json", "--pack-location", describeFixture, "--skip-engine-check"},
	} {
		out, _, err := s.runPack(args...)
		s.Require().NoError(err, args)
		s.Equal(want, out, args)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--skip-engine-check", fqn}, `--skip-engine-check takes no value (got "acme/access/gate"); put it after the FQN`},
		{[]string{fqn, "extra", "words"}, "takes one FQN, got extra arguments: [\"extra\" \"words\"]"},
		{[]string{""}, "got an empty FQN"},
		{[]string{fqn, "--kind", "fact"}, `unknown --kind "fact": use one of namespace, policy, rule, shape, derive`},
		{[]string{fqn, "--kind"}, "--kind needs a value"},
		{[]string{"--kind", "rule"}, "--kind needs an FQN"},
		{[]string{fqn, "-k", "rule"}, `unknown flag "-k"`},
	} {
		s.Run(strings.Join(tc.args, " "), func() {
			out, _, err := s.runPack(append([]string{"describe"}, tc.args...)...)
			s.ErrorContains(err, tc.want)
			s.Empty(out)
		})
	}
}

// The declaration carries comments and strings the report otherwise leaves out.
func (s *CmdTestSuite) TestPackDescribeItemEscapesTheDeclaration() {
	dir := s.writeTestPack("namespace a\npolicy p {\n  -- note \x1b[2J\n  rule ok = \"\u202e\" == \"x\"\n  export decision of ok\n}\n")
	out := s.describe(dir, "a/p")
	s.Contains(out, `  -- note \x1b[2J`+"\n")
	s.Contains(out, `rule ok = "\u202e" == "x"`)
	s.NotContains(out, "\x1b")
	s.NotContains(out, "\u202e")
}

// The declaration is printed from the file's text, which holds the comments and
// heredoc tags the parsed statement does not.
func (s *CmdTestSuite) TestPackDescribeItemDeclarationKeepsTheSourceLayout() {
	dir := s.writeTestPack(strings.ReplaceAll("namespace a\npolicy p {\n  -- why\n  rule ok = <<<TXT\n"+
		"first\nsecond\nTXT\n    == \"x\"\n  export decision of ok\n}\n", "\n", "\r\n"))
	const heredoc = "<<<TXT\nfirst\nsecond\nTXT\n"
	s.True(strings.HasSuffix(s.describe(dir, "a/p/ok"), "\n\nrule ok = "+heredoc+"  == \"x\"\n"))
	s.True(strings.HasSuffix(s.describe(dir, "a/p"),
		"\n\npolicy p {\n  -- why\n  rule ok = "+heredoc+"    == \"x\"\n  export decision of ok\n}\n"))
}

func (s *CmdTestSuite) TestPackDescribeItemKeepsHeredocWhitespace() {
	dir := s.writeTestPack("namespace a\npolicy p {\n  rule r = <<<T\n\tindented  \nT\n  export decision of r\n}\n")
	s.Contains(s.describe(dir, "a/p/r"), "\n\tindented  \n")
}

// referencesPack covers what a rule reads through lets, and references between
// policies and namespaces.
func (s *CmdTestSuite) referencesPack() string {
	s.T().Helper()
	dir := s.writeTestPack(`namespace a/b
shape User { id: string }
shape Admin with User { level: number }
export shape User
derive twice = (n: number): number => { yield n * 2 }
export derive twice

policy p {
  fact who: User as user
  fact unused: string
  fact limit?: number default twice(2)
  let level = twice(limit)
  let deep = { let user = 1 yield level + user }
  rule base = deep > 1
  rule top = default false when base { yield user.id == "x" }
  rule lone = true
  export decision of top
    attach note as level
}
`)
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "other.sentrie"), []byte(`namespace c
policy q {
  fact u: a/b/User
  rule r = import decision top from a/b/p with who as u with unused as "x"
  rule n = a/b/twice(1) == 2
  export decision of r
  export decision of n
}
`), 0o600))
	return dir
}

func (s *CmdTestSuite) TestPackDescribeRuleReads() {
	dir := s.referencesPack()
	for fqn, want := range map[string][]string{
		// deep's own let named user does not hide the fact: the runtime reads facts first.
		"a/b/p/base": {"fact limit", "fact who"},
		"a/b/p/top":  {"fact limit", "fact who", "rule base"},
		"a/b/p/lone": {},
		"c/q/r":      {"fact u"},
		"c/q/n":      {},
	} {
		s.Run(fqn, func() {
			var doc struct {
				Reads map[string][]struct{ Name string }
			}
			s.Require().NoError(json.Unmarshal([]byte(s.describe(dir, fqn, "--format", "json")), &doc))
			got := []string{}
			for _, group := range []string{"facts", "data", "rules"} {
				for _, entry := range doc.Reads[group] {
					got = append(got, strings.TrimSuffix(group, "s")+" "+entry.Name)
				}
			}
			s.Equal(want, got)
		})
	}
	s.Contains(s.describe(describeFixture, "acme/access/gate/within"), "reads        fact who: Account as account (required)\n")
}

func (s *CmdTestSuite) TestPackDescribeReferencedBy() {
	dir := s.referencesPack()
	for fqn, want := range map[string][]string{
		"a/b/User":   {"shape a/b/Admin policy.sentrie:3:18", "policy a/b/p policy.sentrie:9:13", "policy c/q other.sentrie:3:11"},
		"a/b/twice":  {"policy a/b/p policy.sentrie:11:31", "policy a/b/p policy.sentrie:12:15", "rule c/q/n other.sentrie:5:12"},
		"a/b/p/base": {"rule a/b/p/top policy.sentrie:15:33"},
		"a/b/p/top":  {"rule c/q/r other.sentrie:4:12"},
		"a/b/p/lone": {}, // read by nothing
		"a/b/p":      {"rule c/q/r other.sentrie:4:12"},
		"a/b":        {"policy c/q other.sentrie:3:11", "rule c/q/n other.sentrie:5:12", "rule c/q/r other.sentrie:4:12"},
		"c":          {},
	} {
		s.Run(fqn, func() {
			var doc struct {
				ReferencedBy []itemReference `json:"referenced_by"`
			}
			s.Require().NoError(json.Unmarshal([]byte(s.describe(dir, fqn, "--format", "json")), &doc))
			got := []string{}
			for _, r := range doc.ReferencedBy {
				got = append(got, fmt.Sprintf("%s %s %s:%d:%d", r.Kind, r.FQN, r.Location.File, r.Location.Line, r.Location.Column))
			}
			s.Equal(want, got)
		})
	}
	s.Contains(s.describe(dir, "a/b/p/top"), "used by      rule c/q/r (other.sentrie:4:12)\n")
}

// Data is read like a fact, lambda lets that call each other are each followed
// once, and a derive is named as the place of its own references.
func (s *CmdTestSuite) TestPackDescribeReadsThroughRecursiveLets() {
	dir := s.writeDataPackDir("roles = \"roles.json\"\n", map[string]string{
		"roles.json": `{}`,
		"policy.sentrie": `namespace a
derive one = (n: number): number => { yield n }
derive two = (n: number): number => { yield one(n) }
policy p {
  fact limit: number
  data roles
  let ping = (n: number) => { yield n == 0 or pong(n - 1) }
  let pong = (n: number) => { yield ping(n) and roles is defined }
  rule r = ping(limit)
  export decision of r
}
`,
	})
	var doc struct {
		Reads        map[string][]struct{ Name string }
		ReferencedBy []itemReference `json:"referenced_by"`
	}
	s.Require().NoError(json.Unmarshal([]byte(s.describe(dir, "a/p/r", "--format", "json")), &doc))
	s.Require().Len(doc.Reads["facts"], 1)
	s.Equal("limit", doc.Reads["facts"][0].Name)
	s.Require().Len(doc.Reads["data"], 1)
	s.Equal("roles", doc.Reads["data"][0].Name)

	s.Require().NoError(json.Unmarshal([]byte(s.describe(dir, "a/one", "--format", "json")), &doc))
	s.Require().Len(doc.ReferencedBy, 1)
	s.Equal("derive a/two", doc.ReferencedBy[0].Kind+" "+doc.ReferencedBy[0].FQN)
}
