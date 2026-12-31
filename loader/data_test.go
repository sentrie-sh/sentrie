// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package loader

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/pack"
)

const dataPackHeader = `[schema]
version = 1

[pack]
name = "data_pack"
version = "0.1.0"
`

// writeDataPack writes a pack with the given files (path relative to the pack
// root -> content).
func (s *LoaderTestSuite) writeDataPack(files map[string]string) string {
	dir := s.writePackDir(dataPackHeader)
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o755))
		s.Require().NoError(os.WriteFile(path, []byte(content), 0o644))
	}
	return dir
}

// declare is a source file that declares one data entry with a default.
func declare(name, file string) string {
	return "namespace a\ndata " + name + ` default "` + file + `"` + "\n"
}

// loadData runs the two loader steps: the manifest, then the programs, which
// read the default files.
func (s *LoaderTestSuite) loadData(dir string) (*pack.PackFile, error) {
	p, err := LoadPack(s.T().Context(), dir)
	s.Require().NoError(err)
	_, err = LoadPrograms(s.T().Context(), p)
	return p, err
}

func (s *LoaderTestSuite) TestLoadDataDefaults_ReadsEachFileOnce() {
	dir := s.writeDataPack(map[string]string{
		"data/roles.json": `{"admin": ["read", "write"], "viewer": ["read"], "level": 3, "on": true, "none": null}`,
		"allow.json":      `["a", "b"]`,
		"a.sentrie": "namespace a\ndata roles default \"data/roles.json\"\n" +
			"data again default \"./data/roles.json\"\ndata unbacked\n",
		// A default is relative to the pack root, not to the source file.
		"sub/b.sentrie": "namespace b\ndata allow default \"allow.json\"\n",
	})

	p, err := s.loadData(dir)
	s.Require().NoError(err)
	s.Require().Len(p.DataValues, 2)

	roles := p.DataValues["data/roles.json"]
	s.Equal(box.ValueDict, roles.Kind())
	m, _ := roles.DictValue()
	admin, _ := m["admin"].ListValue()
	s.Require().Len(admin, 2)
	s.Equal("read", admin[0].Any())
	s.Equal(box.ValueNumber, m["level"].Kind())
	s.True(m["none"].IsNull())

	allow := p.DataValues["allow.json"]
	s.Equal(box.ValueList, allow.Kind())
}

func (s *LoaderTestSuite) TestLoadDataDefaults_NoDefaultLeavesValuesNil() {
	p, err := s.loadData(s.writeDataPack(map[string]string{"a.sentrie": "namespace a\ndata roles\n"}))
	s.Require().NoError(err)
	s.Nil(p.DataValues)
}

func (s *LoaderTestSuite) TestLoadPack_RejectsTheDataTable() {
	for _, table := range []string{"[data]\nroles = \"roles.json\"\n", "[data]\n"} {
		_, err := LoadPack(s.T().Context(), s.writePackDir(dataPackHeader+table))
		s.Require().ErrorContains(err, "the '[data]' table is no longer supported")
		s.ErrorContains(err, `data roles default "data/roles.json"`)
	}
}

func (s *LoaderTestSuite) TestLoadDataDefaults_Rejections() {
	cases := []struct {
		name    string
		file    string
		files   map[string]string
		wantErr []string
	}{
		{name: "malformed JSON", file: "data/roles.json", files: map[string]string{"data/roles.json": `{"admin": [`}, wantErr: []string{"invalid JSON"}},
		{name: "trailing content", file: "roles.json", files: map[string]string{"roles.json": `{"a": 1} {"b": 2}`}, wantErr: []string{"unexpected content"}},
		{name: "name twice", file: "roles.json", files: map[string]string{"roles.json": `{"a": [1], "a": []}`}, wantErr: []string{"invalid JSON", "duplicate"}},
		{name: "name twice inside", file: "roles.json", files: map[string]string{"roles.json": `[{"a": 1, "\u0061": 2}]`}, wantErr: []string{"invalid JSON", "duplicate"}},
		{name: "invalid UTF-8", file: "roles.json", files: map[string]string{"roles.json": "{\"a\xff\": 1}"}, wantErr: []string{"invalid JSON", "UTF-8"}},
		{name: "empty file", file: "roles.json", files: map[string]string{"roles.json": ``}, wantErr: []string{"invalid JSON"}},
		{name: "missing file", file: "missing.json"},
		{name: "empty path", file: "", wantErr: []string{"not a regular file"}},
		{name: "absolute path", file: "/etc/passwd", wantErr: []string{"relative to the pack root"}},
		{name: "parent escape", file: "../outside.json", wantErr: []string{"escapes the pack root"}},
		{name: "nested parent escape", file: "data/../../outside.json", wantErr: []string{"escapes the pack root"}},
		{name: "directory", file: "data", files: map[string]string{"data/x.json": `{}`}, wantErr: []string{"not a regular file"}},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			files := map[string]string{"a.sentrie": declare("roles", tc.file)}
			for name, content := range tc.files {
				files[name] = content
			}
			_, err := s.loadData(s.writeDataPack(files))
			s.Require().Error(err)
			s.Contains(err.Error(), `default "`+tc.file+`" of data 'roles' at `)
			for _, want := range tc.wantErr {
				s.Contains(err.Error(), want)
			}
		})
	}
}

