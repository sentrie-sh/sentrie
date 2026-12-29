// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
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
	DescribeVersion int             `json:"describe_version"`
	Pack            itemPack        `json:"pack"`
	Kind            string          `json:"kind"`
	FQN             string          `json:"fqn"`
	Item            any             `json:"item"`
	Children        []string        `json:"children"`    // nil unless the item is a namespace
	Attachments     []string        `json:"attachments"` // nil unless the item is a rule
	Reads           *ruleReads      `json:"reads"`       // nil unless the item is a rule
	ReferencedBy    []itemReference `json:"referenced_by"`

	// declaration prints the item's source as `sentrie fmt` does, for the text
	// format. It is nil for a namespace, which has no body.
	declaration func() (string, error)
}

// ruleReads is what a rule reads from its own policy. The entries are those the
// policy holds for them.
type ruleReads struct {
	Facts []factDescription       `json:"facts"`
	Data  []policyDataDescription `json:"data"`
	Rules []ruleDescription       `json:"rules"`
}

// itemReference is one place that references an item, attributed to the item it
// is written in. A policy's facts, lets and data are not items of their own, so
// their references count as the policy's.
type itemReference struct {
	Kind     string         `json:"kind"`
	FQN      string         `json:"fqn"`
	Location sourceLocation `json:"location"`
}

type itemPack struct {
	Name    string  `json:"name"`
	Version *string `json:"version"`
}

