// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package capabilities

func (s *CapabilitiesTestSuite) allows(c *Capabilities) []bool {
	return []bool{c.AllowsBuiltin("count"), c.AllowsModule("@sentrie/hash"), c.AllowsLocalModules(), c.AllowsEnv("HOME")}
}

func (s *CapabilitiesTestSuite) TestWhatEachGrantAllows() {
	all, none := []bool{true, true, true, true}, []bool{false, false, false, false}
	s.Equal(none, s.allows(&Capabilities{}), "the zero grant grants nothing")
	s.Equal(all, s.allows(nil), "a nil grant is not checked")
	s.Equal(all, s.allows(&Capabilities{Unrestricted: true}))
	s.Equal([]bool{true, false, false, false}, s.allows(&Capabilities{Builtins: []string{"count"}}))
	s.Equal([]bool{false, true, false, false}, s.allows(&Capabilities{Modules: []string{"@sentrie/hash"}}))
	s.Equal([]bool{false, false, true, false}, s.allows(&Capabilities{LocalModules: true}))
	s.Equal([]bool{false, false, false, true}, s.allows(&Capabilities{Env: []string{"HOME"}}))

	s.False((*Capabilities)(nil).DeterministicJS())
	s.False((&Capabilities{Unrestricted: true}).DeterministicJS())
	s.True((&Capabilities{Deterministic: true}).DeterministicJS())
}

func (s *CapabilitiesTestSuite) TestValidate() {
	s.NoError((*Capabilities)(nil).Validate())
	s.NoError((&Capabilities{Builtins: []string{"from_a_newer_build"}, Modules: []string{"@sentrie/newer"}}).Validate())
	s.ErrorContains((&Capabilities{Builtins: []string{" "}}).Validate(), "builtins: empty name")
	s.ErrorContains((&Capabilities{Env: []string{""}}).Validate(), "env: empty name")
	for _, module := range []string{"hash", "@sentrie/", "@local/x", ""} {
		s.ErrorContains((&Capabilities{Modules: []string{module}}).Validate(), "must be a full specifier", module)
	}
}
