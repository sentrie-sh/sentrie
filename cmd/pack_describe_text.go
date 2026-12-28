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

// textReport builds a readable tree. Every line goes through printable: a pack
// under review must not drive the terminal or forge a line.
type textReport struct {
	out strings.Builder
}

func (t *textReport) line(indent int, format string, args ...any) {
	text := strings.Repeat("  ", indent) + fmt.Sprintf(format, args...)
	t.out.WriteString(printable(strings.TrimRight(text, " ")) + "\n")
}

// source prints one line of source as it is: a heredoc's tabs and trailing
// spaces are part of its value. Every other control character is escaped.
func (t *textReport) source(text string) {
	parts := strings.Split(text, "\t")
	for i, part := range parts {
		parts[i] = printable(part)
	}
	t.out.WriteString(strings.Join(parts, "\t") + "\n")
}

// rows prints a label beside the first value and aligns the rest under it.
func (t *textReport) rows(indent int, label string, values []string) {
	for _, v := range values {
		t.line(indent, "%-12s %s", label, v)
		label = ""
	}
}

func (t *textReport) optionalRow(indent int, label string, value *string) {
	if value != nil {
		t.rows(indent, label, []string{*value})
	}
}

func (t *textReport) writeTo(w io.Writer) error {
	_, err := io.WriteString(w, t.out.String())
	return err
}

func writePackText(w io.Writer, doc *packDescription) error {
	t := &textReport{}
	head := doc.Pack.Name
	if doc.Pack.Version != nil {
		head += " " + *doc.Pack.Version
	}
	if doc.Engine != nil {
		head += "   engine " + *doc.Engine
	}
	t.line(0, "%s", head)
	for _, f := range []struct {
		label string
		value *string
	}{
		{"description", doc.Pack.Description},
		{"license", doc.Pack.License},
		{"repository", doc.Pack.Repository},
	} {
		t.optionalRow(0, f.label, f.value)
	}
	var authors []string
	for _, name := range slices.Sorted(maps.Keys(doc.Pack.Authors)) {
		authors = append(authors, name+" <"+doc.Pack.Authors[name]+">")
	}
	t.rows(0, "authors", authors)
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
	t.rows(0, "permissions", perms)
	t.rows(0, "data", textOf(doc.Data, dataText))

	for _, ns := range doc.Namespaces {
		t.line(0, "")
		t.line(0, "%s", ns.Name)
		t.members(1, ns)
	}
	return t.writeTo(w)
}

// members prints what ns declares.
func (t *textReport) members(indent int, ns namespaceDescription) {
	for _, s := range ns.Shapes {
		t.line(indent, "%s", shapeText(s))
	}
	for _, d := range ns.Derives {
		t.line(indent, "%s", deriveText(d))
	}
	for _, p := range ns.Policies {
		head := "policy " + p.Name
		if p.Version != nil {
			head += " " + *p.Version
		}
		if p.Title != nil {
			head += " - " + *p.Title
		}
		t.line(indent, "%s", head)
		t.policy(indent+1, p)
	}
}

