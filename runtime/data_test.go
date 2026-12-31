// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"os"
	"path/filepath"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/loader"
)

const dataRolesJSON = `{"admin": ["read", "write"], "viewer": ["read"]}`

// buildDataExecutor writes files into a fresh pack, runs the load pipeline and
// returns NewExecutor's result.
func (s *RuntimeTestSuite) buildDataExecutor(files map[string]string) (Executor, error) {
	ctx := s.T().Context()
	dir := s.T().TempDir()
	s.Require().NoError(os.WriteFile(filepath.Join(dir, loader.PackFileName), []byte(testPackManifest), 0o644))
	for name, content := range files {
		path := filepath.Join(dir, name)
		s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o755))
		s.Require().NoError(os.WriteFile(path, []byte(content), 0o644))
	}
	packFile, err := loader.LoadPack(ctx, dir)
	s.Require().NoError(err)
	programs, err := loader.LoadPrograms(ctx, packFile)
	s.Require().NoError(err)
	idx := index.CreateIndex()
	s.Require().NoError(idx.SetPack(ctx, packFile))
	for _, program := range programs {
		s.Require().NoError(idx.AddProgram(ctx, program))
	}
	s.Require().NoError(idx.Validate(ctx))
	return NewExecutor(idx)
}

func (s *RuntimeTestSuite) dataDecision(exec Executor, ns, policy, rule string, facts map[string]any) any {
	s.T().Helper()
	out, err := exec.ExecRule(s.T().Context(), ns, policy, rule, facts)
	s.Require().NoError(err, rule)
	return out.Decision.Value.Any()
}

func (s *RuntimeTestSuite) TestDataReadByPolicy() {
	exec, err := s.buildDataExecutor(map[string]string{
		"data/roles.json": dataRolesJSON,
		"limit.json":      `2`,
		"policy.sentrie": `namespace data/test

data roles default "data/roles.json"
data limit: number default "limit.json"

policy p {
  fact user: string
  fact cap?: number default data limit
  let table = data roles

  rule canWrite = "write" in table[user]
  rule viewerPerms = count(data roles.viewer)
  rule same = table == data data/test/roles
  rule half = (data limit) / 2
  rule fromDefault = cap
  rule inLambda = collect([1, 2], (n: number) => { yield n * data limit })
  rule inBlock = {
    let l = data limit
    yield l + 1
  }

  export decision of canWrite
    attach limit as data limit
  export decision of viewerPerms
  export decision of same
  export decision of half
  export decision of fromDefault
  export decision of inLambda
  export decision of inBlock
}
`,
	})
	s.Require().NoError(err)
	defer func() { _ = exec.Close() }()

	get := func(rule, user string) any {
		return s.dataDecision(exec, "data/test", "p", rule, map[string]any{"user": user})
	}
	s.Equal(box.Bool(true).Any(), get("canWrite", "admin"))
	s.Equal(box.Bool(false).Any(), get("canWrite", "viewer"))
	s.EqualValues(1, get("viewerPerms", "x"))
	s.Equal(box.Bool(true).Any(), get("same", "x"))
	s.EqualValues(1, get("half", "x"))
	s.EqualValues(2, get("fromDefault", "x"))
	s.Equal([]any{float64(2), float64(4)}, get("inLambda", "x"))
	s.EqualValues(3, get("inBlock", "x"))

	out, err := exec.ExecRule(s.T().Context(), "data/test", "p", "canWrite", map[string]any{"user": "admin"})
	s.Require().NoError(err)
	s.Require().Contains(out.Attachments, "limit")
	s.EqualValues(2, out.Attachments["limit"].Any())
}

func (s *RuntimeTestSuite) TestDataDefaultCheckedAtExecutorBuild() {
	policy := func(typ string) map[string]string {
		return map[string]string{
			"roles.json": dataRolesJSON,
			"policy.sentrie": `namespace data/test

shape RoleTable dict[list[string]]

data roles: ` + typ + ` default "roles.json"
`,
		}
	}
	exec, err := s.buildDataExecutor(policy("RoleTable"))
	s.Require().NoError(err)
	_ = exec.Close()

	for _, typ := range []string{"list[string]", "dict[list[number]]", `dict[list[string @maxlength(2)]]`} {
		_, err := s.buildDataExecutor(policy(typ))
		s.Require().Error(err, typ)
		s.Contains(err.Error(), `default "roles.json" of data 'data/test/roles' does not match its declared type`)
	}
}

