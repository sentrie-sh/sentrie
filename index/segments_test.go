// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"errors"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
	"github.com/sentrie-sh/sentrie/trinary"
	"github.com/sentrie-sh/sentrie/xerr"
)

func (suite *IndexTestSuite) setupSegmentsIndexFixture() {
	// Create namespace: com/example
	nsStmt := ast.NewNamespaceStatement(
		ast.NewFQN([]string{"com", "example"}, tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 1, Column: 0, Offset: 0}, To: tokens.Pos{Line: 1, Column: 0, Offset: 0}}),
		tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 1, Column: 0, Offset: 0}, To: tokens.Pos{Line: 1, Column: 0, Offset: 0}},
	)
	_, err := suite.idx.ensureNamespace(suite.T().Context(), nsStmt)
	suite.Require().NoError(err)

	// Create policy: com/example/auth
	policyStmt := ast.NewPolicyStatement(
		"auth",
		[]ast.Statement{
			ast.NewFactStatement(
				"user",
				ast.NewStringTypeRef(tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 3, Column: 10, Offset: 10}, To: tokens.Pos{Line: 3, Column: 10, Offset: 10}}),
				"user",
				nil,
				true, // optional
				tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 3, Column: 0, Offset: 0}, To: tokens.Pos{Line: 3, Column: 0, Offset: 0}},
			),
			ast.NewRuleStatement("allow", nil, ast.NewTrinaryLiteral(trinary.True, tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 4, Column: 15, Offset: 15}, To: tokens.Pos{Line: 4, Column: 15, Offset: 15}}), nil, tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 4, Column: 0, Offset: 0}, To: tokens.Pos{Line: 4, Column: 0, Offset: 0}}),
			ast.NewRuleStatement("deny", nil, ast.NewTrinaryLiteral(trinary.False, tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 5, Column: 15, Offset: 15}, To: tokens.Pos{Line: 5, Column: 15, Offset: 15}}), nil, tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 5, Column: 0, Offset: 0}, To: tokens.Pos{Line: 5, Column: 0, Offset: 0}}),
			ast.NewRuleExportStatement("allow", []*ast.AttachmentClause{}, tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 6, Column: 0, Offset: 0}, To: tokens.Pos{Line: 6, Column: 0, Offset: 0}}),
			ast.NewRuleExportStatement("deny", []*ast.AttachmentClause{}, tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 7, Column: 0, Offset: 0}, To: tokens.Pos{Line: 7, Column: 0, Offset: 0}}),
		},
		tokens.Range{File: "test.sentrie", From: tokens.Pos{Line: 2, Column: 0, Offset: 0}, To: tokens.Pos{Line: 2, Column: 0, Offset: 0}},
	)

	program := &ast.Program{
		Reference: "test.sentrie",
		Statements: []ast.Statement{
			nsStmt,
			policyStmt,
		},
	}

	err = suite.idx.AddProgram(suite.T().Context(), program)
	suite.Require().NoError(err)

	// Create nested namespace: com/example/sub
	subNsStmt := ast.NewNamespaceStatement(
		ast.NewFQN([]string{"com", "example", "sub"}, tokens.Range{File: "sub.sentrie", From: tokens.Pos{Line: 1, Column: 0, Offset: 0}, To: tokens.Pos{Line: 1, Column: 0, Offset: 0}}),
		tokens.Range{File: "sub.sentrie", From: tokens.Pos{Line: 1, Column: 0, Offset: 0}, To: tokens.Pos{Line: 1, Column: 0, Offset: 0}},
	)
	_, err = suite.idx.ensureNamespace(suite.T().Context(), subNsStmt)
	suite.Require().NoError(err)

	// Create policy in sub namespace: com/example/sub/admin
	subPolicyStmt := ast.NewPolicyStatement(
		"admin",
		[]ast.Statement{
			ast.NewFactStatement("role", ast.NewStringTypeRef(tokens.Range{File: "sub.sentrie", From: tokens.Pos{Line: 3, Column: 10, Offset: 10}, To: tokens.Pos{Line: 3, Column: 10, Offset: 10}}), "role", nil, true, tokens.Range{File: "sub.sentrie", From: tokens.Pos{Line: 3, Column: 0, Offset: 0}, To: tokens.Pos{Line: 3, Column: 0, Offset: 0}}),
			ast.NewRuleStatement("check", nil, ast.NewTrinaryLiteral(trinary.True, tokens.Range{File: "sub.sentrie", From: tokens.Pos{Line: 4, Column: 15, Offset: 15}, To: tokens.Pos{Line: 4, Column: 15, Offset: 15}}), nil, tokens.Range{File: "sub.sentrie", From: tokens.Pos{Line: 4, Column: 0, Offset: 0}, To: tokens.Pos{Line: 4, Column: 0, Offset: 0}}),
			ast.NewRuleExportStatement("check", []*ast.AttachmentClause{}, tokens.Range{File: "sub.sentrie", From: tokens.Pos{Line: 5, Column: 0, Offset: 0}, To: tokens.Pos{Line: 5, Column: 0, Offset: 0}}),
		},
		tokens.Range{File: "sub.sentrie", From: tokens.Pos{Line: 2, Column: 0, Offset: 0}, To: tokens.Pos{Line: 2, Column: 0, Offset: 0}},
	)

	subProgram := &ast.Program{
		Reference: "sub.sentrie",
		Statements: []ast.Statement{
			subNsStmt,
			subPolicyStmt,
		},
	}

	err = suite.idx.AddProgram(suite.T().Context(), subProgram)
	suite.Require().NoError(err)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithValidPath() {
	suite.Run("simple namespace and policy", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com/example/auth")

		suite.NoError(err)
		suite.Equal("com/example", ns)
		suite.Equal("auth", policy)
		suite.Equal("", rule)
	})

	suite.Run("namespace, policy, and rule", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com/example/auth/allow")

		suite.NoError(err)
		suite.Equal("com/example", ns)
		suite.Equal("auth", policy)
		suite.Equal("allow", rule)
	})
}

