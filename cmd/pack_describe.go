// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/format"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/tokens"
)

// describeVersion is bumped only for a breaking change to packDescription.
// Adding a field is not breaking.
const describeVersion = 1

// packDescription is the document `sentrie pack describe` prints. Its JSON
// form is a public contract, held to pack_describe.schema.json by the tests.
// Collections are sorted by name, except derive parameters, policy tags and
// export attachments, whose source order carries meaning.
type packDescription struct {
	DescribeVersion int                              `json:"describe_version"`
	Pack            packIdentity                     `json:"pack"`
	Engine          *string                          `json:"engine"`
	Permissions     map[string]permissionDescription `json:"permissions"`
	Metadata        map[string]any                   `json:"metadata"`
	Data            []packDataDescription            `json:"data"`
	Summary         packSummary                      `json:"summary"`
	Namespaces      []namespaceDescription           `json:"namespaces"`
}

type packIdentity struct {
	Name        string            `json:"name"`
	Version     *string           `json:"version"`
	Description *string           `json:"description"`
	License     *string           `json:"license"`
	Repository  *string           `json:"repository"`
	Authors     map[string]string `json:"authors"`
}

type permissionDescription struct {
	Declared []string `json:"declared"`
	Enforced bool     `json:"enforced"`
}

// packDataDescription is one piece of data the pack declares. Its fields also
// fit the namespace-level declarations planned in #339, with or
// without the manifest's entries beside them, so that change needs no new
// document version. An entry of the manifest's [data] table has no FQN,
// location, type or max age of its own.
type packDataDescription struct {
	Name     string          `json:"name"`
	FQN      *string         `json:"fqn"`
	Exported bool            `json:"exported"`
	Type     *string         `json:"type"`
	Default  *string         `json:"default"`
	MaxAge   *string         `json:"max_age"`
	ReadBy   []dataReader    `json:"read_by"`
	Location *sourceLocation `json:"location"`
}

// dataReader is one read of a data entry, attributed to the item it is written in.
type dataReader struct {
	Kind     string         `json:"kind"` // "policy"
	FQN      string         `json:"fqn"`
	Alias    *string        `json:"alias"`
	Type     *string        `json:"type"`
	Location sourceLocation `json:"location"`
}

type packSummary struct {
	Namespaces        int `json:"namespaces"`
	Policies          int `json:"policies"`
	Rules             int `json:"rules"`
	ExportedDecisions int `json:"exported_decisions"`
	Shapes            int `json:"shapes"`
	Derives           int `json:"derives"`
	Facts             int `json:"facts"`
	Data              int `json:"data"`
}

type sourceLocation struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

type namespaceDescription struct {
	Name     string              `json:"name"` // the full FQN, as the source writes it
	FQN      string              `json:"fqn"`
	Location sourceLocation      `json:"location"`
	Files    []string            `json:"files"`
	Shapes   []shapeDescription  `json:"shapes"`
	Derives  []deriveDescription `json:"derives"`
	Policies []policyDescription `json:"policies"`
}

// shapeDescription carries either AliasOf or shapeBody, never both.
type shapeDescription struct {
	Name     string         `json:"name"`
	FQN      string         `json:"fqn"`
	Exported bool           `json:"exported"`
	Location sourceLocation `json:"location"`
	AliasOf  *string        `json:"alias_of,omitempty"`
	*shapeBody
}

type shapeBody struct {
	With   *string            `json:"with"`
	Open   bool               `json:"open"`
	Fields []fieldDescription `json:"fields"`
}

type fieldDescription struct {
	Name        string                  `json:"name"`
	Type        string                  `json:"type"`
	Required    bool                    `json:"required"`
	Constraints []constraintDescription `json:"constraints"`
	DeclaredIn  *string                 `json:"declared_in"` // set on a field taken in through `with`
	Location    sourceLocation          `json:"location"`
}

type constraintDescription struct {
	Name string   `json:"name"`
	Args []string `json:"args"`
}

type deriveDescription struct {
	Name       string                 `json:"name"`
	FQN        string                 `json:"fqn"`
	Exported   bool                   `json:"exported"`
	Location   sourceLocation         `json:"location"`
	Parameters []parameterDescription `json:"parameters"`
	Returns    *string                `json:"returns"`
}

type parameterDescription struct {
	Name     string  `json:"name"`
	Type     *string `json:"type"`
	Required bool    `json:"required"`
}

type policyDescription struct {
	Name        string                  `json:"name"`
	FQN         string                  `json:"fqn"`
	Location    sourceLocation          `json:"location"`
	Title       *string                 `json:"title"`
	Description *string                 `json:"description"`
	Version     *string                 `json:"version"`
	Tags        []tagDescription        `json:"tags"`
	Facts       []factDescription       `json:"facts"`
	Data        []policyDataDescription `json:"data"`
	Uses        []useDescription        `json:"uses"`
	Shapes      []shapeDescription      `json:"shapes"`
	Derives     []deriveDescription     `json:"derives"`
	Rules       []ruleDescription       `json:"rules"`
	Imports     []importDescription     `json:"imports"`
	Exports     []exportDescription     `json:"exports"`
}

