// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sentrie-sh/sentrie/box"

	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/loader"
	runtimepkg "github.com/sentrie-sh/sentrie/runtime"
)

// The decision endpoint evaluates a policy that reads data loaded once at
// startup, and every request sees the same data.
func (s *APITestSuite) TestHandleDecisionReadsData() {
	ctx := s.T().Context()
	dir := s.T().TempDir()
	files := map[string]string{
		loader.PackFileName: "[schema]\nversion = 1\n\n[pack]\nname = \"apidata\"\nversion = \"0.0.1\"\n",
		"roles.json":        `{"admin": ["read", "write"], "viewer": ["read"]}`,
		"policy.sentrie": `namespace data/api
data roles default "roles.json"
policy p {
  fact user: string
  rule canWrite = "write" in data roles[user]
  export decision of canWrite
}
`,
	}
	for name, content := range files {
		s.Require().NoError(os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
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
	defer func() { _ = exec.Close() }()
	api := NewHTTPAPI(exec)

	for _, tc := range []struct {
		user string
		want bool
	}{{"admin", true}, {"viewer", false}, {"admin", true}} {
		rec := s.postDecision(api, "/decision/data/api/p/canWrite", `{"facts": {"user": "`+tc.user+`"}}`)
		s.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
		var payload struct {
			Decisions []struct {
				Decision struct {
					Value any `json:"Value"`
				} `json:"Decision"`
			} `json:"decisions"`
		}
		s.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &payload), rec.Body.String())
		s.Require().Len(payload.Decisions, 1, rec.Body.String())
		s.Equal(tc.want, payload.Decisions[0].Decision.Value, "user %s", tc.user)
	}
}

// dataAPI builds an API over a pack that holds one source file and n.json.
func (s *APITestSuite) dataAPI(source string) (*HTTPAPI, runtimepkg.Executor, string) {
	ctx := s.T().Context()
	dir := s.T().TempDir()
	files := map[string]string{
		loader.PackFileName: "[schema]\nversion = 1\n\n[pack]\nname = \"apidata\"\nversion = \"0.0.1\"\n",
		"n.json":            `1`,
		"policy.sentrie":    source,
	}
	for name, content := range files {
		s.Require().NoError(os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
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
	return NewHTTPAPI(exec), exec, dir
}

func (s *APITestSuite) TestHandleDecisionWithDataNotReady() {
	api, _, _ := s.dataAPI(`namespace data/api
data later
data here default "n.json"
policy p {
  rule blocked = 2 not in data later
  rule open = data here == 1
  export decision of blocked
  export decision of open
}
`)
	rec := s.postDecision(api, "/decision/data/api/p/blocked", `{"facts": {}}`)
	s.Equal(http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	s.Contains(rec.Body.String(), "data 'data/api/later'")

	rec = s.postDecision(api, "/decision/data/api/p", `{"facts": {}}`)
	s.Require().Equal(http.StatusMultiStatus, rec.Code, rec.Body.String())
	var payload struct {
		Decisions []struct {
			RuleName string         `json:"rule"`
			Decision map[string]any `json:"decision"`
			Error    map[string]any `json:"error"`
		} `json:"decisions"`
	}
	s.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &payload), rec.Body.String())
	s.Require().Len(payload.Decisions, 2, rec.Body.String())
	for _, d := range payload.Decisions {
		if d.RuleName == "open" {
			s.Nil(d.Error, rec.Body.String())
			s.Equal(true, d.Decision["value"], rec.Body.String())
			continue
		}
		s.Require().NotNil(d.Error, rec.Body.String())
		s.EqualValues(http.StatusServiceUnavailable, d.Error["status"], rec.Body.String())
	}
}

func (s *APITestSuite) TestDeepHealthReportsEveryDeclaration() {
	api, exec, dir := s.dataAPI(`namespace data/api
data here default "n.json"
data fed: number max_age "1h"
`)
	deliver := func(bind string, at time.Time) {
		s.Require().NoError(exec.Data().Deliver(context.Background(), runtimepkg.DataDelivery{
			Bind: bind, Version: "v7", At: at, Values: map[string]box.Value{"data/api/fed": box.Number(2)},
		}))
	}
	check := func(code int, wantFed map[string]any) {
		rec := s.getHealth(api, "/health/deep")
		s.Require().Equal(code, rec.Code, rec.Body.String())
		s.NotContains(rec.Body.String(), dir, "the pack path stays off the wire")
		s.NotContains(rec.Body.String(), "n.json", "no file name either")
		body := s.decodeJSON(rec)
		data := body["components"].(map[string]any)["data"].(map[string]any)
		s.Require().Len(data, 2)
		here := data["data/api/here"].(map[string]any)
		s.ElementsMatch([]string{"status", "bind", "version"}, keysOf(here))
		s.Equal("healthy", here["status"])
		s.Equal("default", here["bind"])
		s.Contains(here["version"], "sha256:")
		s.Equal(wantFed, data["data/api/fed"])
		if code == http.StatusOK {
			s.Equal("healthy", body["status"])
			s.Empty(body["errors"])
			return
		}
		s.Equal("unhealthy", body["status"])
		errs := body["errors"].([]any)
		s.Require().Len(errs, 1, rec.Body.String())
		s.Equal("data", errs[0].(map[string]any)["component"])
		s.Contains(rec.Body.String(), "data 'data/api/fed' is not ready")
	}

	check(http.StatusServiceUnavailable, map[string]any{"status": "unhealthy", "error": "it has no value yet"})
	deliver("feed", time.Now())
	check(http.StatusOK, map[string]any{"status": "healthy", "bind": "feed", "version": "v7"})
	// Another bind: within one, an older delivery is dropped.
	deliver("late", time.Now().Add(-2*time.Hour))
	check(http.StatusServiceUnavailable, map[string]any{
		"status": "unhealthy", "bind": "late", "version": "v7", "error": "its value is older than its max_age of 1h",
	})
}