func (suite *IndexTestSuite) TestResolveSegmentsWithEmptyPath() {
	// Test with empty path - should return an error, not panic
	ns, policy, rule, err := suite.idx.ResolveSegments("")

	suite.Error(err)
	suite.True(errors.Is(err, xerr.NotFoundError{}))
	suite.Contains(err.Error(), "namespace")
	suite.Equal("", ns)
	suite.Equal("", policy)
	suite.Equal("", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithInvalidNamespace() {
	suite.Run("non-existent namespace", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("org/unknown/policy")

		suite.Error(err)
		suite.True(errors.Is(err, xerr.NotFoundError{}))
		suite.Contains(err.Error(), "namespace")
		suite.Equal("", ns)
		suite.Equal("", policy)
		suite.Equal("", rule)
	})

	suite.Run("partial namespace", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com/unknown/policy")

		suite.Error(err)
		suite.True(errors.Is(err, xerr.NotFoundError{}))
		suite.Contains(err.Error(), "namespace")
		suite.Equal("", ns)
		suite.Equal("", policy)
		suite.Equal("", rule)
	})

	suite.Run("single segment", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("unknown")

		suite.Error(err)
		suite.True(errors.Is(err, xerr.NotFoundError{}))
		suite.Contains(err.Error(), "namespace")
		suite.Equal("", ns)
		suite.Equal("", policy)
		suite.Equal("", rule)
	})
}

func (suite *IndexTestSuite) TestResolveSegmentsWithInvalidPolicy() {
	suite.Run("non-existent policy", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com/example/unknown")

		suite.Error(err)
		suite.True(errors.Is(err, xerr.NotFoundError{}))
		suite.Contains(err.Error(), "policy")
		suite.Equal("", ns)
		suite.Equal("", policy)
		suite.Equal("", rule)
	})

	suite.Run("policy in non-existent namespace", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("org/test/policy")

		suite.Error(err)
		suite.True(errors.Is(err, xerr.NotFoundError{}))
		suite.Contains(err.Error(), "policy")
		suite.Equal("", ns)
		suite.Equal("", policy)
		suite.Equal("", rule)
	})
}

func (suite *IndexTestSuite) TestResolveSegmentsWithEmptySegments() {
	suite.Run("path with empty segments", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com//example/auth")

		suite.NoError(err)
		suite.Equal("com/example", ns)
		suite.Equal("auth", policy)
		suite.Equal("", rule)
	})

	suite.Run("path starting with slash", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("/com/example/auth")

		suite.NoError(err)
		suite.Equal("com/example", ns)
		suite.Equal("auth", policy)
		suite.Equal("", rule)
	})

	suite.Run("path ending with slash", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com/example/auth/")

		suite.NoError(err)
		suite.Equal("com/example", ns)
		suite.Equal("auth", policy)
		suite.Equal("", rule)
	})

	suite.Run("path with multiple slashes", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com///example//auth")

		suite.NoError(err)
		suite.Equal("com/example", ns)
		suite.Equal("auth", policy)
		suite.Equal("", rule)
	})
}

