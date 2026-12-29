// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"fmt"
	"io"

	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/pack"
	"github.com/sentrie-sh/sentrie/runtime/js"
)

// printNondeterminismWarnings writes one "warning: <span>: <message>" line per
// use of a nondeterministic builtin or builtin-module export in the validated
// index. Warnings never fail validation.
func printNondeterminismWarnings(ctx context.Context, w io.Writer, idx *index.Index) error {
	warnings, err := idx.NondeterminismWarnings(ctx, js.IsNondeterministicExport)
	if err != nil {
		return err
	}
	for _, warning := range warnings {
		if _, err := fmt.Fprintf(w, "warning: %s\n", warning.String()); err != nil {
			return err
		}
	}
	return nil
}

// packPermission is one kind of `[permissions]` entry as the pack declares it.
type packPermission struct {
	name     string
	values   []string
	enforced bool // whether any module API consults the list
}

// packPermissions lists every permission kind, declared or not. It is the one
// place that says which kinds are enforced (#316).
func packPermissions(p *pack.PackFile) []packPermission {
	declared := &pack.Permissions{}
	if p != nil && p.Permissions != nil {
		declared = p.Permissions
	}
	return []packPermission{
		{name: "env", values: declared.Env, enforced: true},
		{name: "fs_read", values: declared.FSRead},
		{name: "net", values: declared.Net},
	}
}

// printUnenforcedPermissionWarnings writes one "warning: ..." line for each of
// the fs_read and net pack permissions that is declared with a
// non-empty list. No module API consults either list today, so declaring them
// suggests a sandbox that does not exist. Warnings never fail the command.
func printUnenforcedPermissionWarnings(w io.Writer, p *pack.PackFile) error {
	for _, perm := range packPermissions(p) {
		if perm.enforced || len(perm.values) == 0 {
			continue
		}
		if _, err := fmt.Fprintf(w, "warning: pack permission %q is declared but not enforced yet; it gates nothing in this release\n", perm.name); err != nil {
			return err
		}
	}
	return nil
}
