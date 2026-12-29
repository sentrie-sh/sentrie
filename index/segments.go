// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"slices"
	"strings"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/xerr"
)

// ResolveSegments splits a decision path into namespace, policy and rule by
// position: the path names a policy (namespace/policy, with an empty rule) or
// a rule in one (namespace/policy/rule). At most one reading can match,
// because the index rejects a namespace and a policy with the same path.
// Empty segments are ignored. The rule itself is not checked.
func (idx *Index) ResolveSegments(path string) (ns, policy, rule string, err error) {
	parts := slices.DeleteFunc(strings.Split(path, ast.FQNSeparator), func(s string) bool { return s == "" })
	join := func(parts []string) string { return strings.Join(parts, ast.FQNSeparator) }
	n := len(parts)

	if n >= 2 {
		ns, policy := join(parts[:n-1]), parts[n-1]
		if _, err := idx.ResolvePolicy(ns, policy); err == nil {
			return ns, policy, "", nil
		}
	}
	if n >= 3 {
		ns, policy := join(parts[:n-2]), parts[n-2]
		if _, err := idx.ResolvePolicy(ns, policy); err == nil {
			return ns, policy, parts[n-1], nil
		}
	}

	for i := range parts {
		if _, err := idx.ResolveNamespace(join(parts[:i+1])); err == nil {
			return "", "", "", xerr.ErrPolicyNotFound(path)
		}
	}
	return "", "", "", xerr.ErrNamespaceNotFound(path)
}
