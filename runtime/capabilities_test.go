// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/capabilities"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/pack"
	"github.com/sentrie-sh/sentrie/parser"
	"github.com/sentrie-sh/sentrie/trinary"
	"github.com/sentrie-sh/sentrie/xerr"
)

// The builtin gate runs at dispatch even when the static check was skipped.
func (s *RuntimeTestSuite) TestGetTargetRefusesUngrantedBuiltin() {
	ctx := s.T().Context()
	p := newEvalTestPolicy()
	exec := &executorImpl{capabilities: &capabilities.Capabilities{Builtins: []string{"count"}}}
	ec := NewExecutionContext(p, exec)

	call := ast.NewCallExpression(ast.NewIdentifier("now", stubRange()), nil, false, nil, stubRange())
	_, err := getTarget(ctx, ec, exec, p, call)
	s.Require().Error(err)
	s.True(errors.Is(err, xerr.ErrNotGranted))
	s.Contains(err.Error(), `builtin "now"`)

	call = ast.NewCallExpression(ast.NewIdentifier("count", stubRange()), nil, false, nil, stubRange())
	target, err := getTarget(ctx, ec, exec, p, call)
	s.Require().NoError(err)
	s.NotNil(target)

	var nilExec *executorImpl
	s.Nil(nilExec.grant())
}

func (s *RuntimeTestSuite) TestExecRuleRefusesUngrantedModule() {
	ctx := s.T().Context()
	src := `namespace com/ex
policy pol {
  use { v4 } from @sentrie/uuid as uuid
  rule ok = { yield uuid.v4() != "" }
  export decision of ok
}`
	idx := s.mustBuildDeriveIndex(ctx, deriveTestProgram{name: "caps.sentrie", src: src})
	s.Require().NoError(idx.Validate(ctx))

	denied, err := NewExecutor(idx, WithCapabilities(&capabilities.Capabilities{Modules: []string{"@sentrie/hash"}}))
	s.Require().NoError(err)
	_, err = denied.ExecRule(ctx, "com/ex", "pol", "ok", nil)
	s.Require().Error(err)
	s.True(errors.Is(err, xerr.ErrNotGranted))

	granted, err := NewExecutor(idx, WithCapabilities(&capabilities.Capabilities{Modules: []string{"@sentrie/uuid"}}))
	s.Require().NoError(err)
	out, err := granted.ExecRule(ctx, "com/ex", "pol", "ok", nil)
	s.Require().NoError(err)
	s.Equal(trinary.True, out.Decision.State)
}

// A granted local module that requires an ungranted builtin module fails at
// load time through CheckModuleGrants, and, if that check is skipped, when the
// require runs, with ErrNotGranted surviving goja's error wrapping.
func (s *RuntimeTestSuite) TestLocalModuleRequireOfUngrantedModule() {
	ctx := s.T().Context()
	packRoot := s.T().TempDir()
	s.Require().NoError(os.WriteFile(filepath.Join(packRoot, "helper.ts"),
		[]byte("import { v4 } from \"@sentrie/uuid\";\nexport const id = () => v4();"), 0o644))
	src := `namespace com/ex
policy pol {
  use { id } from "./helper.ts" as helper
  rule ok = { yield helper.id() != "" }
  export decision of ok
}`
	idx := index.CreateIndex()
	s.Require().NoError(idx.SetPack(ctx, &pack.PackFile{Location: packRoot}))
	prog, err := parser.NewParserFromString(src, filepath.Join(packRoot, "policy.sentrie")).ParseProgram(ctx)
	s.Require().NoError(err)
	s.Require().NoError(idx.AddProgram(ctx, prog))
	s.Require().NoError(idx.Validate(ctx))

	grant := &capabilities.Capabilities{Modules: []string{}, LocalModules: true}
	s.Require().NoError(idx.CheckCapabilities(ctx, grant), "the index cannot see require() in TypeScript")

	exec, err := NewExecutor(idx, WithCapabilities(grant))
	s.Require().NoError(err)
	err = CheckModuleGrants(exec)
	s.Require().Error(err)
	s.True(errors.Is(err, xerr.ErrNotGranted))
	s.Contains(err.Error(), `module "@sentrie/uuid"`)

	_, err = exec.ExecRule(ctx, "com/ex", "pol", "ok", nil)
	s.Require().Error(err)
	s.True(errors.Is(err, xerr.ErrNotGranted), "%T: %v", err, err)

	open, err := NewExecutor(idx)
	s.Require().NoError(err)
	s.NoError(CheckModuleGrants(open))
}

