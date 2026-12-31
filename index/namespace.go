// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/xerr"
)

// Namespace is an index of policies and shapes visible within (namespace & sub-namespaces).
type Namespace struct {
	Statement     *ast.NamespaceStatement
	FQN           ast.FQN // this is always the FQN
	Parent        *Namespace
	Children      []*Namespace
	Policies      map[string]*Policy
	Shapes        map[string]*Shape // namespace-level shapes
	Derives       map[string]*Derive
	ShapeExports  map[string]*ExportedShape
	DeriveExports map[string]*ExportedDerive
	Data          map[string]*Data
	DataExports   map[string]*ast.ExportDataStatement
}

func (ns *Namespace) addChild(child *Namespace) error {
	baseName := child.FQN.LastSegment()

	if err := ns.checkNameAvailable(baseName); err != nil {
		return err
	}

	ns.Children = append(ns.Children, child)
	child.Parent = ns
	return nil
}

func (ns *Namespace) checkNameAvailable(name string) error {
	if other, ok := ns.Policies[name]; ok {
		return xerr.ErrConflict("policy declaration", ns.Statement.Span(), other.Statement.Span())
	}
	if other, ok := ns.Shapes[name]; ok {
		return xerr.ErrConflict("shape declaration", ns.Statement.Span(), other.Statement.Span())
	}
	// there shouldn't be a child namespace
	for _, child := range ns.Children {
		cName := child.FQN.LastSegment()
		if cName == name {
			return xerr.ErrConflict("namespace declaration", ns.Statement.Span(), child.Statement.Span())
		}
	}
	if other, ok := ns.Derives[name]; ok {
		return xerr.ErrConflict("derive declaration", ns.Statement.Span(), other.Span())
	}
	if other, ok := ns.Data[name]; ok {
		return xerr.ErrConflict("data declaration", ns.Statement.Span(), other.Statement.Span())
	}
	return nil
}

func createNamespace(node *ast.NamespaceStatement) *Namespace {
	return &Namespace{
		Statement:     node,
		FQN:           node.Name,
		Parent:        nil,
		Children:      make([]*Namespace, 0),
		Policies:      make(map[string]*Policy),
		Shapes:        make(map[string]*Shape),
		Derives:       make(map[string]*Derive),
		ShapeExports:  make(map[string]*ExportedShape),
		DeriveExports: make(map[string]*ExportedDerive),
		Data:          make(map[string]*Data),
		DataExports:   make(map[string]*ast.ExportDataStatement),
	}
}

func (n *Namespace) addPolicy(policy *Policy) error {
	baseName := policy.FQN.LastSegment()
	if err := n.checkNameAvailable(baseName); err != nil {
		return err
	}

	if other, ok := n.Policies[policy.Name]; ok {
		return xerr.ErrConflict("policy declaration", policy.Statement.Span(), other.Statement.Span())
	}

	n.Policies[policy.Name] = policy
	return nil
}

func (n *Namespace) addShape(shape *Shape) error {
	baseName := shape.FQN.LastSegment()
	if err := n.checkNameAvailable(baseName); err != nil {
		return err
	}

	if other, ok := n.Shapes[shape.Name]; ok {
		return xerr.ErrConflict("shape declaration", shape.Statement.Span(), other.Statement.Span())
	}

	n.Shapes[shape.Name] = shape
	return nil
}

func (n *Namespace) addShapeExport(export *ExportedShape) error {
	if other, ok := n.ShapeExports[export.Name]; ok {
		return xerr.ErrConflict("shape export", export.Statement.Span(), other.Statement.Span())
	}

	n.ShapeExports[export.Name] = export
	return nil
}

func (n *Namespace) addDeriveExport(export *ExportedDerive) error {
	if other, ok := n.DeriveExports[export.Name]; ok {
		return xerr.ErrConflict("derive export", export.Statement.Span(), other.Statement.Span())
	}
	n.DeriveExports[export.Name] = export
	return nil
}

func (n Namespace) IsChildOf(another *Namespace) bool {
	return n.FQN.IsChildOf(another.FQN)
}

func (n Namespace) IsParentOf(another *Namespace) bool {
	return n.FQN.IsParentOf(another.FQN)
}
