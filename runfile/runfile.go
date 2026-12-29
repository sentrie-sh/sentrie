// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

// Package runfile reads sentrie.run.toml, the operator's description of how a
// deployment runs a pack (#339). The packfile (package pack) says what the pack
// contains and asks for. The runfile is only ever named explicitly: it is never
// picked up from the pack directory, where it would let the pack grant itself
// what it asks for.
//
// The file format is documented in FORMAT.md in this directory.
package runfile

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/sentrie-sh/sentrie/capabilities"
)

// Runfile is a parsed runfile.
type Runfile struct {
	// Capabilities is the operator's grant. Parse never leaves it nil: without
	// a `[capabilities]` table it grants nothing.
	Capabilities *capabilities.Capabilities `toml:"capabilities"`

	// Ports and Binds are the `[port.<name>]` and `[bind.<name>]` tables, by
	// name. They say how data from outside the pack reaches its declarations.
	Ports map[string]*Port `toml:"port"`
	Binds map[string]*Bind `toml:"bind"`
}

// Parse decodes and checks a runfile. An unknown or differently-cased table or
// key is an error, as are values the checks of a table reject. Syntax and type
// errors name the line and column where the decoder knows them.
func Parse(data []byte) (_ *Runfile, err error) {
	// go-toml panics on some mistyped values, such as a date for a list.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("a value has the wrong type: %v", r)
		}
	}()
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil {
		return nil, positioned(err)
	}
	r := &Runfile{}
	if err := toml.Unmarshal(data, r); err != nil {
		return nil, positioned(err)
	}
	// go-toml matches keys to struct fields case-insensitively, which is unsafe
	// for an allow-list: `builtins` and `Builtins` would both be read.
	if err := checkKeys(raw, reflect.TypeFor[Runfile](), ""); err != nil {
		return nil, err
	}
	if r.Capabilities == nil {
		r.Capabilities = &capabilities.Capabilities{}
	}
	if err := r.Capabilities.Validate(); err != nil {
		return nil, fmt.Errorf("[capabilities]: %w", err)
	}
	if err := r.checkPorts(); err != nil {
		return nil, err
	}
	return r, nil
}

// Load reads and parses the runfile at path. Every error names the path.
func Load(path string) (*Runfile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("runfile: %w", err)
	}
	r, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("runfile %s: %w", path, err)
	}
	return r, nil
}

// checkKeys fails on the first key in value, in sorted order, that is not
// exactly the toml name of a field of t, the type value was decoded into. Tables
// with names of the operator's choosing are maps, whose keys are all fine. at is
// the dotted path of the table, "" for the document.
func checkKeys(value any, t reflect.Type, at string) error {
	table, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	known := map[string]reflect.Type{}
	if t.Kind() == reflect.Struct {
		for i := range t.NumField() {
			if name := t.Field(i).Tag.Get("toml"); name != "-" {
				known[name] = t.Field(i).Type
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(table)) {
		inner := known[key]
		if t.Kind() == reflect.Map {
			inner = t.Elem()
		}
		if inner == nil {
			allowed := strings.Join(slices.Sorted(maps.Keys(known)), ", ")
			if at == "" {
				return fmt.Errorf("unknown table %q; allowed: %s", key, allowed)
			}
			return fmt.Errorf("[%s]: unknown key %q; allowed: %s", at, key, allowed)
		}
		path := key
		if at != "" {
			path = at + "." + key
		}
		if err := checkKeys(table[key], inner, path); err != nil {
			return err
		}
	}
	return nil
}

func positioned(err error) error {
	if decodeErr := (*toml.DecodeError)(nil); errors.As(err, &decodeErr) {
		line, column := decodeErr.Position()
		return fmt.Errorf("%d:%d: %w", line, column, err)
	}
	return err
}