func (s *LoaderTestSuite) TestLoadDataDefaults_SymlinkEscapingRootRejected() {
	outside := filepath.Join(s.T().TempDir(), "secret.json")
	s.Require().NoError(os.WriteFile(outside, []byte(`{"secret": true}`), 0o644))

	dir := s.writeDataPack(map[string]string{"a.sentrie": declare("roles", "link.json")})
	if err := os.Symlink(outside, filepath.Join(dir, "link.json")); err != nil {
		s.T().Skipf("symlinks unavailable: %v", err)
	}

	_, err := s.loadData(dir)
	s.Require().Error(err)
	s.Contains(err.Error(), `default "link.json" of data 'roles'`)
	s.Contains(err.Error(), "escapes")
}

func (s *LoaderTestSuite) TestLoadDataDefaults_SymlinkInsideRootAllowed() {
	dir := s.writeDataPack(map[string]string{
		"a.sentrie":      declare("roles", "link.json"),
		"data/real.json": `{"ok": true}`,
	})
	if err := os.Symlink(filepath.Join("data", "real.json"), filepath.Join(dir, "link.json")); err != nil {
		s.T().Skipf("symlinks unavailable: %v", err)
	}

	p, err := s.loadData(dir)
	s.Require().NoError(err)
	s.Equal(box.ValueDict, p.DataValues["link.json"].Kind())
}

func (s *LoaderTestSuite) TestLoadDataDefaults_OversizedFileRejected() {
	dir := s.writeDataPack(map[string]string{"a.sentrie": declare("big", "big.json")})
	// A sparse file over the limit: Stat reports the size without writing it.
	f, err := os.Create(filepath.Join(dir, "big.json"))
	s.Require().NoError(err)
	s.Require().NoError(f.Truncate(MaxDataFileSize + 1))
	s.Require().NoError(f.Close())

	_, err = s.loadData(dir)
	s.Require().Error(err)
	s.Contains(err.Error(), `default "big.json" of data 'big'`)
	s.Contains(err.Error(), "byte limit")
}

func (s *LoaderTestSuite) TestDecodeDataJSON_MatchesFactBoxing() {
	v, err := DecodeDataJSON([]byte(`{"n": 1.5, "s": "x", "l": [1, {"k": false}]}`))
	s.Require().NoError(err)
	want := box.FromBoundaryAny(map[string]any{
		"n": 1.5, "s": "x", "l": []any{int64(1), map[string]any{"k": false}},
	})
	s.Equal(want.Any(), v.Any())
}

func (s *LoaderTestSuite) TestDecodeDataJSON_Numbers() {
	for text, want := range map[string]any{
		"9007199254740993":   int64(9007199254740993),
		"-9007199254740993":  int64(-9007199254740993),
		"[9007199254740993]": []any{int64(9007199254740993)},
		`{"a": {"b": 2}}`:    map[string]any{"a": map[string]any{"b": int64(2)}},
		"1.5":                1.5,
		"2.5e-1":             0.25,
		"1e400000":           nil,
		`[1, {"a": -1e400}]`: nil,
		"1 2":                nil,
		"{} x":               nil,
	} {
		v, err := DecodeDataJSON([]byte(text))
		if want == nil {
			s.Error(err, text)
			continue
		}
		s.Require().NoError(err, text)
		s.Equal(want, v.Any(), text)
	}
	_, err := DecodeDataJSON([]byte(`{"a": 1e400}`))
	s.ErrorContains(err, "number 1e400 is out of range")
}

