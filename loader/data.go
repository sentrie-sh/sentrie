// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package loader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/pack"
	"github.com/sentrie-sh/sentrie/xerr"
)

// MaxDataFileSize bounds each default file of a data declaration, and each
// dataset that a port loads. Data is held
// in memory for the executor's lifetime and boxed once, so an unbounded file
// would be an unbounded allocation at pack load.
const MaxDataFileSize int64 = 16 << 20 // 16 MiB

// loadDataDefaults reads, decodes and boxes the `default` file of every data
// declaration in programs into p.DataValues, each file once. A path must name a
// regular file inside the pack root: absolute paths, `..` escapes and symlinks
// that resolve outside the root are rejected.
func loadDataDefaults(ctx context.Context, p *pack.PackFile, programs []*ast.Program) error {
	var declared []*ast.DataStatement
	for _, program := range programs {
		for _, stmt := range program.Statements {
			if d, ok := stmt.(*ast.DataStatement); ok && d.Default != nil {
				declared = append(declared, d)
			}
		}
	}
	if len(declared) == 0 {
		return nil
	}

	// os.Root confines every open to the pack directory, including through
	// symlinks, so a link inside the pack cannot reach a file outside it.
	root, err := os.OpenRoot(p.Location)
	if err != nil {
		return fmt.Errorf("open pack root for data: %w", err)
	}
	defer func() { _ = root.Close() }()

	p.DataValues = make(map[string]box.Value, len(declared))
	p.DataDigests = make(map[string]string, len(declared))
	for _, d := range declared {
		if err := ctx.Err(); err != nil {
			return err
		}
		file := path.Clean(d.Default.Value) // index.Data.DefaultFile
		if _, ok := p.DataValues[file]; ok {
			continue
		}
		content, err := readDataFile(root, file)
		if err == nil {
			p.DataValues[file], err = DecodeDataJSON(content)
		}
		if err != nil {
			return fmt.Errorf("default %q of data '%s' at %s: %w", d.Default.Value, d.Name, d.Default.Span(), err)
		}
		p.DataDigests[file] = fmt.Sprintf("sha256:%x", sha256.Sum256(content))
	}
	return nil
}

// readDataFile reads one data file under root.
func readDataFile(root *os.Root, file string) ([]byte, error) {
	if filepath.IsAbs(file) {
		return nil, errors.New("path must be relative to the pack root")
	}
	// IsLocal rejects empty paths, `..` escapes and (on Windows) reserved names.
	rel := filepath.FromSlash(file)
	if !filepath.IsLocal(rel) {
		return nil, errors.New("path escapes the pack root")
	}

	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > MaxDataFileSize {
		return nil, fmt.Errorf("file is %d bytes, larger than the %d byte limit", info.Size(), MaxDataFileSize)
	}
	// The limit is enforced on the bytes read too, in case the file grows
	// between Stat and Read.
	content, err := io.ReadAll(io.LimitReader(f, MaxDataFileSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > MaxDataFileSize {
		return nil, fmt.Errorf("file is larger than the %d byte limit", MaxDataFileSize)
	}

	return content, nil
}

// DecodeDataJSON decodes a dataset, and DecodeFactsJSON the facts of a request. Both
// are input to a policy from outside, so both go through decodeJSON: the same JSON
// gives the same values, integers beyond 2^53 included, and the same errors.
func DecodeDataJSON(content []byte) (box.Value, error) {
	raw, err := decodeJSON(content)
	if err != nil {
		return box.Undefined(), err
	}
	return box.FromBoundaryAny(raw), nil
}

// DecodeFactsJSON returns the facts by name. They are nil for the document null.
func DecodeFactsJSON(content []byte) (map[string]any, error) {
	raw, err := decodeJSON(content)
	if err != nil {
		return nil, err
	}
	facts, ok := raw.(map[string]any)
	if !ok && raw != nil {
		return nil, errors.New("must be a JSON object with the facts by name")
	}
	return facts, nil
}

// decodeJSON decodes exactly one JSON document. A name that occurs twice in an object
// is an error: one of its values would be lost without a word, maybe from a deny list,
// and whoever checked the document before may have looked at the other one. So is text
// that is not valid Unicode, a lone surrogate such as "\ud800" included: encoding/json
// replaces it, which can make two different names the same.
//
// An error holds only a short piece of the document.
func decodeJSON(content []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	var raw any
	err := dec.Decode(&raw)
	if err == nil {
		if _, end := dec.Token(); !errors.Is(end, io.EOF) {
			err = errors.New("unexpected content after the top-level value")
		}
	}
	if err == nil {
		err = jsonv2.Unmarshal(content, new(jsontext.Value))
	}
	if err != nil {
		return nil, errors.New(xerr.Excerpt("invalid JSON: "+err.Error(), 500))
	}
	if err := box.CheckJSONNumbers(raw); err != nil {
		return nil, errors.New(xerr.Excerpt(err.Error(), 500))
	}
	return raw, nil
}
