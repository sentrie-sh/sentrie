// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xeipuuv/gojsonschema"
)

// updateDescribe rewrites the golden files:
// go test ./cmd -run TestCmdTestSuite/TestPackDescribe -update-describe
//
//nolint:gochecknoglobals
var updateDescribe = flag.Bool("update-describe", false, "rewrite the pack describe golden files")

const (
	describeFixture = "testdata/describe/pack"
	describeExample = "../example_pack"
)

// runPack runs `sentrie pack <args>` and returns both streams.
func (s *CmdTestSuite) runPack(args ...string) (stdout, stderr string, err error) {
	s.T().Helper()
	stderr = s.captureStderr(func() {
		stdout = s.captureStdout(func() {
			err = Execute(s.T().Context(), Setup(s.T().Context(), "test"), append([]string{"sentrie", "pack"}, args...))
		})
	})
	return stdout, stderr, err
}

func (s *CmdTestSuite) describe(dir string, args ...string) string {
	s.T().Helper()
	out, _, err := s.runPack(append([]string{"describe", "--pack-location", dir}, args...)...)
	s.Require().NoError(err)
	return out
}

func (s *CmdTestSuite) TestPackDescribeGolden() {
	for name, dir := range map[string]string{"pack": describeFixture, "example_pack": describeExample} {
		for _, format := range []string{"json", "text"} {
			s.Run(name+"."+format, func() {
				out := s.describe(dir, "--format", format)
				golden := filepath.Join("testdata", "describe", name+".golden."+format)
				if *updateDescribe {
					s.Require().NoError(os.WriteFile(golden, []byte(out), 0o600))
				}
				want, err := os.ReadFile(golden)
				s.Require().NoError(err)
				s.Equal(string(want), out)
			})
		}
	}
	s.Equal(s.describe(describeFixture), s.describe(describeFixture, "--format", "text"), "text is the default")
}

// closeObjects sets additionalProperties to false on every object that lists
// its properties. The published schema leaves them open, because adding a field
// is not breaking; here an undocumented field must fail.
func closeObjects(node any) {
	switch n := node.(type) {
	case map[string]any:
		if _, ok := n["properties"].(map[string]any); ok {
			n["additionalProperties"] = false
		}
		for k, v := range n {
			if k != "if" && k != "then" { // these name part of an object the schema lists in full elsewhere
				closeObjects(v)
			}
		}
	case []any:
		for _, v := range n {
			closeObjects(v)
		}
	}
}

func (s *CmdTestSuite) TestPackDescribeMatchesSchema() {
	raw, err := os.ReadFile("pack_describe.schema.json")
	s.Require().NoError(err)
	var strict map[string]any
	s.Require().NoError(json.Unmarshal(raw, &strict))
	closeObjects(strict)

	for name, schema := range map[string]gojsonschema.JSONLoader{
		"published": gojsonschema.NewBytesLoader(raw),
		"strict":    gojsonschema.NewGoLoader(strict),
	} {
		for _, dir := range []string{describeFixture, describeExample} {
			s.Run(name+" "+filepath.Base(dir), func() {
				result, err := gojsonschema.Validate(schema, gojsonschema.NewStringLoader(s.describe(dir, "--format", "json")))
				s.Require().NoError(err)
				s.Empty(result.Errors())
			})
		}
	}
}

func (s *CmdTestSuite) TestPackDescribeIsTheSameFromAnyDirectory() {
	first := s.describe(describeFixture, "--format", "json")

	copied := filepath.Join(s.T().TempDir(), "elsewhere")
	s.Require().NoError(os.CopyFS(copied, os.DirFS(describeFixture)))
	s.Equal(first, s.describe(copied, "--format", "json"), "a copy in another place")
	const rule = "acme/access/gate/allow" // its text form reads the source file
	item := s.describe(describeFixture, rule)

	s.T().Chdir(filepath.Join(copied, "checks"))
	s.Equal(first, s.describe("..", "--format", "json"), "another working directory")
	s.Equal(first, s.describe(".", "--format", "json"), "the manifest found in a parent directory")
	s.Equal(item, s.describe(".", rule), "an item's declaration")
}