// Under --dev-capabilities every rule a whole-policy run reports carries the
// mark on its root trace node: one that decides, one that fails and one whose
// decision is imported (#339).
func (s *RuntimeTestSuite) TestDevCapabilitiesMarkEveryReportedRule() {
	files := map[string]string{
		"policy.sentrie": `namespace com/ex
policy pol {
  rule passes = { yield true }
  rule fails = { yield 1 / 0 }
  rule imported = import decision ok from com/ex/other
  export decision of passes
  export decision of fails
  export decision of imported
}
policy other {
  rule ok = { yield true }
  export decision of ok
}
`,
	}
	for name, c := range map[string]struct {
		grant *capabilities.Capabilities
		mark  any
	}{
		"dev capabilities": {&capabilities.Capabilities{Unrestricted: true}, true},
		"a real grant":     {&capabilities.Capabilities{}, nil},
	} {
		s.Run(name, func() {
			exec := s.newTempPackExecutor(files, WithCapabilities(c.grant))
			outputs, err := exec.ExecPolicy(s.T().Context(), "com/ex", "pol", nil)
			s.Require().Error(err)
			s.Require().Len(outputs, 3)
			for _, out := range outputs {
				s.Equal(out.RuleName == "fails", out.Error != nil, out.RuleName)
				s.Require().NotNil(out.RuleNode, out.RuleName)
				s.Equal(c.mark, out.RuleNode.Meta["dev_capabilities"], out.RuleName)
			}
		})
	}
}

// A rule that fails before it begins evaluating, here because its module
// throws at load, still reports the mark under --dev-capabilities, on a root
// node that carries the error. Under a real grant it has no trace (#339).
func (s *RuntimeTestSuite) TestDevCapabilitiesMarkRulesThatFailBeforeEvaluating() {
	files := map[string]string{
		"boom.ts": `export const x = 1; throw new Error("boom");`,
		"policy.sentrie": `namespace com/ex
policy pol {
  use { x } from "./boom" as boom
  rule ok = { yield true }
  export decision of ok
}
`,
	}
	ctx := s.T().Context()
	for name, grant := range map[string]*capabilities.Capabilities{
		"dev capabilities": {Unrestricted: true},
		"a real grant":     {LocalModules: true},
	} {
		exec := s.newTempPackExecutor(files, WithCapabilities(grant))
		one, err := exec.ExecRule(ctx, "com/ex", "pol", "ok", nil)
		s.Require().ErrorContains(err, "boom", name)
		all, err := exec.ExecPolicy(ctx, "com/ex", "pol", nil)
		s.Require().ErrorContains(err, "boom", name)
		s.Require().Len(all, 1, name)

		for _, out := range []*ExecutorOutput{one, all[0]} {
			if !grant.Unrestricted {
				s.Nil(out.RuleNode, name)
				continue
			}
			s.Require().NotNil(out.RuleNode, name)
			s.Equal(true, out.RuleNode.Meta["dev_capabilities"], name)
			s.Contains(out.RuleNode.Err, "boom", name)
		}
	}
}

// With deterministic_js, Date.now inside module code reads the same pinned
// execution clock as @sentrie/time.now (milliseconds against seconds, so the
// check does not depend on the now() builtin's unit), and Math.random is
// reproducible per execution and function. @sentrie/js has no now since #207,
// so the clock is read from pack TypeScript.
func (s *RuntimeTestSuite) TestExecRuleDeterministicJavaScriptShims() {
	exec := s.newTempPackExecutor(map[string]string{
		"clock.ts": `export function nowSeconds(): number { return Math.floor(Date.now() / 1000); }`,
		"policy.sentrie": `namespace com/ex
policy pol {
  use { random } from @sentrie/js as js
  use { now } from @sentrie/time as clock
  use { nowSeconds } from "./clock" as local
  rule ok = { yield local.nowSeconds() == clock.now() and js.random() == js.random() }
  export decision of ok
}
`,
	}, WithCapabilities(&capabilities.Capabilities{Unrestricted: true, Deterministic: true}))
	out, err := exec.ExecRule(s.T().Context(), "com/ex", "pol", "ok", nil)
	s.Require().NoError(err)
	s.Equal(trinary.True, out.Decision.State)
}
