// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"

	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/loader"
	runtimepkg "github.com/sentrie-sh/sentrie/runtime"
)

const factBindingAPIPolicy = `namespace fb/test

policy p {
  fact user: number as u
  fact level?: number as lvl default 5
  rule who = { yield u == 41 }
  rule lvlIs5 = { yield lvl == 5 }
  export decision of who
  export decision of lvlIs5
}
`

func (s *APITestSuite) factPackAPI(src string) *HTTPAPI {
	return s.packAPI(map[string]string{"policy.sentrie": src})
}

// packAPI serves a pack holding the given policy files.
func (s *APITestSuite) packAPI(sources map[string]string) *HTTPAPI {
	ctx := s.T().Context()
	dir := s.T().TempDir()
	files := map[string]string{
		loader.PackFileName: "[schema]\nversion = 1\n\n[pack]\nname = \"fb-pack\"\nversion = \"0.0.1\"\n",
	}
	maps.Copy(files, sources)
	for name, content := range files {
		s.Require().NoError(os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	packFile, err := loader.LoadPack(ctx, dir)
	s.Require().NoError(err)
	programs, err := loader.LoadPrograms(ctx, packFile)
	s.Require().NoError(err)
	idx := index.CreateIndex()
	s.Require().NoError(idx.SetPack(ctx, packFile))
	for _, program := range programs {
		s.Require().NoError(idx.AddProgram(ctx, program))
	}
	s.Require().NoError(idx.Validate(ctx))
	exec, err := runtimepkg.NewExecutor(idx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = exec.Close() })
	return NewHTTPAPI(exec)
}

func (s *APITestSuite) requireProblem(code int, body []byte, contentType string, detail ...string) {
	s.T().Helper()
	var problem ProblemDetails
	s.Require().NoError(json.Unmarshal(body, &problem), string(body))
	s.Equal(code, problem.Status, string(body))
	s.Equal("application/problem+json", contentType)
	for _, d := range detail {
		s.Contains(problem.Detail, d)
	}
}

// Callers send the declared name on serve; the alias alone is a missing fact.
func (s *APITestSuite) TestDecisionFactsAreSuppliedByDeclaredName() {
	api := s.factPackAPI(factBindingAPIPolicy)

	rec := s.postDecision(api, "/decision/fb/test/p", `{"facts": {"user": 41, "level": 9}}`)
	s.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	rec = s.postDecision(api, "/decision/fb/test/p/who", `{"facts": {"user": 41}}`)
	s.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())

	for _, path := range []string{"/decision/fb/test/p", "/decision/fb/test/p/who"} {
		rec = s.postDecision(api, path, `{"facts": {"u": 41}}`)
		s.Require().Equal(http.StatusBadRequest, rec.Code, path+" "+rec.Body.String())
		s.requireProblem(http.StatusBadRequest, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "required fact not found: user")
	}
}

// A wrongly typed supplied fact is a request-level 400 problem document on a
// policy (never a 207 with per-rule errors) and on a single rule.
func (s *APITestSuite) TestDecisionWronglyTypedFactIs400() {
	api := s.factPackAPI(factBindingAPIPolicy)

	for _, path := range []string{"/decision/fb/test/p", "/decision/fb/test/p/who"} {
		rec := s.postDecision(api, path, `{"facts": {"user": "x"}}`)
		s.Require().Equal(http.StatusBadRequest, rec.Code, path+" "+rec.Body.String())
		s.requireProblem(http.StatusBadRequest, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "fact 'user'", "is not a number")
		s.NotContains(rec.Body.String(), `"decisions"`)
	}

	// the optional fact is checked too
	rec := s.postDecision(api, "/decision/fb/test/p", `{"facts": {"user": 41, "level": "high"}}`)
	s.Require().Equal(http.StatusBadRequest, rec.Code, rec.Body.String())
	s.requireProblem(http.StatusBadRequest, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "fact 'level'")
}

// A non-literal wrong default is the policy's fault, a 500 problem document,
// until a caller supplies the fact (#147, user decision 12: literals only).
func (s *APITestSuite) TestDecisionWronglyTypedNonLiteralDefaultIs500() {
	api := s.factPackAPI(`namespace fb/test

policy p {
  fact n?: number default ["x"][0]
  rule r = { yield n == 1 }
  export decision of r
}
`)
	rec := s.postDecision(api, "/decision/fb/test/p", `{"facts": {}}`)
	s.Require().Equal(http.StatusInternalServerError, rec.Code, rec.Body.String())
	s.requireProblem(http.StatusInternalServerError, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "default value of fact 'n'")

	rec = s.postDecision(api, "/decision/fb/test/p", `{"facts": {"n": 1}}`)
	s.Equal(http.StatusOK, rec.Code, rec.Body.String())
}