func (s *CmdTestSuite) TestPackDescribeRejectsAnInvalidPack() {
	const typedData = "namespace a\npolicy p {\n  data roles: list[string]\n  rule ok = true\n  export decision of ok\n}\n"
	for name, dir := range map[string]string{
		"syntax":     s.writeTestPack("namespace a\npolicy {"),
		"validation": s.writeTestPack("namespace a\npolicy p {\n  rule ok = missing\n  export decision of ok\n}\n"),
		"data type": s.writeDataPackDir("roles = \"roles.json\"\n", map[string]string{
			"roles.json": `{"admin": 1}`, "policy.sentrie": typedData,
		}),
	} {
		for _, format := range []string{"json", "text"} {
			s.Run(name+" "+format, func() {
				out, _, err := s.runPack("describe", "--pack-location", dir, "--format", format)
				s.Error(err)
				s.Empty(out)
				// An FQN that would resolve does not get past the same checks.
				out, _, err = s.runPack("describe", "a/p", "--pack-location", dir, "--format", format)
				s.Error(err)
				s.Empty(out)
			})
		}
	}
}

func (s *CmdTestSuite) TestPackDescribeKeepsWarningsOffStdout() {
	out, stderr, err := s.runPack("describe", "--pack-location", describeFixture, "--format", "json")
	s.Require().NoError(err)
	s.True(json.Valid([]byte(out)))
	s.Contains(stderr, `warning: pack permission "net" is declared but not enforced`)
	s.NotContains(out, "warning:")

	out, stderr, err = s.runPack("describe", "acme/access", "--pack-location", describeFixture, "--format", "json")
	s.Require().NoError(err)
	s.True(json.Valid([]byte(out)), "one item")
	s.Contains(stderr, "warning:")
	s.NotContains(out, "warning:")
}

func (s *CmdTestSuite) TestPackDescribeEngineConstraint() {
	SetEngineVersion("0.0.4")
	defer SetEngineVersion("")
	out, _, err := s.runPack("describe", "--pack-location", describeFixture)
	s.ErrorContains(err, "pack requires sentrie >=0.0.5")
	s.Empty(out)
	s.Contains(s.describe(describeFixture, "--skip-engine-check"), "describe-fixture 2.1.0")
}

func (s *CmdTestSuite) TestPackDescribeCompilesNoTypeScript() {
	dir := s.writeTestPack("namespace a\npolicy p {\n  use { f } from \"./broken\" as m\n  rule ok = m.f()\n  export decision of ok\n}\n")
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "broken.ts"), []byte("export function f( {{{"), 0o600))
	s.Contains(s.describe(dir), "./broken as m (local)")
}

func (s *CmdTestSuite) TestPackDescribeTextEscapesControlCharacters() {
	dir := s.writeTestPack("namespace a\npolicy p {\n  rule ok = true\n  export decision of ok\n}\n")
	manifest := strings.Replace(testPackToml, "version = \"0.0.1\"\n", `version = "0.0.1"
description = "caf\u00e9 \u001b[2Jgone\nexports  allow \u202e"
`, 1)
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "sentrie.pack.toml"), []byte(manifest), 0o600))
	s.Contains(s.describe(dir), `description  café \x1b[2Jgone\nexports  allow \u202e`+"\n")
}

func (s *CmdTestSuite) TestPackDescribeDoesNotCallAnUnknownLibraryBuiltin() {
	dir := s.writeTestPack("namespace a\npolicy p {\n  use { f } from @other/lib as m\n  rule ok = true\n  export decision of ok\n}\n")
	s.Contains(s.describe(dir, "--format", "json"), `"kind": "unknown"`)
}

// Free-text values other than the description are escaped too. The manifest
// schema wants URIs for repository and net, so those carry a bidi override.
func (s *CmdTestSuite) TestPackDescribeTextEscapesEveryFreeTextValue() {
	const esc = `\u001b`
	dir := s.writeDataPackDir("roles = \"r"+esc+".json\"\n", map[string]string{
		"r\x1b.json": `[]`,
		"policy.sentrie": "namespace a\npolicy p {\n  title \"t\x1b\"\n  description \"d\x1b\"\n  tag \"k\x1b\" = \"v\x1b\"\n" +
			"  use { f } from \"./m\x1b\" as m\n  rule ok = true\n  export decision of ok\n}\n",
		"m\x1b.ts": "export function f(): boolean { return true; }\n",
	})
	manifest, err := os.ReadFile(filepath.Join(dir, "sentrie.pack.toml"))
	s.Require().NoError(err)
	edited := strings.Replace(string(manifest), "version = \"0.0.1\"\n",
		"version = \"0.0.1\"\nlicense = \"l"+esc+"\"\nrepository = \"https://g\\u202e\"\n\n[permissions]\nnet = [\"https://n\\u202e\"]\n", 1)
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "sentrie.pack.toml"), []byte(edited), 0o600))

	out := s.describe(dir)
	s.NotContains(out, "\x1b")
	s.NotContains(out, "\u202e")
	for _, want := range []string{
		`license      l\x1b`, `repository   https://g\u202e`, `net: https://n\u202e`, `roles (default r\x1b.json)`,
		`policy p - t\x1b`, `description  d\x1b`, `k\x1b=v\x1b`, `./m\x1b as m`,
	} {
		s.Contains(out, want)
	}
}

