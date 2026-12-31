// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
)

// answersPolicy has one exported rule, one that is not, and a policy whose
// rule imports the unexported one.
const answersPolicy = `namespace da/test

policy p {
  rule open = { yield true }
  rule hidden = { yield true }
  export decision of open
}

policy importer {
  rule fine = { yield true }
  rule viaImport = import decision hidden from da/test/p
  export decision of fine
  export decision of viaImport
}
`

func (s *APITestSuite) serveRoutes(api *HTTPAPI, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	api.routes().ServeHTTP(rec, req)
	return rec
}

func (s *APITestSuite) TestDecisionPreflight() {
	api := s.rulePackAPI(answersPolicy, nil)
	for _, path := range []string{"/decision/da/test/p/open", "/decision/no/such/rule", "/decision/"} {
		req := httptest.NewRequest(http.MethodOptions, path, nil)
		req.Header.Set("Origin", "https://example.test")
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		rec := s.serveRoutes(api, req)

		s.Equal(http.StatusOK, rec.Code, path)
		s.Empty(rec.Body.String(), path)
		s.Equal("*", rec.Header().Get("Access-Control-Allow-Origin"), path)
		s.Contains(rec.Header().Get("Access-Control-Allow-Methods"), http.MethodPost, path)
		s.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Content-Type", path)
	}
}

func (s *APITestSuite) TestDecisionWrongMethod() {
	api := s.rulePackAPI(answersPolicy, nil)
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
		for _, path := range []string{"/decision/da/test/p/open", "/decision/"} {
			name := method + " " + path
			rec := s.serveRoutes(api, httptest.NewRequest(method, path, nil))

			s.Require().Equal(http.StatusMethodNotAllowed, rec.Code, name)
			s.Equal("POST, OPTIONS", rec.Header().Get("Allow"), name)
			s.Equal("application/problem+json", rec.Header().Get("Content-Type"), name)
			s.Equal("*", rec.Header().Get("Access-Control-Allow-Origin"), name)
			// The recorder keeps a HEAD body, which a real server would drop.
			body := s.decodeJSON(rec)
			s.EqualValues(http.StatusMethodNotAllowed, body["status"], name)
			s.NotEmpty(body["instance"], name)
		}
	}
}

// A rule that is not exported must not be told apart from one that is absent.
func (s *APITestSuite) TestDecisionUnexportedRuleLooksMissing() {
	api := s.rulePackAPI(answersPolicy, nil)

	// answer is the whole response with the parts that always differ replaced.
	answer := func(rule, body string) (int, http.Header, map[string]any) {
		rec := s.postDecision(api, "/decision/da/test/p/"+rule, body)
		s.NotContains(rec.Body.String(), "exported", rule)
		got := s.decodeJSON(rec)
		s.Equal("rule: da/test/p/"+rule+": not found", got["detail"], rule)
		s.NotEmpty(got["instance"], rule)
		got["detail"] = strings.ReplaceAll(got["detail"].(string), rule, "RULE")
		delete(got, "instance")
		delete(got, "timestamp")
		return rec.Code, rec.Header(), got
	}

	for name, body := range map[string]string{
		"valid body":     `{"facts": {}}`,
		"invalid JSON":   "not json",
		"over the limit": strings.Repeat(" ", int(DefaultMaxBodyBytes)+1),
	} {
		code, header, problem := answer("absent", body)
		s.Equal(http.StatusNotFound, code, name)
		s.Equal("Invalid Path", problem["title"], name)

		hiddenCode, hiddenHeader, hiddenProblem := answer("hidden", body)
		s.Equal(code, hiddenCode, name)
		s.Equal(header, hiddenHeader, name)
		s.Equal(problem, hiddenProblem, name)
	}
}

// The unexported rule behind an import is a fault of the pack, not a 404.
func (s *APITestSuite) TestDecisionImportOfUnexportedRuleIsServerError() {
	api := s.rulePackAPI(answersPolicy, nil)

	rec := s.postDecision(api, "/decision/da/test/importer/viaImport", `{"facts": {}}`)
	s.Require().Equal(http.StatusInternalServerError, rec.Code, rec.Body.String())
	s.Equal("Evaluation Failed", s.decodeJSON(rec)["title"])

	rec = s.postDecision(api, "/decision/da/test/importer", `{"facts": {}}`)
	s.Require().Equal(http.StatusMultiStatus, rec.Code, rec.Body.String())
	decisions := s.decisionsWithErrors(rec.Body.Bytes())
	s.Require().Len(decisions, 2)
	s.Nil(decisions["fine"])
	s.Require().NotNil(decisions["viaImport"])
	s.Equal("Evaluation Failed", decisions["viaImport"].Title)
	s.Equal(http.StatusInternalServerError, decisions["viaImport"].Status)
}

// The method-less decision route leaves the health routes to the mux.
func (s *APITestSuite) TestRoutesKeepHealthMethods() {
	api := s.rulePackAPI(answersPolicy, nil)

	rec := s.serveRoutes(api, httptest.NewRequest(http.MethodGet, "/health", nil))
	s.Equal(http.StatusOK, rec.Code)

	for _, method := range []string{http.MethodPost, http.MethodOptions, http.MethodPut} {
		for _, path := range []string{"/health", "/health/deep"} {
			name := method + " " + path
			rec := s.serveRoutes(api, httptest.NewRequest(method, path, nil))

			s.Equal(http.StatusMethodNotAllowed, rec.Code, name)
			s.True(strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain"), name)
			s.Equal("GET, HEAD", rec.Header().Get("Allow"), name)
			s.Empty(rec.Header().Get("Access-Control-Allow-Origin"), name)
		}
	}
}
