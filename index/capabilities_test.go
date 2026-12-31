// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"context"
	"errors"
	"strings"

	"github.com/sentrie-sh/sentrie/capabilities"
	"github.com/sentrie-sh/sentrie/xerr"
)

const capabilitiesTestPolicy = `namespace com/ex
policy pol {
  fact started?: number as started default now()
  use { v4 } from @sentrie/uuid as uuid
  use { sha256 } from @sentrie/hash as hash
  use { helper } from "./helper" as local
  use { other } from @local/lib/other as other
  rule shadowed = {
    let count = (x) => { yield 1 }
    yield count(1) > 0
  }
  rule ok = { yield count([1]) > 0 }
  export decision of ok
}`

func (s *IndexTestSuite) TestCheckCapabilitiesNilAndUnrestrictedGrantsAllowEverything() {
	idx := s.indexFromSource("caps.sentrie", capabilitiesTestPolicy)
	s.NoError(idx.CheckCapabilities(s.T().Context(), nil))
	s.NoError(idx.CheckCapabilities(s.T().Context(), &capabilities.Capabilities{Unrestricted: true}))
	s.ErrorIs(idx.CheckCapabilities(s.T().Context(), &capabilities.Capabilities{}), xerr.ErrNotGranted, "an empty grant grants nothing")
}

func (s *IndexTestSuite) TestCheckCapabilitiesReportsEveryDenialWithSpan() {
	idx := s.indexFromSource("caps.sentrie", capabilitiesTestPolicy)
	grant := &capabilities.Capabilities{Builtins: []string{}, Modules: []string{"@sentrie/hash"}, LocalModules: false}
	err := idx.CheckCapabilities(s.T().Context(), grant)
	s.Require().Error(err)
	s.True(errors.Is(err, xerr.ErrNotGranted))
	s.True(errors.Is(err, xerr.ErrIndex))

	lines := strings.Split(err.Error(), "\n")
	s.Require().Len(lines, 5, err.Error())
	s.Contains(lines[0], `caps.sentrie:3:`)
	s.Contains(lines[0], `builtin "now": not granted by the runfile`)
	s.Contains(lines[1], `caps.sentrie:4:`)
	s.Contains(lines[1], `module "@sentrie/uuid"`)
	s.Contains(lines[2], `caps.sentrie:6:`)
	s.Contains(lines[2], `local module "./helper"`)
	s.Contains(lines[3], `caps.sentrie:7:`)
	s.Contains(lines[3], `local module "@local/lib/other"`)
	// count(1) in rule shadowed calls the let named count, not the builtin:
	// the runtime's getTarget resolves a call through a local binding first
	// (#161), so only rule ok's count([1]) needs the grant.
	s.Contains(lines[4], `caps.sentrie:12:`)
	s.Contains(lines[4], `builtin "count"`)
}

func (s *IndexTestSuite) TestCheckCapabilitiesAllowsGrantedUses() {
	idx := s.indexFromSource("caps.sentrie", capabilitiesTestPolicy)
	grant := &capabilities.Capabilities{Builtins: []string{"now", "count"}, Modules: []string{"@sentrie/hash", "@sentrie/uuid"}, LocalModules: true}
	s.NoError(idx.CheckCapabilities(s.T().Context(), grant))
}

func (s *IndexTestSuite) TestCheckCapabilitiesCoversDerivesAndCancellation() {
	idx := s.indexFromSource("caps.sentrie", `namespace com/ex
derive size = (xs: list[number]): number => { yield count(xs) }
policy pol {
  rule ok = { yield size([1]) > 0 }
  export decision of ok
}`)
	err := idx.CheckCapabilities(s.T().Context(), &capabilities.Capabilities{Builtins: []string{}})
	s.Require().Error(err)
	s.Contains(err.Error(), `caps.sentrie:2:`)
	s.Contains(err.Error(), `builtin "count"`)

	ctx, cancel := context.WithCancel(s.T().Context())
	cancel()
	s.Error(idx.CheckCapabilities(ctx, &capabilities.Capabilities{}))
}