func (s *CmdTestSuite) TestPackDescribeTextEscapesTypes() {
	dir := s.writeTestPack("namespace a\nshape T string @one_of(\"\x1b[2J\")\npolicy p {\n  fact f: string @one_of(\"\u202e\")\n  rule ok = true\n  export decision of ok\n}\n")
	out := s.describe(dir)
	s.Contains(out, `shape T string @one_of("\x1b[2J")`)
	s.Contains(out, `f: string @one_of("\u202e")`)
}

func (s *CmdTestSuite) TestPackDescribeArguments() {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{}, "pack needs a subcommand"},
		{[]string{"descrbe"}, `pack has no subcommand "descrbe"`},
		{[]string{"describe", "a/b", "--pack-location", describeFixture}, "no namespace of the pack is, or encloses, \"a/b\"; it has:\n  namespaces: acme/access"},
		{[]string{"describe", "-f", "json"}, `unknown flag "-f"`},
		{[]string{"describe", "--pack-location", describeFixture, "--format", "xml"}, `unknown --format "xml"`},
	} {
		s.Run(strings.Join(tc.args, " "), func() {
			out, _, err := s.runPack(tc.args...)
			s.ErrorContains(err, tc.want)
			s.Empty(out)
		})
	}
}

// A field taken in through a chain of `with` names the shape that declares it,
// not the direct base, and points at that declaration. A base or an import
// target is resolved as validation resolves it.
func (s *CmdTestSuite) TestPackDescribeResolvesAcrossNamespaces() {
	dir := s.writeTestPack(`namespace app
shape Top with lib/Mid {}
shape S { outer: string }
policy p {
  use { f } from @local/helper as h
  shape S { inner: string }
  shape V with S {}
  rule far = import decision ok from lib/base
  export decision of far
}
`)
	for name, content := range map[string]string{
		"lib.sentrie": "namespace lib\nshape Root { id: string }\nshape Mid with Root {}\nexport shape Mid\n" +
			"policy base {\n  rule ok = true\n  export decision of ok\n}\n",
		"helper.ts": "export function f(): boolean { return true; }\n",
	} {
		s.Require().NoError(os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}

	// Decoded into local types: the embedded *shapeBody cannot be unmarshalled into.
	type shape struct {
		With   *string
		Fields []struct {
			Name       string
			DeclaredIn string `json:"declared_in"`
			Location   sourceLocation
		}
	}
	var doc struct {
		Namespaces []struct {
			Shapes   []shape
			Policies []struct {
				Shapes  []shape
				Uses    []useDescription
				Imports []importDescription
			}
		}
	}
	s.Require().NoError(json.Unmarshal([]byte(s.describe(dir, "--format", "json")), &doc))
	s.Require().Len(doc.Namespaces, 2)
	app := doc.Namespaces[0]

	s.Require().Len(app.Shapes, 2)
	top := app.Shapes[1]
	s.Require().NotNil(top.With)
	s.Equal("lib/Mid", *top.With)
	s.Require().Len(top.Fields, 1)
	s.Equal("lib/Root", top.Fields[0].DeclaredIn)
	s.Equal("lib.sentrie", top.Fields[0].Location.File)
	s.Equal(2, top.Fields[0].Location.Line)

	s.Require().Len(app.Policies, 1)
	p := app.Policies[0]
	s.Require().Len(p.Shapes, 2)
	local := p.Shapes[1]
	s.Require().NotNil(local.With)
	s.Equal("app/p/S", *local.With, "a policy shape shadows the namespace shape as a base")
	s.Require().Len(local.Fields, 1)
	s.Equal("inner", local.Fields[0].Name)

	s.Require().Len(p.Uses, 1)
	s.Equal("@local/helper", p.Uses[0].Module)
	s.Equal("local", p.Uses[0].Kind)
	s.Require().Len(p.Imports, 1)
	s.Equal("lib/base/ok", p.Imports[0].Target)
}

// A pack with no optional table and no source file still matches the schema:
// every collection is empty rather than null.
func (s *CmdTestSuite) TestPackDescribeEmptyPackMatchesSchema() {
	dir := s.T().TempDir()
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "sentrie.pack.toml"), []byte(testPackToml), 0o600))
	schema, err := os.ReadFile("pack_describe.schema.json")
	s.Require().NoError(err)

	result, err := gojsonschema.Validate(
		gojsonschema.NewBytesLoader(schema),
		gojsonschema.NewStringLoader(s.describe(dir, "--format", "json")),
	)
	s.Require().NoError(err)
	s.Empty(result.Errors())
}

