// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"time"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
	"github.com/sentrie-sh/sentrie/xerr"
)

// Data is an indexed data declaration (#339).
type Data struct {
	Name      string
	FQN       ast.FQN
	Namespace *Namespace
	Statement *ast.DataStatement
	MaxAge    time.Duration // 0 for no limit

	typeScope *Policy
}

// TypeScope is the scope the declared type's shape names resolve in: the
// declaration's namespace, whoever reads it.
func (d *Data) TypeScope() *Policy { return d.typeScope }

// DefaultFile is the cleaned path, relative to the pack root, of the file that
// supplies the value, or "" when the declaration has none. It is the key of
// the file's value in pack.PackFile.DataValues.
func (d *Data) DefaultFile() string {
	if d.Statement.Default == nil {
		return ""
	}
	return path.Clean(d.Statement.Default.Value)
}

// Exported reports whether every namespace of the pack may read d.
func (d *Data) Exported() bool {
	_, ok := d.Namespace.DataExports[d.Name]
	return ok
}

func (n *Namespace) addData(stmt *ast.DataStatement) error {
	if other, ok := n.Data[stmt.Name]; ok {
		return xerr.ErrConflict("data declaration", stmt.Span(), other.Statement.Span())
	}
	if err := n.checkNameAvailable(stmt.Name); err != nil {
		return err
	}
	d := &Data{
		Name:      stmt.Name,
		FQN:       ast.CreateFQN(n.FQN, stmt.Name),
		Namespace: n,
		Statement: stmt,
		typeScope: &Policy{Namespace: n},
	}
	if stmt.MaxAge != nil {
		age, err := time.ParseDuration(stmt.MaxAge.Value)
		if err != nil || age <= 0 {
			return fmt.Errorf("max_age of data '%s' at %s must be a positive duration such as \"30m\", got %q: %w", d.Name, stmt.MaxAge.Span(), stmt.MaxAge.Value, xerr.ErrIndex)
		}
		d.MaxAge = age
	}
	n.Data[stmt.Name] = d
	return nil
}

func (n *Namespace) addDataExport(stmt *ast.ExportDataStatement) error {
	if other, ok := n.DataExports[stmt.Name]; ok {
		return xerr.ErrConflict("data export", stmt.Span(), other.Span())
	}
	n.DataExports[stmt.Name] = stmt
	return nil
}

// LookupData resolves the name of a `data <name>` read written in namespace
// from: a bare name in from itself, a qualified one in the namespace it names,
// which must export the declaration unless it is from.
func (idx *Index) LookupData(from *Namespace, ref *ast.FQN) (*Data, error) {
	name := ref.LastSegment()
	target := from
	if len(ref.Parts) > 1 {
		target = idx.Namespaces[ref.Parent().String()]
	}
	if target == nil || target.Data[name] == nil {
		if first := ref.Parts[0]; from != nil && len(ref.Parts) > 1 && from.Data[first] != nil {
			return nil, fmt.Errorf("data '%s' not found at %s (to divide, write '(data %s) / ...'): %w", ref, ref.Span(), first, xerr.ErrIndex)
		}
		return nil, fmt.Errorf("data '%s' not found at %s: %w", ref, ref.Span(), xerr.ErrIndex)
	}
	d := target.Data[name]
	if target != from && !d.Exported() {
		return nil, fmt.Errorf("data '%s' not exported at %s: %w", ref, ref.Span(), xerr.ErrIndex)
	}
	return d, nil
}

// AllData returns every data declaration, sorted by FQN.
func (idx *Index) AllData() []*Data {
	var out []*Data
	for _, ns := range idx.Namespaces {
		out = slices.AppendSeq(out, maps.Values(ns.Data))
	}
	slices.SortFunc(out, func(a, b *Data) int { return cmp.Compare(a.FQN.String(), b.FQN.String()) })
	return out
}

// DataRead is one `data <name>` expression.
type DataRead struct {
	Data   *Data
	Policy *Policy             // the policy it is written in; nil in a namespace-level derive
	Derive *Derive             // the derive whose body it is written in, if any
	Let    *ast.VarDeclaration // the let whose whole value it is, if any
	At     tokens.Range
}

// DataReads returns every read in the pack, in source order. It fails when a
// read names no declaration its namespace can see.
func (idx *Index) DataReads(ctx context.Context) ([]DataRead, error) {
	lets := map[*ast.DataExpression]*ast.VarDeclaration{}
	bind := func(vd *ast.VarDeclaration) {
		if read, ok := ast.StripComments(vd.Value).(*ast.DataExpression); ok {
			lets[read] = vd
		}
	}
	for _, ns := range idx.Namespaces {
		for _, p := range ns.Policies {
			for _, vd := range p.Lets {
				bind(vd)
			}
		}
	}

	var reads []DataRead
	var errs []siteError
	seen := map[*ast.DataExpression]bool{} // a pipeline repeats its input per `#`
	err := idx.forEachScopedExpr(ctx, func(k *kindCheckCtx, e ast.Expression) {
		switch n := e.(type) {
		case *ast.BlockExpression:
			for _, st := range n.Statements {
				if vd, ok := st.(*ast.VarDeclaration); ok {
					bind(vd)
				}
			}
		case *ast.DataExpression:
			if seen[n] {
				return
			}
			seen[n] = true
			d, err := idx.LookupData(k.shapeNamespace(), n.Name)
			if err != nil {
				errs = append(errs, siteError{at: n.Span(), err: err})
				return
			}
			read := DataRead{Data: d, Policy: k.policy, Derive: k.derive, Let: lets[n], At: n.Span()}
			if k.derive != nil {
				read.Policy = k.derive.Policy
			}
			reads = append(reads, read)
		}
	})
	if err != nil {
		return nil, err
	}
	if err := joinSiteErrors(errs); err != nil {
		return nil, err
	}
	slices.SortFunc(reads, func(a, b DataRead) int {
		return cmp.Or(cmp.Compare(a.At.File, b.At.File), cmp.Compare(a.At.From.Offset, b.At.From.Offset))
	})
	return reads, nil
}

// checkData checks that every read resolves, every `export data` names a
// declaration, and every default file was read with the pack.
func (idx *Index) checkData(ctx context.Context) error {
	if _, err := idx.DataReads(ctx); err != nil {
		return err
	}
	var errs []siteError
	for _, ns := range idx.Namespaces {
		for name, export := range ns.DataExports {
			if ns.Data[name] == nil {
				errs = append(errs, siteError{at: export.Span(), err: fmt.Errorf("cannot export unknown data '%s' at %s: %w", name, export.Span(), xerr.ErrIndex)})
			}
		}
	}
	for _, d := range idx.AllData() {
		if d.DefaultFile() == "" {
			continue
		}
		loaded := false
		if idx.Pack != nil {
			_, loaded = idx.Pack.DataValues[d.DefaultFile()]
		}
		if !loaded {
			at := d.Statement.Default.Span()
			errs = append(errs, siteError{at: at, err: fmt.Errorf("default of data '%s' at %s was not loaded with the pack: %w", d.Name, at, xerr.ErrIndex)})
		}
	}
	return joinSiteErrors(errs)
}