func (s *RuntimeTestSuite) TestDataSetDefaultBindsAsASet() {
	exec, err := s.buildDataExecutor(map[string]string{
		"s.json": `["b", "a"]`,
		"policy.sentrie": `namespace data/test
data tags: set[string] default "s.json"
data plain default "s.json"
policy p {
  rule asSet = data tags
  rule asList = data plain
  export decision of asSet
  export decision of asList
}
`,
	})
	s.Require().NoError(err)
	defer func() { _ = exec.Close() }()
	s.Equal([]any{"a", "b"}, s.dataDecision(exec, "data/test", "p", "asSet", nil))
	s.Equal([]any{"b", "a"}, s.dataDecision(exec, "data/test", "p", "asList", nil))

	_, err = s.buildDataExecutor(map[string]string{
		"s.json":         `["a", "a"]`,
		"policy.sentrie": "namespace data/test\ndata tags: set[string] default \"s.json\"\n",
	})
	s.Require().ErrorContains(err, "duplicate set element")
}

// A declared type's shape names resolve in the declaring namespace, also when
// the reader has a shape of the same name.
func (s *RuntimeTestSuite) TestDataTypeResolvesInTheDeclaringNamespace() {
	exec, err := s.buildDataExecutor(map[string]string{
		"role.json": `{"grants": ["read"]}`,
		"lib.sentrie": `namespace acme/lib
shape Role { grants: list[string] }
data role: Role default "role.json"
export data role
derive grantCount = () => { yield count(data role.grants) }
export derive grantCount
`,
		"app.sentrie": `namespace app
shape Role { other: number }
data role default "role.json"
policy p {
  rule qualified = count(data acme/lib/role.grants)
  rule derived = acme/lib/grantCount()
  export decision of qualified
  export decision of derived
}
`,
	})
	s.Require().NoError(err)
	defer func() { _ = exec.Close() }()
	s.EqualValues(1, s.dataDecision(exec, "app", "p", "qualified", nil))
	s.EqualValues(1, s.dataDecision(exec, "app", "p", "derived", nil))
}

// A derive reads data of the namespace it is written in, exported or not, and
// keeps doing so when memoized or passed to a higher-order builtin.
func (s *RuntimeTestSuite) TestDataReadInsideDerives() {
	exec, err := s.buildDataExecutor(map[string]string{
		"lib.json": `["a", "b"]`,
		"app.json": `["z"]`,
		"lib.sentrie": `namespace acme/lib
data allow default "lib.json"
derive listed = (v: string): boolean => { yield v in data allow }
derive pick = (vs: list[string]): list[string] => { yield filter(vs, listed) }
export derive pick
export derive listed
`,
		"app.sentrie": `namespace app
data allow default "app.json"
derive mine = (v: string): boolean => { yield v in data allow }
policy p {
  derive own = () => { yield data allow }
  rule imported = acme/lib/listed("a")
  rule importedMiss = acme/lib/listed("z")
  rule memoized = acme/lib/listed("b")!60 and acme/lib/listed("b")!60
  rule filtered = acme/lib/pick(["a", "z", "b"])
  rule local = filter(["a", "z"], mine)
  rule policyDerive = own()
  export decision of imported
  export decision of importedMiss
  export decision of memoized
  export decision of filtered
  export decision of local
  export decision of policyDerive
}
`,
	})
	s.Require().NoError(err)
	defer func() { _ = exec.Close() }()
	get := func(rule string) any { return s.dataDecision(exec, "app", "p", rule, nil) }
	s.Equal(box.Bool(true).Any(), get("imported"))
	s.Equal(box.Bool(false).Any(), get("importedMiss"))
	for range 2 {
		s.Equal(box.Bool(true).Any(), get("memoized"))
	}
	s.Equal([]any{"a", "b"}, get("filtered"))
	s.Equal([]any{"z"}, get("local"))
	s.Equal([]any{"z"}, get("policyDerive"))
}