// An imported policy's wrongly typed `with` fact fails the whole request with
// one 400 problem document, like a caller's wrongly typed fact (#147, user
// decision 11): for the policy and for the importing rule alone.
func (s *APITestSuite) TestDecisionImportedWronglyTypedFactIs400() {
	api := s.factPackAPI(`namespace fb/test

policy target {
  fact n?: number
  rule ok = { yield true }
  export decision of ok
}

policy p {
  rule fine = { yield true }
  rule viaImport = import decision ok from fb/test/target with n as "x"
  export decision of fine
  export decision of viaImport
}
`)
	for _, path := range []string{"/decision/fb/test/p", "/decision/fb/test/p/viaImport"} {
		rec := s.postDecision(api, path, `{"facts": {}}`)
		s.Require().Equal(http.StatusBadRequest, rec.Code, path+" "+rec.Body.String())
		s.requireProblem(http.StatusBadRequest, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "imported policy fb/test/target: fact 'n'", "is not a number")
		s.NotContains(rec.Body.String(), `"decisions"`)
	}

	// the importing policy's other rule alone is unaffected
	rec := s.postDecision(api, "/decision/fb/test/p/fine", `{"facts": {}}`)
	s.Equal(http.StatusOK, rec.Code, rec.Body.String())
}

const importedFactAPIPolicy = `namespace fb/test

policy target {
  fact n?: number
  fact req: number
  rule ok = { yield req == 1 }
  rule boom = { yield 1 / 0 }
  export decision of ok
  export decision of boom
}

policy nullWith {
  rule viaImport = import decision ok from fb/test/target with n as null with req as 1
  export decision of viaImport
}

policy missingWith {
  rule fine = { yield true }
  rule viaImport = import decision ok from fb/test/target with n as 1
  export decision of fine
  export decision of viaImport
}

policy bodyFails {
  rule fine = { yield true }
  rule viaImport = import decision boom from fb/test/target with req as 1
  export decision of fine
  export decision of viaImport
}

policy mid {
  fact m?: number
  rule ok = import decision ok from fb/test/target with req as 1 with n as "x"
  export decision of ok
}

policy top {
  rule viaMid = import decision ok from fb/test/mid
  export decision of viaMid
}
`

// A null `with` value for a non-nullable fact is one 400, and the problem
// document names the imported policy and carries no decisions.
func (s *APITestSuite) TestDecisionImportedNullFactIs400() {
	api := s.factPackAPI(importedFactAPIPolicy)
	for _, path := range []string{"/decision/fb/test/nullWith", "/decision/fb/test/nullWith/viaImport"} {
		rec := s.postDecision(api, path, `{"facts": {}}`)
		s.Require().Equal(http.StatusBadRequest, rec.Code, path+" "+rec.Body.String())
		s.requireProblem(http.StatusBadRequest, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "imported policy fb/test/target", "fact 'n'", "cannot be null")
		s.NotContains(rec.Body.String(), `"decisions"`)
	}
}

// A missing required `with` fact is one 400, like a caller's missing required
// fact (#147, confirmed by the user as an extension of decisions 2 and 11): for the
// policy and for the importing rule alone.
func (s *APITestSuite) TestDecisionImportedMissingFactIs400() {
	api := s.factPackAPI(importedFactAPIPolicy)
	for _, path := range []string{"/decision/fb/test/missingWith", "/decision/fb/test/missingWith/viaImport"} {
		rec := s.postDecision(api, path, `{"facts": {}}`)
		s.Require().Equal(http.StatusBadRequest, rec.Code, path+" "+rec.Body.String())
		s.requireProblem(http.StatusBadRequest, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "imported policy fb/test/target", "required fact not found: req")
		s.NotContains(rec.Body.String(), `"decisions"`)
	}
}

// A failure in the imported rule's body stays a per-rule error: a 207 where
// the other rule still has its result.
func (s *APITestSuite) TestDecisionImportedBodyFailureStaysPerRule() {
	api := s.factPackAPI(importedFactAPIPolicy)
	rec := s.postDecision(api, "/decision/fb/test/bodyFails", `{"facts": {}}`)
	s.Require().Equal(http.StatusMultiStatus, rec.Code, rec.Body.String())
	decisions := s.decisionsWithErrors(rec.Body.Bytes())
	s.Require().Len(decisions, 2)
	s.Nil(decisions["fine"])
	s.Require().NotNil(decisions["viaImport"])
}

// Two importing rules hitting different `with` fact errors: the 400 names the
// earliest declared rule's error every time, whatever order the rules finish.
func (s *APITestSuite) TestDecisionImportedFactErrorIsDeterministic() {
	api := s.factPackAPI(importedFactAPIPolicy + `
policy two {
  rule second = import decision ok from fb/test/target with req as "y"
  rule first = import decision ok from fb/test/other with o as "x"
  export decision of first
  export decision of second
}

policy other {
  fact o: number
  rule ok = { yield o == 1 }
  export decision of ok
}
`)
	for range 50 {
		rec := s.postDecision(api, "/decision/fb/test/two", `{"facts": {}}`)
		s.Require().Equal(http.StatusBadRequest, rec.Code, rec.Body.String())
		s.requireProblem(http.StatusBadRequest, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "imported policy fb/test/target", "fact 'req'")
	}
}

// A wrongly typed `with` fact two imports deep is also one 400.
func (s *APITestSuite) TestDecisionTransitiveImportedWronglyTypedFactIs400() {
	api := s.factPackAPI(importedFactAPIPolicy)
	rec := s.postDecision(api, "/decision/fb/test/top", `{"facts": {}}`)
	s.Require().Equal(http.StatusBadRequest, rec.Code, rec.Body.String())
	s.requireProblem(http.StatusBadRequest, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "imported policy fb/test/target", "fact 'n'", "is not a number")
	s.NotContains(rec.Body.String(), `"decisions"`)
}