type tagDescription struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type factDescription struct {
	Name       string         `json:"name"`
	Alias      string         `json:"alias"`
	Type       *string        `json:"type"`
	Required   bool           `json:"required"`
	HasDefault bool           `json:"has_default"`
	Location   sourceLocation `json:"location"`
}

type policyDataDescription struct {
	Name     string         `json:"name"`
	Target   *string        `json:"target"` // nil for an entry of the manifest, which has no FQN
	Alias    *string        `json:"alias"`
	Type     *string        `json:"type"`
	Location sourceLocation `json:"location"`
}

type useDescription struct {
	Module   string         `json:"module"`
	Alias    string         `json:"alias"`
	Kind     string         `json:"kind"` // "builtin", "local" or "unknown"
	Location sourceLocation `json:"location"`
}

type ruleDescription struct {
	Name     string         `json:"name"`
	FQN      string         `json:"fqn"`
	Exported bool           `json:"exported"`
	Type     *string        `json:"type"`
	Location sourceLocation `json:"location"`
}

type importDescription struct {
	Rule     string         `json:"rule"`
	Target   string         `json:"target"`
	With     []string       `json:"with"`
	Location sourceLocation `json:"location"`
}

type exportDescription struct {
	Rule        string         `json:"rule"`
	Attachments []string       `json:"attachments"`
	Location    sourceLocation `json:"location"`
}

// describePack builds the document for idx, which must have passed Validate:
// `with` fields are read as hydration left them.
func describePack(idx *index.Index) (*packDescription, error) {
	d := &describer{idx: idx}
	doc := d.pack()
	return doc, d.err
}

// describer walks an index. The first failure sticks in err, so the walk
// itself reads as the document does.
type describer struct {
	idx *index.Index
	err error
}

func (d *describer) pack() *packDescription {
	p := d.idx.Pack
	doc := &packDescription{
		DescribeVersion: describeVersion,
		Pack: packIdentity{
			Name:        p.Pack.Name,
			Description: declared(p.Pack.Description),
			License:     declared(p.Pack.License),
			Repository:  declared(p.Pack.Repository),
			Authors:     map[string]string{},
		},
		Permissions: map[string]permissionDescription{},
		Metadata:    map[string]any{},
		Data:        []packDataDescription{},
		Namespaces:  []namespaceDescription{},
	}
	if p.Pack.Version != nil {
		doc.Pack.Version = new(p.Pack.Version.String())
	}
	maps.Copy(doc.Pack.Authors, p.Pack.Authors)
	maps.Copy(doc.Metadata, p.Metadata)
	if p.Engine != nil && p.Engine.Sentrie != nil {
		doc.Engine = new(p.Engine.Sentrie.String())
	}
	for _, perm := range packPermissions(p) {
		doc.Permissions[perm.name] = permissionDescription{Declared: sortedCopy(perm.values), Enforced: perm.enforced}
	}

	readers := map[string][]dataReader{}
	for _, ns := range sortedValues(d.idx.Namespaces) {
		n := d.namespace(ns)
		doc.Namespaces = append(doc.Namespaces, n)

		s := &doc.Summary
		s.Namespaces++
		s.Shapes += len(n.Shapes)
		s.Derives += len(n.Derives)
		s.Policies += len(n.Policies)
		for _, pol := range n.Policies {
			s.Shapes += len(pol.Shapes)
			s.Derives += len(pol.Derives)
			s.Rules += len(pol.Rules)
			s.ExportedDecisions += len(pol.Exports)
			s.Facts += len(pol.Facts)
			for _, data := range pol.Data {
				readers[data.Name] = append(readers[data.Name], dataReader{Kind: "policy", FQN: pol.FQN, Alias: data.Alias, Type: data.Type, Location: data.Location})
			}
		}
	}
	for _, reads := range readers {
		slices.SortFunc(reads, func(a, b dataReader) int {
			return cmp.Or(cmp.Compare(a.FQN, b.FQN), cmp.Compare(a.Kind, b.Kind),
				compareNullable(a.Alias, b.Alias), compareLocations(a.Location, b.Location))
		})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Data)) {
		doc.Data = append(doc.Data, packDataDescription{
			Name:     name,
			Exported: true, // every namespace can read an entry of the manifest
			Default:  new(path.Clean(filepath.ToSlash(p.Data[name]))),
			ReadBy:   append([]dataReader{}, readers[name]...),
		})
	}
	doc.Summary.Data = len(doc.Data)
	return doc
}