// A declaration with no default has no value: reading it is an error, not
// undefined.
func (s *RuntimeTestSuite) TestDataWithoutDefaultCannotBeRead() {
	exec, err := s.buildDataExecutor(map[string]string{
		"policy.sentrie": `namespace data/test
data later
policy p {
  rule r = data later is defined
  export decision of r
}
`,
	})
	s.Require().NoError(err)
	defer func() { _ = exec.Close() }()
	_, err = exec.ExecRule(s.T().Context(), "data/test", "p", "r", nil)
	s.Require().ErrorIs(err, ErrDataNotReady)
	s.ErrorContains(err, "data 'data/test/later' cannot be read: it has no value yet at ")
}

// A TypeScript module receives a copy of data: mutating its argument does not
// change the value the policy, or any later evaluation, reads.
func (s *RuntimeTestSuite) TestDataImmutableFromModules() {
	exec, err := s.buildDataExecutor(map[string]string{
		"roles.json": dataRolesJSON,
		"mut.ts": `export function mutate(x: any): number {
  x.admin[0] = "changed";
  x.extra = ["y"];
  delete x.viewer;
  return 1;
}
`,
		"policy.sentrie": `namespace data/test

data roles default "roles.json"

policy p {
  use { mutate } from "./mut" as m

  rule after = {
    let roles = data roles
    let touched = m.mutate(roles)
    yield touched == 1 and count(roles["admin"]) == 2 and roles["admin"][0] == "read" and roles["extra"] is not defined and roles["viewer"] is defined
  }
  rule admin = data roles["admin"]

  export decision of after
  export decision of admin
}
`,
	})
	s.Require().NoError(err)
	defer func() { _ = exec.Close() }()

	for range 2 {
		s.Equal(box.Bool(true).Any(), s.dataDecision(exec, "data/test", "p", "after", nil))
	}
	s.Equal([]any{"read", "write"}, s.dataDecision(exec, "data/test", "p", "admin", nil))
}

// A read resolves where it is written, not where it runs: a function handed to
// another namespace's derive still reads its own namespace's data.
func (s *RuntimeTestSuite) TestDataReadResolvesWhereWritten() {
	exec, err := s.buildDataExecutor(map[string]string{
		"lib.json": `"lib"`,
		"app.json": `"app"`,
		"lib.sentrie": `namespace acme/lib
data who default "lib.json"
derive run = (f) => { yield collect([1], f) }
export derive run
`,
		"app.sentrie": `namespace acme/app
data who default "app.json"
data only default "app.json"
derive mine = (n: number) => { yield data who }
policy p {
  let sameName = (n: number) => { yield data who }
  let onlyHere = (n: number) => { yield data only }
  rule lambda = acme/lib/run(sameName)
  rule unknownThere = acme/lib/run(onlyHere)
  rule passedDerive = acme/lib/run(mine)
  export decision of lambda
  export decision of unknownThere
  export decision of passedDerive
}
`,
	})
	s.Require().NoError(err)
	defer func() { _ = exec.Close() }()
	for _, rule := range []string{"lambda", "unknownThere", "passedDerive"} {
		s.Equal([]any{"app"}, s.dataDecision(exec, "acme/app", "p", rule, nil), rule)
	}
}

// A function can reach another policy inside a list, through a decision import.
// It still reads the data of the namespace it was written in,
// whether or not the policy that runs it declares that name.
func (s *RuntimeTestSuite) TestDataReadInAnImportedLambda() {
	exec, err := s.buildDataExecutor(map[string]string{
		"s.json": `{"k":"n1"}`,
		"t.json": `{"k":"n2"}`,
		"a.sentrie": `namespace n1
data secret default "s.json"
data roles default "s.json"
policy a {
  rule roleReader = { yield [(x) => { yield data roles }] }
  rule secretReader = { yield [(x) => { yield data secret }] }
  export decision of roleReader
  export decision of secretReader
}
`,
		"b.sentrie": `namespace n2
data roles default "t.json"
policy b {
  rule q = import decision roleReader from n1/a
  rule r = import decision secretReader from n1/a
  rule sameName = { yield collect([1], q.value[0]) }
  rule notDeclaredHere = { yield collect([1], r.value[0]) }
  export decision of sameName
  export decision of notDeclaredHere
}
`,
	})
	s.Require().NoError(err)
	defer func() { _ = exec.Close() }()

	want := []any{map[string]any{"k": "n1"}}
	for _, rule := range []string{"sameName", "notDeclaredHere"} {
		s.Equal(want, s.dataDecision(exec, "n2", "b", rule, nil), rule)
	}
}