// These documents, with namespace-level declarations (#339) beside an entry of
// the manifest's [data] table, validate without a schema change.
func (s *CmdTestSuite) TestPackDescribeSchemaFitsDeclaredData() {
	raw, err := os.ReadFile("pack_describe.schema.json")
	s.Require().NoError(err)
	var strict map[string]any
	s.Require().NoError(json.Unmarshal(raw, &strict))
	closeObjects(strict)

	var doc packDescription
	s.Require().NoError(json.Unmarshal([]byte(s.describe(s.writeTestPack(
		"namespace acme/authz\npolicy p {\n  rule ok = true\n  export decision of ok\n}\n",
	), "--format", "json")), &doc))
	at := sourceLocation{File: "policy.sentrie", Line: 3, Column: 1}
	doc.Data = []packDataDescription{
		{ // the manifest's entry of the same name
			Name: "roles", Exported: true, Default: new("data/roles.json"),
			ReadBy: []dataReader{{Kind: "policy", FQN: "acme/authz/p", Alias: new("table"), Location: at}},
		},
		{ // data roles: RoleTable default "data/roles.json"
			Name: "roles", FQN: new("acme/authz/roles"), Exported: true, Type: new("RoleTable"),
			Default: new("data/roles.json"), Location: &at,
			ReadBy: []dataReader{
				{Kind: "derive", FQN: "acme/authz/has_role", Location: at},
				{Kind: "policy", FQN: "acme/authz/p", Alias: new("admins"), Type: new("RoleTable"), Location: at},
			},
		},
		{ // the same name in another namespace: data roles max_age "30m"
			Name: "roles", FQN: new("billing/roles"), MaxAge: new("30m"), Location: &at, ReadBy: []dataReader{},
		},
	}
	doc.Summary.Data = len(doc.Data)
	doc.Namespaces[0].Policies[0].Data = []policyDataDescription{
		{Name: "roles", Alias: new("table"), Location: at},
		{Name: "roles", Target: new("acme/authz/roles"), Alias: new("admins"), Type: new("RoleTable"), Location: at},
		{Name: "roles", Target: new("acme/authz/roles"), Location: at}, // read inline, with no let
	}

	result, err := gojsonschema.Validate(gojsonschema.NewGoLoader(strict), gojsonschema.NewGoLoader(doc))
	s.Require().NoError(err)
	s.Empty(result.Errors())
}

// Readers are sorted by FQN across namespaces, and a policy's repeated reads by
// alias, whatever the source order. The path is cleaned.
func (s *CmdTestSuite) TestPackDescribeOrdersDataReads() {
	dir := s.writeDataPackDir("roles = \"./roles.json\"\n", map[string]string{
		"roles.json": `{"admin": 1}`,
		"a.sentrie":  "namespace a\npolicy z {\n  data roles\n  rule ok = true\n  export decision of ok\n}\n",
		"b.sentrie": "namespace a/b\npolicy c {\n  data roles as second\n  data roles as first\n" +
			"  rule ok = true\n  export decision of ok\n}\n",
	})
	var doc struct{ Data []packDataDescription }
	s.Require().NoError(json.Unmarshal([]byte(s.describe(dir, "--format", "json")), &doc))
	s.Require().Len(doc.Data, 1)
	s.Require().NotNil(doc.Data[0].Default)
	s.Equal("roles.json", *doc.Data[0].Default)

	var got []string
	for _, r := range doc.Data[0].ReadBy {
		s.Require().NotNil(r.Alias)
		got = append(got, fmt.Sprintf("%s %s %s:%d", r.FQN, *r.Alias, r.Location.File, r.Location.Line))
	}
	s.Equal([]string{"a/b/c first b.sentrie:4", "a/b/c second b.sentrie:3", "a/z roles a.sentrie:3"}, got)
}

func (s *CmdTestSuite) TestCompareNullablePutsNullFirst() {
	s.Zero(compareNullable(nil, nil))
	s.Negative(compareNullable(nil, new("a")))
	s.Positive(compareNullable(new("a"), nil))
	s.Negative(compareNullable(new("a"), new("b")))
}
