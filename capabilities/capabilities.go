// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

// Package capabilities is the operator's grant: which builtins, which
// `@sentrie/*` modules and which environment variables a policy pack may use,
// and whether it may load its own TypeScript.
//
// A pack's `[permissions]` table (package pack) is the pack's request; the
// `[capabilities]` table of the runfile (package runfile) is the operator's
// grant. The zero Capabilities grants nothing. A nil *Capabilities means that
// no grant applies, so nothing is checked: it is for callers that only inspect
// a pack, and the commands that evaluate one never pass it. Every method is
// safe on a nil receiver.
package capabilities

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sentrie-sh/sentrie/constants"
)

// Capabilities is an operator's grant. A key left out of the runfile leaves its
// field at the zero value, which grants nothing of that kind.
type Capabilities struct {
	// Builtins lists the native builtins a pack may call, by name ("count",
	// "now").
	Builtins []string `toml:"builtins"`

	// Modules lists the builtin modules a pack may use, by full specifier
	// ("@sentrie/hash"). It applies to `use ... from @sentrie/...` and to
	// require() inside TypeScript.
	Modules []string `toml:"modules"`

	// LocalModules reports whether a pack may load its own TypeScript or
	// JavaScript files (`use ... from "./x"`, `@local/...`, relative require).
	LocalModules bool `toml:"local_modules"`

	// Env lists the environment variables pack code may read. A variable must
	// also be in the pack's own `[permissions] env` list.
	Env []string `toml:"env"`

	// Deterministic replaces Date.now, zero-argument Date construction and
	// Math.random in every JavaScript runtime with versions seeded from the
	// execution, so module code cannot read the wall clock or an unseeded
	// random source through them.
	Deterministic bool `toml:"deterministic_js"`

	// Unrestricted grants everything, whatever the lists say. Only
	// --dev-capabilities sets it; a runfile cannot. The executor marks the
	// trace of every decision made under it.
	Unrestricted bool `toml:"-"`
}

var modulePrefix = "@" + constants.APPNAME + "/"

// Validate rejects empty names and module entries without the "@sentrie/"
// prefix. Names are not checked against the builtins and modules this build
// ships, so a grant written for a newer build still loads: a name this build
// does not know grants nothing.
func (c *Capabilities) Validate() error {
	if c == nil {
		return nil
	}
	isEmpty := func(name string) bool { return strings.TrimSpace(name) == "" }
	if slices.ContainsFunc(c.Builtins, isEmpty) {
		return errors.New("builtins: empty name")
	}
	if slices.ContainsFunc(c.Env, isEmpty) {
		return errors.New("env: empty name")
	}
	for _, key := range c.Modules {
		if !strings.HasPrefix(key, modulePrefix) || len(key) == len(modulePrefix) {
			return fmt.Errorf("modules: %q must be a full specifier such as %q", key, modulePrefix+"hash")
		}
	}
	return nil
}

func (c *Capabilities) grantsAll() bool { return c == nil || c.Unrestricted }

// AllowsBuiltin reports whether the grant lets a pack call the builtin name.
func (c *Capabilities) AllowsBuiltin(name string) bool {
	return c.grantsAll() || slices.Contains(c.Builtins, name)
}

// AllowsModule reports whether the grant lets a pack load the builtin module
// key ("@sentrie/hash").
func (c *Capabilities) AllowsModule(key string) bool {
	return c.grantsAll() || slices.Contains(c.Modules, key)
}

// AllowsLocalModules reports whether the grant lets a pack load its own
// TypeScript or JavaScript files.
func (c *Capabilities) AllowsLocalModules() bool {
	return c.grantsAll() || c.LocalModules
}

// AllowsEnv reports whether the grant lets pack code read the environment
// variable name.
func (c *Capabilities) AllowsEnv(name string) bool {
	return c.grantsAll() || slices.Contains(c.Env, name)
}

// DeterministicJS reports whether the deterministic JavaScript shims are on.
func (c *Capabilities) DeterministicJS() bool {
	return c != nil && c.Deterministic
}