func (suite *IndexTestSuite) TestResolveSegmentsWithOnlyNamespace() {
	// This should fail because we need at least a policy
	ns, policy, rule, err := suite.idx.ResolveSegments("com/example")

	suite.Error(err)
	suite.True(errors.Is(err, xerr.NotFoundError{}))
	suite.Contains(err.Error(), "policy")
	suite.Equal("", ns)
	suite.Equal("", policy)
	suite.Equal("", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithNamespaceAndPolicyOnly() {
	// This should succeed - we have namespace and policy, no rule needed
	ns, policy, rule, err := suite.idx.ResolveSegments("com/example/auth")

	suite.NoError(err)
	suite.Equal("com/example", ns)
	suite.Equal("auth", policy)
	suite.Equal("", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithLongPath() {
	// Segments after the rule are not ignored: the path names nothing.
	for _, path := range []string{"com/example/auth/allow/extra", "com/example/auth/allow/extra/segments"} {
		ns, policy, rule, err := suite.idx.ResolveSegments(path)

		suite.ErrorIs(err, xerr.NotFoundError{})
		suite.ErrorContains(err, "policy: "+path)
		suite.Empty(ns + policy + rule)
	}
}

// A namespace with the same path as a rule hides neither the rule nor what the
// namespace holds, in either load order (#346).
func (suite *IndexTestSuite) TestResolveSegmentsNamespaceAtARulePath() {
	outer := [2]string{"1.sentrie", "namespace a\npolicy b {\n  rule c = true\n  export decision of c\n}\n"}
	inner := [2]string{"2.sentrie", "namespace a/b/c\npolicy z {\n  rule r = false\n  export decision of r\n}\n"}
	for name, files := range map[string][][2]string{"outer first": {outer, inner}, "inner first": {inner, outer}} {
		suite.Run(name, func() {
			idx := suite.indexSources(files...)
			for path, want := range map[string][3]string{
				"a/b":       {"a", "b", ""},
				"a/b/c":     {"a", "b", "c"},
				"a/b/c/z":   {"a/b/c", "z", ""},
				"a/b/c/z/r": {"a/b/c", "z", "r"},
			} {
				ns, policy, rule, err := idx.ResolveSegments(path)
				suite.NoError(err, path)
				suite.Equal(want, [3]string{ns, policy, rule}, path)
			}
		})
	}
}

// ResolveSegments has one answer only because no pack can hold both a namespace
// and a policy named a/b.
func (suite *IndexTestSuite) TestNamespaceAndPolicyWithTheSamePathConflict() {
	policy := [2]string{"1.sentrie", "namespace a\npolicy b {\n  rule c = true\n  export decision of c\n}\n"}
	namespace := [2]string{"2.sentrie", "namespace a/b\npolicy c {\n  rule r = true\n  export decision of r\n}\n"}
	suite.ErrorContains(suite.buildSources(policy, namespace), "conflict")
	suite.ErrorContains(suite.buildSources(namespace, policy), "conflict")
}

// A one-segment namespace is enough to report the policy, not the namespace, as
// missing.
func (suite *IndexTestSuite) TestResolveSegmentsMissingPolicyInOneSegmentNamespace() {
	idx := suite.indexSources([2]string{"1.sentrie", "namespace a\n"})
	_, _, _, err := idx.ResolveSegments("a/nope")
	suite.ErrorContains(err, "policy: a/nope: not found")
}

func (suite *IndexTestSuite) TestResolveSegmentsWithSingleCharacterSegments() {
	// Create a namespace with single character segments
	singleCharNsStmt := ast.NewNamespaceStatement(
		ast.NewFQN([]string{"a", "b"}, tokens.Range{File: "single.sentrie", From: tokens.Pos{Line: 1, Column: 0, Offset: 0}, To: tokens.Pos{Line: 1, Column: 0, Offset: 0}}),
		tokens.Range{File: "single.sentrie", From: tokens.Pos{Line: 1, Column: 0, Offset: 0}, To: tokens.Pos{Line: 1, Column: 0, Offset: 0}},
	)
	_, err := suite.idx.ensureNamespace(suite.T().Context(), singleCharNsStmt)
	suite.Require().NoError(err)

	// Create policy in single char namespace
	singleCharPolicyStmt := ast.NewPolicyStatement(
		"c",
		[]ast.Statement{
			ast.NewFactStatement("d", ast.NewStringTypeRef(tokens.Range{File: "single.sentrie", From: tokens.Pos{Line: 3, Column: 10, Offset: 10}, To: tokens.Pos{Line: 3, Column: 10, Offset: 10}}), "d", nil, true, tokens.Range{File: "single.sentrie", From: tokens.Pos{Line: 3, Column: 0, Offset: 0}, To: tokens.Pos{Line: 3, Column: 0, Offset: 0}}),
			ast.NewRuleStatement("e", nil, ast.NewTrinaryLiteral(trinary.True, tokens.Range{File: "single.sentrie", From: tokens.Pos{Line: 4, Column: 15, Offset: 15}, To: tokens.Pos{Line: 4, Column: 15, Offset: 15}}), nil, tokens.Range{File: "single.sentrie", From: tokens.Pos{Line: 4, Column: 0, Offset: 0}, To: tokens.Pos{Line: 4, Column: 0, Offset: 0}}),
			ast.NewRuleExportStatement("e", []*ast.AttachmentClause{}, tokens.Range{File: "single.sentrie", From: tokens.Pos{Line: 5, Column: 0, Offset: 0}, To: tokens.Pos{Line: 5, Column: 0, Offset: 0}}),
		},
		tokens.Range{File: "single.sentrie", From: tokens.Pos{Line: 2, Column: 0, Offset: 0}, To: tokens.Pos{Line: 2, Column: 0, Offset: 0}},
	)

	singleCharProgram := &ast.Program{
		Reference: "single.sentrie",
		Statements: []ast.Statement{
			singleCharNsStmt,
			singleCharPolicyStmt,
		},
	}

	err = suite.idx.AddProgram(suite.T().Context(), singleCharProgram)
	suite.Require().NoError(err)

	// Test resolving single character segments
	ns, policy, rule, err := suite.idx.ResolveSegments("a/b/c/e")

	suite.NoError(err)
	suite.Equal("a/b", ns)
	suite.Equal("c", policy)
	suite.Equal("e", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithSpecialCharacters() {
	// Test with paths that might have special characters (though FQN doesn't support them)
	ns, policy, rule, err := suite.idx.ResolveSegments("com/example/auth/allow")

	suite.NoError(err)
	suite.Equal("com/example", ns)
	suite.Equal("auth", policy)
	suite.Equal("allow", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithWhitespace() {
	// Test with paths that have whitespace (should be treated as empty segments)
	ns, policy, rule, err := suite.idx.ResolveSegments(" com / example / auth ")

	suite.Error(err)
	suite.True(errors.Is(err, xerr.NotFoundError{}))
	suite.Contains(err.Error(), "namespace")
	suite.Equal("", ns)
	suite.Equal("", policy)
	suite.Equal("", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithNestedNamespaceResolution() {
	// Test that the method correctly resolves nested namespaces
	// com/example/sub should resolve to the nested namespace, not the parent

	// Test nested namespace and policy
	ns, policy, rule, err := suite.idx.ResolveSegments("com/example/sub/admin")
	suite.NoError(err)
	suite.Equal("com/example/sub", ns)
	suite.Equal("admin", policy)
	suite.Equal("", rule)

	// Test nested namespace, policy, and rule
	ns, policy, rule, err = suite.idx.ResolveSegments("com/example/sub/admin/check")
	suite.NoError(err)
	suite.Equal("com/example/sub", ns)
	suite.Equal("admin", policy)
	suite.Equal("check", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithPartialNamespaceMatch() {
	// Test that partial namespace matches don't work
	// com/example/sub/extra should not match com/example/sub
	ns, policy, rule, err := suite.idx.ResolveSegments("com/example/sub/extra/admin")

	suite.Error(err)
	suite.True(errors.Is(err, xerr.NotFoundError{}))
	suite.Contains(err.Error(), "policy") // The error is about policy not found, not namespace
	suite.Equal("", ns)
	suite.Equal("", policy)
	suite.Equal("", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithExactNamespaceMatch() {
	// Test that exact namespace matches work
	ns, policy, rule, err := suite.idx.ResolveSegments("com/example/auth")

	suite.NoError(err)
	suite.Equal("com/example", ns)
	suite.Equal("auth", policy)
	suite.Equal("", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithRuleInNestedNamespace() {
	// Test resolving a rule in a nested namespace

	// Test resolving a rule in the nested namespace
	ns, policy, rule, err := suite.idx.ResolveSegments("com/example/sub/admin/check")
	suite.NoError(err)
	suite.Equal("com/example/sub", ns)
	suite.Equal("admin", policy)
	suite.Equal("check", rule)
}

func (suite *IndexTestSuite) TestResolveSegmentsWithMultipleRules() {
	// Test resolving different rules in the same policy
	suite.Run("allow rule", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com/example/auth/allow")

		suite.NoError(err)
		suite.Equal("com/example", ns)
		suite.Equal("auth", policy)
		suite.Equal("allow", rule)
	})

	suite.Run("deny rule", func() {
		ns, policy, rule, err := suite.idx.ResolveSegments("com/example/auth/deny")

		suite.NoError(err)
		suite.Equal("com/example", ns)
		suite.Equal("auth", policy)
		suite.Equal("deny", rule)
	})
}