func (d *describer) namespace(ns *index.Namespace) namespaceDescription {
	out := namespaceDescription{
		Name:     ns.FQN.String(),
		FQN:      ns.FQN.String(),
		Location: d.location(ns.Statement.Span()),
		Files:    []string{},
		Shapes:   d.shapes(ns.Shapes, ns.ShapeExports),
		Derives:  d.derives(ns.Derives, ns.DeriveExports),
		Policies: []policyDescription{},
	}
	for file, program := range d.idx.Programs {
		if program.Namespace.Name.String() == out.Name {
			out.Files = append(out.Files, d.relative(file))
		}
	}
	slices.Sort(out.Files)
	for _, p := range sortedValues(ns.Policies) {
		out.Policies = append(out.Policies, d.policy(p))
	}
	return out
}

func (d *describer) shapes(shapes map[string]*index.Shape, exports map[string]*index.ExportedShape) []shapeDescription {
	out := []shapeDescription{}
	for _, s := range sortedValues(shapes) {
		out = append(out, d.shape(s, exports))
	}
	return out
}

func (d *describer) shape(s *index.Shape, exports map[string]*index.ExportedShape) shapeDescription {
	_, exported := exports[s.Name]
	desc := shapeDescription{Name: s.Name, FQN: s.FQN.String(), Exported: exported, Location: d.location(s.Span())}
	if s.Model == nil {
		desc.AliasOf = d.typeRef(s.AliasOf)
	} else {
		desc.shapeBody = d.shapeBody(s)
	}
	return desc
}

func (d *describer) shapeBody(s *index.Shape) *shapeBody {
	body := &shapeBody{Open: s.Model.Open, Fields: []fieldDescription{}}
	base, err := d.idx.ResolveWithBase(s)
	d.fail(err)
	if base != nil {
		body.With = new(base.FQN.String())
	}
	for _, f := range sortedValues(s.Model.Fields) {
		field := fieldDescription{
			Name:        f.Name,
			Required:    !f.Optional,
			Constraints: []constraintDescription{},
			Location:    d.location(f.Node.Range),
		}
		if t := d.typeRef(f.TypeRef); t != nil {
			field.Type = *t
		}
		if f.DeclaredIn != nil && f.DeclaredIn != s {
			field.DeclaredIn = new(f.DeclaredIn.FQN.String())
		}
		for _, c := range f.TypeRef.GetConstraints() {
			args := make([]string, 0, len(c.Args))
			for _, a := range c.Args {
				text, err := format.Expression(a)
				d.fail(err)
				args = append(args, text)
			}
			field.Constraints = append(field.Constraints, constraintDescription{Name: c.Name, Args: args})
		}
		body.Fields = append(body.Fields, field)
	}
	return body
}

func (d *describer) derives(derives map[string]*index.Derive, exports map[string]*index.ExportedDerive) []deriveDescription {
	out := []deriveDescription{}
	for _, dv := range sortedValues(derives) {
		out = append(out, d.derive(dv, exports))
	}
	return out
}

func (d *describer) derive(dv *index.Derive, exports map[string]*index.ExportedDerive) deriveDescription {
	_, exported := exports[dv.Name]
	desc := deriveDescription{
		Name:       dv.Name,
		FQN:        dv.FQN.String(),
		Exported:   exported,
		Location:   d.location(dv.Statement.Span()),
		Parameters: []parameterDescription{},
		Returns:    d.typeRef(dv.Lambda.ReturnType),
	}
	for i, name := range dv.Lambda.Params {
		param := parameterDescription{Name: name, Required: i >= len(dv.Lambda.ParamOpts) || !dv.Lambda.ParamOpts[i]}
		if i < len(dv.Lambda.ParamTypes) {
			param.Type = d.typeRef(dv.Lambda.ParamTypes[i])
		}
		desc.Parameters = append(desc.Parameters, param)
	}
	return desc
}

