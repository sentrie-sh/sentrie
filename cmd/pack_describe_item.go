// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/format"
	"github.com/sentrie-sh/sentrie/index"
)

// itemKinds are the kinds of item `sentrie pack describe <fqn>` reports.
//
//nolint:gochecknoglobals
var itemKinds = []string{"namespace", "policy", "rule", "shape", "derive"}

// itemDescription is the document for one item. Item is the entry
// packDescription holds for it, built by the same describer.
type itemDescription struct {
	DescribeVersion int      `json:"describe_version"`
	Pack            itemPack `json:"pack"`
	Kind            string   `json:"kind"`
	FQN             string   `json:"fqn"`
	Item            any      `json:"item"`
	Children        []string `json:"children"`    // nil unless the item is a namespace
	Attachments     []string `json:"attachments"` // nil unless the item is a rule

	// declaration prints the item's source as `sentrie fmt` does, for the text
	// format. It is nil for a namespace, which has no body.
	declaration func() (string, error)
}

type itemPack struct {
	Name    string  `json:"name"`
	Version *string `json:"version"`
}

// itemMatch is one item a path names.
type itemMatch struct {
	kind   string
	parent string // what holds the item, or "" for a namespace
	stmt   ast.Statement
	fill   func(*itemDescription)
}

func (m itemMatch) String() string {
	if m.parent == "" {
		return m.kind
	}
	return m.kind + " (in " + m.parent + ")"
}

// describeItem builds the document for the item fqn names in idx, which must
// have passed Validate. kind chooses between items that share the path; it may
// be empty.
func describeItem(idx *index.Index, fqn, kind string) (*itemDescription, error) {
	segments := strings.Split(fqn, "/")
	if slices.Contains(segments, "") {
		return nil, fmt.Errorf("%q is not an FQN: write the names with one / between them, as in namespace/policy/rule", fqn)
	}
	d := &describer{idx: idx}
	matches := d.find(segments)
	if len(matches) == 0 {
		return nil, d.notFound(segments)
	}
	if kind != "" {
		all := matches
		matches = slices.DeleteFunc(slices.Clone(all), func(m itemMatch) bool { return m.kind != kind })
		if len(matches) == 0 {
			return nil, fmt.Errorf("%s names no %s; it names: %s", fqn, kind, joinMatches(all))
		}
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("%s is ambiguous: %s. Pass --kind", fqn, joinMatches(matches))
	}

	m := matches[0]
	p := idx.Pack.Pack
	doc := &itemDescription{DescribeVersion: describeVersion, Pack: itemPack{Name: p.Name}, Kind: m.kind, FQN: fqn}
	if p.Version != nil {
		doc.Pack.Version = new(p.Version.String())
	}
	m.fill(doc)
	if m.kind != "namespace" {
		doc.declaration = func() (string, error) { return declaration(m.stmt) }
	}
	return doc, d.err
}

func joinMatches(matches []itemMatch) string {
	return strings.Join(textOf(matches, itemMatch.String), ", ")
}

// find reads segments by position: the whole path as a namespace, the last
// segment as a member of a namespace, and the last as a member of a policy.
func (d *describer) find(segments []string) []itemMatch {
	var out []itemMatch
	n := len(segments)
	if ns, ok := d.idx.Namespaces[strings.Join(segments, "/")]; ok {
		out = append(out, itemMatch{kind: "namespace", stmt: ns.Statement, fill: func(doc *itemDescription) {
			doc.Item, doc.Children = d.namespace(ns), d.children(ns)
		}})
	}
	if n < 2 {
		return out
	}
	name := segments[n-1]
	if ns, ok := d.idx.Namespaces[strings.Join(segments[:n-1], "/")]; ok {
		parent := "namespace " + ns.FQN.String()
		if p, ok := ns.Policies[name]; ok {
			out = append(out, itemMatch{kind: "policy", parent: parent, stmt: p.Statement, fill: func(doc *itemDescription) {
				doc.Item = d.policy(p)
			}})
		}
		out = append(out, d.findShared(parent, name, ns.Shapes, ns.Derives, ns.ShapeExports, ns.DeriveExports)...)
	}
	if n < 3 {
		return out
	}
	if ns, ok := d.idx.Namespaces[strings.Join(segments[:n-2], "/")]; ok {
		if p, ok := ns.Policies[segments[n-2]]; ok {
			parent := "policy " + p.FQN.String()
			if r, ok := p.Rules[name]; ok {
				out = append(out, itemMatch{kind: "rule", parent: parent, stmt: r.Node, fill: func(doc *itemDescription) {
					doc.Item, doc.Attachments = d.rule(p, r), []string{}
					for _, e := range d.exports(p) {
						if e.Rule == r.Name {
							doc.Attachments = e.Attachments
						}
					}
				}})
			}
			out = append(out, d.findShared(parent, name, p.Shapes, p.Derives, nil, nil)...)
		}
	}
	return out
}

