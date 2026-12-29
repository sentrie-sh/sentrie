// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// POST /decision/ reaches a rule whose path is also a namespace, and answers
// 404 for a path that goes on after the rule (#346).
func (s *APITestSuite) TestDecisionPathResolvesByPosition() {
	api := s.packAPI(map[string]string{
		"1.sentrie": "namespace a\npolicy b {\n  rule c = \"rule c\"\n  export decision of c\n}\n",
		"2.sentrie": "namespace a/b/c\npolicy z {\n  rule r = \"rule r\"\n  export decision of r\n}\n",
	})
	for path, want := range map[string]string{"a/b/c": "rule c", "a/b/c/z": "rule r", "a/b/c/z/r": "rule r"} {
		rec := s.postDecision(api, "/decision/"+path, `{"facts": {}}`)
		s.Equal(http.StatusOK, rec.Code, path)
		s.Contains(rec.Body.String(), want, path)
	}
	rec := s.postDecision(api, "/decision/a/b/c/z/r/extra", `{"facts": {}}`)
	s.Equal(http.StatusNotFound, rec.Code)
	s.requireProblem(http.StatusNotFound, rec.Body.Bytes(), rec.Header().Get("Content-Type"), "policy: a/b/c/z/r/extra: not found")
}