func (d *describer) policy(p *index.Policy) policyDescription {
	out := policyDescription{
		Name:        p.Name,
		FQN:         p.FQN.String(),
		Location:    d.location(p.Statement.Span()),
		Title:       p.Title,
		Description: p.Description,
		Tags:        []tagDescription{},
		Facts:       d.facts(p.Facts),
		Data:        d.data(p.Data),
		Uses:        []useDescription{},
		Shapes:      d.shapes(p.Shapes, nil), // policy members other than rules cannot be exported
		Derives:     d.derives(p.Derives, nil),
		Rules:       d.rules(p, p.Rules),
		Imports:     []importDescription{},
		Exports:     d.exports(p),
	}
	if p.Version != nil {
		out.Version = new(p.Version.String())
	}
	for _, t := range p.TagPairs {
		out.Tags = append(out.Tags, tagDescription{Key: t.Key, Value: t.Value})
	}
	for _, u := range sortedValues(p.Uses) {
		use := useDescription{Module: u.RelativeFrom, Alias: u.As, Kind: "local", Location: d.location(u.Span())}
		if u.RelativeFrom == "" {
			use.Module = "@" + strings.Join(u.LibFrom, "/")
			switch u.LibFrom[0] {
			case "sentrie":
				use.Kind = "builtin"
			case "local":
			default:
				use.Kind = "unknown" // validation accepts it, but the runtime cannot load it
			}
		}
		out.Uses = append(out.Uses, use)
	}
	for _, r := range sortedValues(p.Rules) {
		if imp, ok := r.Body.(*ast.ImportClause); ok {
			ns, pol := index.ImportTarget(p, imp)
			with := make([]string, 0, len(imp.Withs))
			for _, w := range imp.Withs {
				with = append(with, w.Name)
			}
			slices.Sort(with)
			out.Imports = append(out.Imports, importDescription{
				Rule: r.Name, Target: index.RuleFQN(ns, pol, imp.RuleToImport), With: with, Location: d.location(imp.Span()),
			})
		}
	}
	return out
}

// facts and data take maps keyed by alias, as the index holds them; the document
// sorts by name.
func (d *describer) facts(facts map[string]*ast.FactStatement) []factDescription {
	out := []factDescription{}
	for _, f := range sortedValues(facts) {
		out = append(out, factDescription{
			Name: f.Name, Alias: f.Alias, Type: d.typeRef(f.Type),
			Required: !f.Optional, HasDefault: f.Default != nil, Location: d.location(f.Span()),
		})
	}
	slices.SortStableFunc(out, func(a, b factDescription) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func (d *describer) data(data map[string]*ast.DataStatement) []policyDataDescription {
	out := []policyDataDescription{}
	for _, data := range sortedValues(data) {
		out = append(out, policyDataDescription{
			Name: data.Name, Alias: new(data.Alias), Type: d.typeRef(data.Type), Location: d.location(data.Span()),
		})
	}
	slices.SortFunc(out, func(a, b policyDataDescription) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), compareNullable(a.Target, b.Target),
			compareNullable(a.Alias, b.Alias), compareLocations(a.Location, b.Location))
	})
	return out
}

func (d *describer) rules(p *index.Policy, rules map[string]*index.Rule) []ruleDescription {
	out := []ruleDescription{}
	for _, r := range sortedValues(rules) {
		out = append(out, d.rule(p, r))
	}
	return out
}

func (d *describer) rule(p *index.Policy, r *index.Rule) ruleDescription {
	_, exported := p.RuleExports[r.Name]
	return ruleDescription{
		Name: r.Name, FQN: r.FQN.String(), Exported: exported, Type: d.typeRef(r.Node.Type), Location: d.location(r.Span()),
	}
}

func (d *describer) exports(p *index.Policy) []exportDescription {
	out := []exportDescription{}
	for _, stmt := range p.Statements {
		if e, ok := stmt.(*ast.RuleExportStatement); ok {
			attachments := make([]string, 0, len(e.Attachments))
			for _, a := range e.Attachments {
				attachments = append(attachments, a.What)
			}
			out = append(out, exportDescription{Rule: e.Of, Attachments: attachments, Location: d.location(e.Span())})
		}
	}
	slices.SortFunc(out, func(a, b exportDescription) int { return cmp.Compare(a.Rule, b.Rule) })
	return out
}

// typeRef prints t as `sentrie fmt` does, or returns nil for an absent type.
func (d *describer) typeRef(t ast.TypeRef) *string {
	if t == nil {
		return nil
	}
	text, err := format.TypeRef(t)
	d.fail(err)
	return &text
}

func (d *describer) location(r tokens.Range) sourceLocation {
	return sourceLocation{File: d.relative(r.File), Line: r.From.Line, Column: r.From.Column}
}

// relative makes a source path relative to the pack root, with forward
// slashes, so the document is the same on every machine.
func (d *describer) relative(file string) string {
	rel, err := filepath.Rel(d.idx.Pack.Location, file)
	if err != nil {
		d.fail(fmt.Errorf("source file %s is not under the pack root: %w", file, err))
		return ""
	}
	return filepath.ToSlash(rel)
}

func (d *describer) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

// declared returns nil for a manifest field the pack does not set.
func declared(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// compareNullable orders nil before any name. A name is never empty.
func compareNullable(a, b *string) int {
	var x, y string
	if a != nil {
		x = *a
	}
	if b != nil {
		y = *b
	}
	return cmp.Compare(x, y)
}

func compareLocations(a, b sourceLocation) int {
	return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	slices.Sort(out)
	return out
}

func sortedValues[V any](m map[string]V) []V {
	out := make([]V, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, m[k])
	}
	return out
}