// findShared finds the kinds a namespace and a policy both hold.
func (d *describer) findShared(parent, name string, shapes map[string]*index.Shape, derives map[string]*index.Derive,
	shapeExports map[string]*index.ExportedShape, deriveExports map[string]*index.ExportedDerive,
) []itemMatch {
	var out []itemMatch
	if s, ok := shapes[name]; ok {
		out = append(out, itemMatch{kind: "shape", parent: parent, stmt: s.Statement, fill: func(doc *itemDescription) {
			doc.Item = d.shape(s, shapeExports)
		}})
	}
	if dv, ok := derives[name]; ok {
		out = append(out, itemMatch{kind: "derive", parent: parent, stmt: dv.Statement, fill: func(doc *itemDescription) {
			doc.Item = d.derive(dv, deriveExports)
		}})
	}
	return out
}

// children lists the namespaces directly below ns: those no other namespace of
// the pack stands between.
func (d *describer) children(ns *index.Namespace) []string {
	out := []string{}
	for _, name := range d.namespacesBelow(ns.FQN.String()) {
		if len(out) == 0 || !strings.HasPrefix(name, out[len(out)-1]+"/") {
			out = append(out, name)
		}
	}
	return out
}

// namespacesBelow lists every namespace under the path fqn, each one after the
// namespaces that enclose it.
func (d *describer) namespacesBelow(fqn string) []string {
	var out []string
	for _, ns := range d.idx.Namespaces {
		if strings.HasPrefix(ns.FQN.String(), fqn+"/") {
			out = append(out, ns.FQN.String())
		}
	}
	slices.Sort(out) // a slash sorts before every character a name may hold
	return out
}

// notFound says how far segments resolve, what is missing after that, and what
// is there instead.
func (d *describer) notFound(segments []string) error {
	for n := len(segments) - 1; n > 0; n-- {
		path, missing := strings.Join(segments[:n], "/"), segments[n]
		matches := d.find(segments[:n])
		if len(matches) == 0 {
			continue
		}
		// Only a namespace or a policy holds members, and no path names both.
		for _, m := range matches {
			switch m.kind {
			case "namespace":
				ns := d.idx.Namespaces[path]
				return fmt.Errorf("namespace %s has no policy, shape, derive or child namespace named %q; %s", path, missing,
					memberList([]memberGroup{
						{"policies", names(ns.Policies)}, {"shapes", names(ns.Shapes)}, {"derives", names(ns.Derives)},
						{"child namespaces", d.children(ns)},
					}))
			case "policy":
				p := d.idx.Namespaces[strings.Join(segments[:n-1], "/")].Policies[segments[n-1]]
				return fmt.Errorf("policy %s has no rule, shape or derive named %q; %s", path, missing,
					memberList([]memberGroup{
						{"rules", names(p.Rules)}, {"shapes", names(p.Shapes)}, {"derives", names(p.Derives)},
					}))
			}
		}
		return fmt.Errorf("%s names a %s, which holds no other item, so %s names nothing",
			path, joinMatches(matches), strings.Join(segments, "/"))
	}
	return fmt.Errorf("no namespace of the pack is, or encloses, %s; %s", strings.Join(segments, "/"), memberList([]memberGroup{{"namespaces", names(d.idx.Namespaces)}}))
}

type memberGroup struct {
	label string
	names []string
}

func memberList(groups []memberGroup) string {
	const head = "it has:"
	out := head
	for _, g := range groups {
		if len(g.names) > 0 {
			out += "\n  " + g.label + ": " + strings.Join(g.names, ", ")
		}
	}
	if out == head {
		return "it is empty"
	}
	return out
}

func names[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for name := range m {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func declaration(stmt ast.Statement) (string, error) {
	src, err := os.ReadFile(stmt.Span().File)
	if err != nil {
		return "", err
	}
	return format.Statement(stmt, src)
}

// describeTarget returns the FQN given to `sentrie pack describe`, or "" for
// the whole pack. It runs before the flags are bound, so that a flag that
// swallowed the FQN is reported as that. cling hands the action its positionals
// followed by every flag as --name=value.
func describeTarget(args []string) (string, error) {
	var words []string
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--"+skipEngineCheckFlagName+"="); ok && v != "" && v != "true" && v != "false" {
			return "", fmt.Errorf("--%s takes no value (got %q); put it after the FQN, as in sentrie pack describe a/b --%[1]s", skipEngineCheckFlagName, v)
		}
		if a == "--kind=" {
			return "", errors.New("--kind needs a value: " + strings.Join(itemKinds, ", "))
		}
		if strings.HasPrefix(a, "--") {
			continue
		}
		if strings.HasPrefix(a, "-") {
			return "", fmt.Errorf("pack describe: unknown flag %q: flags take two dashes, as in --pack-location", a)
		}
		words = append(words, a)
	}
	switch len(words) {
	case 0:
		return "", nil
	case 1:
		if words[0] == "" {
			return "", errors.New("pack describe got an empty FQN; leave it out to describe the whole pack")
		}
		return words[0], nil
	}
	return "", fmt.Errorf("pack describe takes one FQN, got extra arguments: %s", strings.Join(words[1:], " "))
}