// policy prints everything about p but its name, version and title.
func (t *textReport) policy(indent int, p policyDescription) {
	if p.Description != nil && *p.Description != "" {
		t.rows(indent, "description", []string{*p.Description})
	}
	if len(p.Tags) > 0 {
		tags := textOf(p.Tags, func(t tagDescription) string { return t.Key + "=" + t.Value })
		t.rows(indent, "tags", []string{strings.Join(tags, ", ")})
	}
	t.rows(indent, "facts", textOf(p.Facts, factText))
	t.rows(indent, "data", textOf(p.Data, policyDataText))
	t.rows(indent, "uses", textOf(p.Uses, func(u useDescription) string {
		return fmt.Sprintf("%s as %s (%s)", u.Module, u.Alias, u.Kind)
	}))
	t.rows(indent, "shapes", textOf(p.Shapes, shapeText))
	t.rows(indent, "derives", textOf(p.Derives, deriveText))
	internal := slices.DeleteFunc(slices.Clone(p.Rules), func(r ruleDescription) bool { return r.Exported })
	t.rows(indent, "rules", textOf(internal, ruleText))
	t.rows(indent, "imports", textOf(p.Imports, func(i importDescription) string {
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
	t.rows(indent, "exports", textOf(p.Exports, func(e exportDescription) string {
		out := e.Rule + typeSuffix(types[e.Rule])
		if len(e.Attachments) > 0 {
			out += " attach " + strings.Join(e.Attachments, ", ")
		}
		return out
	}))
}

// writeItemText prints doc, then the item's declaration as `sentrie fmt`
// prints it.
func writeItemText(w io.Writer, doc *itemDescription) error {
	t := &textReport{}
	pack := doc.Pack.Name
	if doc.Pack.Version != nil {
		pack += " " + *doc.Pack.Version
	}
	at := func(l sourceLocation) string { return fmt.Sprintf("%s:%d:%d", l.File, l.Line, l.Column) }
	usedBy := func() {
		t.rows(0, "used by", textOf(doc.ReferencedBy, func(r itemReference) string {
			return fmt.Sprintf("%s %s (%s)", r.Kind, r.FQN, at(r.Location))
		}))
	}
	head := func(exported bool, location sourceLocation) {
		t.line(0, "%s %s%s", doc.Kind, doc.FQN, exportedSuffix(exported))
		t.rows(0, "pack", []string{pack})
		t.rows(0, "location", []string{at(location)})
	}
	switch item := doc.Item.(type) {
	case namespaceDescription:
		head(false, item.Location)
		t.rows(0, "files", item.Files)
		t.rows(0, "namespaces", doc.Children)
		usedBy()
		t.line(0, "")
		t.members(0, item)
	case policyDescription:
		head(false, item.Location)
		t.optionalRow(0, "title", item.Title)
		t.optionalRow(0, "version", item.Version)
		t.policy(0, item)
	case ruleDescription:
		head(item.Exported, item.Location)
		t.optionalRow(0, "type", item.Type)
		t.rows(0, "attachments", doc.Attachments)
		t.rows(0, "reads", slices.Concat(
			textOf(doc.Reads.Facts, func(f factDescription) string { return "fact " + factText(f) }),
			textOf(doc.Reads.Data, func(d policyDataDescription) string { return "data " + policyDataText(d) }),
			textOf(doc.Reads.Rules, func(r ruleDescription) string { return "rule " + ruleText(r) }),
		))
	case shapeDescription:
		head(item.Exported, item.Location)
		t.optionalRow(0, "alias of", item.AliasOf)
		if item.shapeBody != nil {
			t.optionalRow(0, "with", item.With)
			fields := textOf(item.Fields, func(f fieldDescription) string {
				out := optionalName(f.Name, f.Required) + ": " + f.Type
				if f.DeclaredIn != nil {
					out += " (from " + *f.DeclaredIn + ")"
				}
				return out
			})
			if item.Open {
				fields = append(fields, "...")
			}
			t.rows(0, "fields", fields)
		}
	case deriveDescription:
		head(item.Exported, item.Location)
		t.rows(0, "parameters", textOf(item.Parameters, parameterText))
		t.optionalRow(0, "returns", item.Returns)
	default:
		return fmt.Errorf("cannot print a %s as text", doc.Kind)
	}
	if doc.declaration != nil {
		usedBy()
		source, err := doc.declaration()
		if err != nil {
			return err
		}
		t.line(0, "")
		for text := range strings.SplitSeq(source, "\n") {
			t.source(text)
		}
	}
	return t.writeTo(w)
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
	params := textOf(d.Parameters, parameterText)
	return "derive " + d.Name + "(" + strings.Join(params, ", ") + ")" + typeSuffix(d.Returns) + exportedSuffix(d.Exported)
}

func parameterText(p parameterDescription) string {
	return optionalName(p.Name, p.Required) + typeSuffix(p.Type)
}

func policyDataText(d policyDataDescription) string {
	out := d.Name + typeSuffix(d.Type)
	if d.Alias != nil {
		out += aliasSuffix(d.Name, *d.Alias)
	}
	return out
}

func ruleText(r ruleDescription) string { return r.Name + typeSuffix(r.Type) }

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