// itemMatch is one item a path names.
type itemMatch struct {
	kind   string
	parent string // what holds the item, or "" for a namespace
	decl   any    // the item in the index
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
func describeItem(ctx context.Context, idx *index.Index, fqn, kind string) (*itemDescription, error) {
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
			return nil, fmt.Errorf("%q names no %s; it names: %s", fqn, kind, joinMatches(all))
		}
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("%q is ambiguous: %s. Pass --kind", fqn, joinMatches(matches))
	}

	m := matches[0]
	p := idx.Pack.Pack
	doc := &itemDescription{DescribeVersion: describeVersion, Pack: itemPack{Name: p.Name}, Kind: m.kind, FQN: fqn}
	if p.Version != nil {
		doc.Pack.Version = new(p.Version.String())
	}
	refs, err := idx.References(ctx)
	if err != nil {
		return nil, err
	}
	m.fill(doc)
	if r, ok := m.decl.(*index.Rule); ok {
		doc.Reads = d.reads(refs, r)
	}
	doc.ReferencedBy = d.referencedBy(refs, m.decl)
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
		out = append(out, itemMatch{kind: "namespace", decl: ns, stmt: ns.Statement, fill: func(doc *itemDescription) {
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
			out = append(out, itemMatch{kind: "policy", parent: parent, decl: p, stmt: p.Statement, fill: func(doc *itemDescription) {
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
				out = append(out, itemMatch{kind: "rule", parent: parent, decl: r, stmt: r.Node, fill: func(doc *itemDescription) {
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
		out = append(out, itemMatch{kind: "shape", parent: parent, decl: s, stmt: s.Statement, fill: func(doc *itemDescription) {
			doc.Item = d.shape(s, shapeExports)
		}})
	}
	if dv, ok := derives[name]; ok {
		out = append(out, itemMatch{kind: "derive", parent: parent, decl: dv, stmt: dv.Statement, fill: func(doc *itemDescription) {
			doc.Item = d.derive(dv, deriveExports)
		}})
	}
	return out
}

// children lists the namespaces directly below ns: those no other namespace of
// the pack stands between.
func (d *describer) children(ns *index.Namespace) []string {
	out := []string{}
	// Sorted, a namespace comes right before those below it: a slash sorts
	// before every character a name may hold.
	for _, name := range slices.Sorted(maps.Keys(d.idx.Namespaces)) {
		if strings.HasPrefix(name, ns.FQN.String()+"/") && (len(out) == 0 || !strings.HasPrefix(name, out[len(out)-1]+"/")) {
			out = append(out, name)
		}
	}
	return out
}

// reads collects what r reads, directly or through the policy's lets.
func (d *describer) reads(refs []index.Reference, r *index.Rule) *ruleReads {
	facts, data, rules := map[string]*ast.FactStatement{}, map[string]*ast.DataStatement{}, map[string]*index.Rule{}
	seen := map[*ast.VarDeclaration]bool{}
	var from func(any)
	from = func(decl any) {
		for _, ref := range refs {
			if ref.From != decl {
				continue
			}
			switch to := ref.To.(type) {
			case *ast.FactStatement:
				facts[to.Alias] = to
			case *ast.DataStatement:
				data[to.Alias] = to
			case *index.Rule:
				if to.Policy == r.Policy { // an import may name another policy's
					rules[to.Name] = to
				}
			case *ast.VarDeclaration:
				if !seen[to] {
					seen[to] = true
					from(to)
				}
			}
		}
	}
	from(r)
	return &ruleReads{Facts: d.facts(facts), Data: d.data(data), Rules: d.rules(r.Policy, rules)}
}

// referencedBy lists the places that reference item. For a namespace or a
// policy, those are the references from outside it to something it holds.
func (d *describer) referencedBy(refs []index.Reference, item any) []itemReference {
	out := []itemReference{}
	for _, ref := range refs {
		fromNS, fromPolicy := holders(ref.From, ref.Policy)
		toNS, toPolicy := holders(ref.To, ref.Policy)
		var matches bool
		switch item := item.(type) {
		case *index.Namespace:
			matches = toNS == item && fromNS != item
		case *index.Policy:
			matches = toPolicy == item && fromPolicy != item
		default:
			matches = ref.To == item
		}
		if !matches {
			continue
		}
		entry := itemReference{Location: d.location(ref.At)}
		switch from := ref.From.(type) {
		case *index.Rule:
			entry.Kind, entry.FQN = "rule", from.FQN.String()
		case *index.Shape:
			entry.Kind, entry.FQN = "shape", from.FQN.String()
		case *index.Derive:
			entry.Kind, entry.FQN = "derive", from.FQN.String()
		default:
			entry.Kind, entry.FQN = "policy", ref.Policy.FQN.String()
		}
		out = append(out, entry)
	}
	// refs are in source order, which a stable sort keeps within an item.
	slices.SortStableFunc(out, func(a, b itemReference) int {
		return cmp.Or(cmp.Compare(a.FQN, b.FQN), cmp.Compare(a.Kind, b.Kind))
	})
	return out
}

// holders returns the namespace and, if any, the policy that hold decl. A fact,
// let or data declaration belongs to policy: only its own policy can name it.
func holders(decl any, policy *index.Policy) (*index.Namespace, *index.Policy) {
	switch decl := decl.(type) {
	case *index.Rule:
		return decl.Policy.Namespace, decl.Policy
	case *index.Shape:
		return decl.Namespace, decl.Policy
	case *index.Derive:
		return decl.Namespace, decl.Policy
	}
	return policy.Namespace, policy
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
						{"policies", slices.Sorted(maps.Keys(ns.Policies))}, {"shapes", slices.Sorted(maps.Keys(ns.Shapes))}, {"derives", slices.Sorted(maps.Keys(ns.Derives))},
						{"child namespaces", d.children(ns)},
					}))
			case "policy":
				p := d.idx.Namespaces[strings.Join(segments[:n-1], "/")].Policies[segments[n-1]]
				return fmt.Errorf("policy %s has no rule, shape or derive named %q; %s", path, missing,
					memberList([]memberGroup{
						{"rules", slices.Sorted(maps.Keys(p.Rules))}, {"shapes", slices.Sorted(maps.Keys(p.Shapes))}, {"derives", slices.Sorted(maps.Keys(p.Derives))},
					}))
			}
		}
		return fmt.Errorf("%q names a %s, which holds no other item, so %q names nothing",
			path, joinMatches(matches), strings.Join(segments, "/"))
	}
	return fmt.Errorf("no namespace of the pack is, or encloses, %q; %s", strings.Join(segments, "/"), memberList([]memberGroup{{"namespaces", slices.Sorted(maps.Keys(d.idx.Namespaces))}}))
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
	return "", fmt.Errorf("pack describe takes one FQN, got extra arguments: %q", words[1:])
}
