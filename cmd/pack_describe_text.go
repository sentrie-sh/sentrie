// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// writePackText prints doc as a readable tree. Every line goes through
// printable: a pack under review must not drive the terminal or forge a line.
func writePackText(w io.Writer, doc *packDescription) error {
	b := &strings.Builder{}
	line := func(indent int, format string, args ...any) {
		text := strings.Repeat("  ", indent) + fmt.Sprintf(format, args...)
		b.WriteString(printable(strings.TrimRight(text, " ")) + "\n")
	}
	// rows prints a label beside the first value and aligns the rest under it.
	rows := func(indent int, label string, values []string) {
		for _, v := range values {
			line(indent, "%-12s %s", label, v)
			label = ""
		}
	}

	head := doc.Pack.Name
	if doc.Pack.Version != nil {
		head += " " + *doc.Pack.Version
	}
	if doc.Engine != nil {
		head += "   engine " + *doc.Engine
	}
	line(0, "%s", head)
	for _, f := range []struct {
		label string
		value *string
	}{
		{"description", doc.Pack.Description},
		{"license", doc.Pack.License},
		{"repository", doc.Pack.Repository},
	} {
		if f.value != nil {
			rows(0, f.label, []string{*f.value})
		}
	}
	var authors []string
	for _, name := range slices.Sorted(maps.Keys(doc.Pack.Authors)) {
		authors = append(authors, name+" <"+doc.Pack.Authors[name]+">")
	}
	rows(0, "authors", authors)
	var perms []string
	for _, name := range []string{"env", "fs_read", "net"} {
		if p := doc.Permissions[name]; len(p.Declared) > 0 {
			state := "declared, not enforced"
			if p.Enforced {
				state = "enforced"
			}
			perms = append(perms, fmt.Sprintf("%s: %s (%s)", name, strings.Join(p.Declared, ", "), state))
		}
	}
	rows(0, "permissions", perms)
	rows(0, "data", textOf(doc.Data, dataText))

	for _, ns := range doc.Namespaces {
		line(0, "")
		line(0, "%s", ns.Name)
		for _, s := range ns.Shapes {
			line(1, "%s", shapeText(s))
		}
		for _, d := range ns.Derives {
			line(1, "%s", deriveText(d))
		}
		for _, p := range ns.Policies {
			head := "policy " + p.Name
			if p.Version != nil {
				head += " " + *p.Version
			}
			if p.Title != nil {
				head += " - " + *p.Title
			}
			line(1, "%s", head)
			if p.Description != nil && *p.Description != "" {
				rows(2, "description", []string{*p.Description})
			}
			if len(p.Tags) > 0 {
				tags := textOf(p.Tags, func(t tagDescription) string { return t.Key + "=" + t.Value })
				rows(2, "tags", []string{strings.Join(tags, ", ")})
			}
			rows(2, "facts", textOf(p.Facts, factText))
			rows(2, "data", textOf(p.Data, func(d policyDataDescription) string {
				out := d.Name + typeSuffix(d.Type)
				if d.Alias != nil {
					out += aliasSuffix(d.Name, *d.Alias)
				}
				return out
			}))
			rows(2, "uses", textOf(p.Uses, func(u useDescription) string {
				return fmt.Sprintf("%s as %s (%s)", u.Module, u.Alias, u.Kind)
			}))
			rows(2, "shapes", textOf(p.Shapes, shapeText))
			rows(2, "derives", textOf(p.Derives, deriveText))
			internal := slices.DeleteFunc(slices.Clone(p.Rules), func(r ruleDescription) bool { return r.Exported })
			rows(2, "rules", textOf(internal, func(r ruleDescription) string { return r.Name + typeSuffix(r.Type) }))
			rows(2, "imports", textOf(p.Imports, func(i importDescription) string {
				out := i.Rule + " from " + i.Target
				if len(i.With) > 0 {
					out += " with " + strings.Join(i.With, ", ")
				}
				return out
			}))
			types := map[string]*string{}
			for _, r := range p.Rules {
				types[r.Name] = r.Type
			}
			rows(2, "exports", textOf(p.Exports, func(e exportDescription) string {
				out := e.Rule + typeSuffix(types[e.Rule])
				if len(e.Attachments) > 0 {
					out += " attach " + strings.Join(e.Attachments, ", ")
				}
				return out
			}))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func textOf[T any](items []T, text func(T) string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, text(item))
	}
	return out
}

func dataText(d packDataDescription) string {
	out := d.Name
	if d.FQN != nil {
		out = *d.FQN
	}
	out += typeSuffix(d.Type)
	var notes []string
	if d.Default != nil {
		notes = append(notes, "default "+*d.Default)
	}
	if d.MaxAge != nil {
		notes = append(notes, "max age "+*d.MaxAge)
	}
	if len(notes) > 0 {
		out += " (" + strings.Join(notes, ", ") + ")"
	}
	return out
}

func shapeText(s shapeDescription) string {
	out := "shape " + s.Name
	if s.AliasOf != nil {
		return out + " " + *s.AliasOf + exportedSuffix(s.Exported)
	}
	if s.With != nil {
		out += " with " + *s.With
	}
	fields := textOf(s.Fields, func(f fieldDescription) string { return optionalName(f.Name, f.Required) + ": " + f.Type })
	if s.Open {
		fields = append(fields, "...")
	}
	if len(fields) == 0 {
		return out + " {}" + exportedSuffix(s.Exported)
	}
	return out + " { " + strings.Join(fields, ", ") + " }" + exportedSuffix(s.Exported)
}

func deriveText(d deriveDescription) string {
	params := textOf(d.Parameters, func(p parameterDescription) string {
		return optionalName(p.Name, p.Required) + typeSuffix(p.Type)
	})
	return "derive " + d.Name + "(" + strings.Join(params, ", ") + ")" + typeSuffix(d.Returns) + exportedSuffix(d.Exported)
}

func factText(f factDescription) string {
	state := "optional"
	switch {
	case f.Required:
		state = "required"
	case f.HasDefault:
		state = "optional, has default"
	}
	return fmt.Sprintf("%s%s%s (%s)", f.Name, typeSuffix(f.Type), aliasSuffix(f.Name, f.Alias), state)
}

func optionalName(name string, required bool) string {
	if required {
		return name
	}
	return name + "?"
}

func typeSuffix(t *string) string {
	if t == nil {
		return ""
	}
	return ": " + *t
}

func aliasSuffix(name, alias string) string {
	if alias == name {
		return ""
	}
	return " as " + alias
}

func exportedSuffix(exported bool) string {
	if exported {
		return " (exported)"
	}
	return ""
}

// printable keeps s on one line and escapes control and other non-printing
// characters, terminal escape sequences and bidirectional overrides included.
// It leaves a backslash alone, so a pack can write text that looks escaped;
// that is harmless, and escaping it would garble regex constraints.
func printable(s string) string {
	b := &strings.Builder{}
	for _, r := range s {
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteString(strings.Trim(strconv.QuoteRuneToASCII(r), "'"))
	}
	return b.String()
}