// The file opened is the cleaned path, the key its value is stored under, so
// whether `x` exists does not depend on which declaration is read first.
func (s *LoaderTestSuite) TestLoadDataDefaults_OpensTheCleanedPath() {
	for name, source := range map[string]string{
		"alone":            declare("roles", "x/../s.json"),
		"before its plain": declare("roles", "x/../s.json") + `data other default "s.json"` + "\n",
		"after its plain":  declare("other", "s.json") + `data roles default "x/../s.json"` + "\n",
	} {
		s.Run(name, func() {
			p, err := s.loadData(s.writeDataPack(map[string]string{"a.sentrie": source, "s.json": `{"ok": true}`}))
			s.Require().NoError(err)
			s.Require().Len(p.DataValues, 1)
			s.Equal(box.ValueDict, p.DataValues["s.json"].Kind())
		})
	}

	outside := filepath.Join(s.T().TempDir(), "secret.json")
	s.Require().NoError(os.WriteFile(outside, []byte(`{}`), 0o644))
	dir := s.writeDataPack(map[string]string{"a.sentrie": declare("roles", "x/../link.json")})
	if err := os.Symlink(outside, filepath.Join(dir, "link.json")); err != nil {
		s.T().Skipf("symlinks unavailable: %v", err)
	}
	_, err := s.loadData(dir)
	s.Require().ErrorContains(err, "escapes")
}

// The version of a default is the SHA-256 of the bytes of its file.
func (s *LoaderTestSuite) TestLoadDataDefaults_DigestsEachFile() {
	p, err := s.loadData(s.writeDataPack(map[string]string{
		"data/a.json": `{"k": 1}`,
		"b.json":      `{"k":1}`,
		"a.sentrie": "namespace a\ndata one default \"data/a.json\"\ndata again default \"./data/a.json\"\n" +
			"data other default \"b.json\"\ndata unbacked\n",
	}))
	s.Require().NoError(err)
	s.Equal(map[string]string{
		"data/a.json": fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(`{"k": 1}`))),
		"b.json":      fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(`{"k":1}`))),
	}, p.DataDigests, "the same value in different bytes is a different version")
}

// serve logs these errors on every retry, and exec prints them to a terminal.
func (s *LoaderTestSuite) TestDecodeDataJSONErrorsAreShort() {
	long := strings.Repeat("9", 1<<20)
	for _, doc := range []string{long, `{"` + long + `": 1, "` + long + `": 2}`, `{"a\u001b[2J": 1, "a\u001b[2J": 2}`} {
		_, err := DecodeDataJSON([]byte(doc))
		s.Require().Error(err)
		s.Less(len(err.Error()), 600)
		s.NotContains(err.Error(), "\x1b")
	}
}

// Facts and data are input of the same kind, so they accept the same documents.
func (s *LoaderTestSuite) TestFactsAndDataDecodeAlike() {
	for _, doc := range []string{
		`{"a": 9007199254740993, "b": [1.5, null, {"c": "\u00e9"}]}`, `{}`, ` {"a": 1} `, `{"__proto__": 1}`,
		`{"a": 1, "a": 2}`, `{"a": {"b": 1, "\u0062": 2}}`, `{"a": 1} 2`, `{"a": 1e400}`, "{\"a\": \"\xff\"}", `{"a": "\ud800"}`, `{"a": "\ud83d\ude00"}`, `{`, ``,
	} {
		data, dataErr := DecodeDataJSON([]byte(doc))
		facts, factsErr := DecodeFactsJSON([]byte(doc))
		s.Equal(dataErr, factsErr, doc)
		if dataErr == nil {
			s.Equal(data, box.FromBoundaryAny(facts), doc)
		}
	}
	for _, doc := range []string{`[1]`, `"a"`, `7`, `true`} {
		_, err := DecodeFactsJSON([]byte(doc))
		s.ErrorContains(err, "must be a JSON object", doc)
	}
	facts, err := DecodeFactsJSON([]byte(`null`))
	s.NoError(err)
	s.Nil(facts)
}
