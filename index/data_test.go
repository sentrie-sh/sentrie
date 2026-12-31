// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"fmt"
	"strings"
	"time"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/pack"
	"github.com/sentrie-sh/sentrie/parser"
)

// indexData adds each source to a fresh index that carries the loaded default
// "d.json", and returns the index with the first AddProgram or Validate error.
func (suite *IndexTestSuite) indexData(sources ...string) (*Index, error) {
	p := pack.NewPackFile("data_pack")
	p.DataValues = map[string]box.Value{"d.json": box.FromAny([]any{"a"})}
	idx := CreateIndex()
	suite.Require().NoError(idx.SetPack(suite.ctx, p))
	for i, src := range sources {
		prog, err := parser.NewParserFromString(src, fmt.Sprintf("data%d.sentrie", i)).ParseProgram(suite.ctx)
		suite.Require().NoError(err, src)
		if err := idx.AddProgram(suite.ctx, prog); err != nil {
			return idx, err
		}
	}
	return idx, idx.Validate(suite.ctx)
}

func (suite *IndexTestSuite) TestDataDeclarationIndexed() {
	idx, err := suite.indexData(`namespace a/b
export data later
data later: list[string] default "./d.json" max_age "90m"
data bare
`)
	suite.Require().NoError(err)
	all := idx.AllData()
	suite.Require().Len(all, 2)
	suite.Equal("a/b/bare", all[0].FQN.String())
	suite.Equal("", all[0].DefaultFile())
	suite.Zero(all[0].MaxAge)
	suite.False(all[0].Exported())
	suite.Equal("a/b/later", all[1].FQN.String())
	suite.Equal("d.json", all[1].DefaultFile())
	suite.Equal(90*time.Minute, all[1].MaxAge)
	suite.True(all[1].Exported())
}

func (suite *IndexTestSuite) TestDataNameClashes() {
	others := map[string]string{
		"policy": "policy x {\n  rule r = true\n  export decision of r\n}\n",
		"shape":  "shape x { f: string }\n",
		"derive": "derive x = () => { yield 1 }\n",
		"data":   "data x\n",
	}
	for kind, other := range others {
		for order, body := range map[string]string{"data first": "data x\n" + other, "data second": other + "data x\n"} {
			suite.Run(kind+", "+order, func() {
				_, err := suite.indexData("namespace a\n" + body)
				suite.Require().Error(err)
				suite.Contains(err.Error(), "conflict")
			})
		}
	}

	child := "namespace a/x\nshape S { f: string }\n"
	parent := "namespace a\ndata x\n"
	for order, sources := range map[string][]string{"data first": {parent, child}, "child first": {child, parent}} {
		suite.Run("child namespace, "+order, func() {
			_, err := suite.indexData(sources...)
			suite.Require().Error(err)
			suite.Contains(err.Error(), "conflict")
		})
	}
}

func (suite *IndexTestSuite) TestDataExports() {
	suite.Run("in another file of the namespace", func() {
		_, err := suite.indexData("namespace a\nexport data x\n", "namespace a\ndata x\n",
			"namespace b\nderive f = () => { yield data a/x }\n")
		suite.Require().NoError(err)
	})
	suite.Run("unknown", func() {
		_, err := suite.indexData("namespace a\ndata x\nexport data y\n")
		suite.Require().ErrorContains(err, "cannot export unknown data 'y'")
	})
	suite.Run("twice", func() {
		_, err := suite.indexData("namespace a\ndata x\nexport data x\nexport data x\n")
		suite.Require().ErrorContains(err, "conflict")
	})
}

func (suite *IndexTestSuite) TestDataMaxAgeMustBeAPositiveDuration() {
	for _, age := range []string{"", "30", "soon", "0s", "-1m", "1d"} {
		suite.Run(age, func() {
			_, err := suite.indexData("namespace a\ndata x max_age \"" + age + "\"\n")
			suite.Require().ErrorContains(err, "max_age of data 'x'")
			suite.ErrorContains(err, "must be a positive duration")
		})
	}
}

func (suite *IndexTestSuite) TestDataDefaultNotLoaded() {
	_, err := suite.indexData("namespace a\ndata x default \"other.json\"\n")
	suite.Require().ErrorContains(err, "default of data 'x'")
	suite.ErrorContains(err, "was not loaded with the pack")
}

func (suite *IndexTestSuite) TestDataReadsAcrossNamespaces() {
	const lib = "namespace acme/lib\ndata open\nexport data open\ndata shut\n"
	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{name: "exported", src: "namespace b\nderive f = () => { yield data acme/lib/open }\n"},
		{name: "own unexported by full name", src: "namespace acme/lib\nderive f = () => { yield data acme/lib/shut }\n"},
		{name: "own unexported bare", src: "namespace acme/lib\nderive f = () => { yield data shut }\n"},
		{name: "not exported", src: "namespace b\nderive f = () => { yield data acme/lib/shut }\n", wantErr: "data 'acme/lib/shut' not exported"},
		{name: "child needs the export too", src: "namespace acme/lib/sub\nderive f = () => { yield data acme/lib/shut }\n", wantErr: "not exported"},
		{name: "bare name in another namespace", src: "namespace b\nderive f = () => { yield data open }\n", wantErr: "data 'open' not found"},
		{name: "bare name of the parent", src: "namespace acme/lib/sub\nderive f = () => { yield data open }\n", wantErr: "data 'open' not found"},
		{name: "partial name", src: "namespace acme/other\nderive f = () => { yield data lib/open }\n", wantErr: "data 'lib/open' not found"},
		{name: "unknown namespace", src: "namespace b\nderive f = () => { yield data no/such }\n", wantErr: "data 'no/such' not found"},
	}
	for _, tc := range cases {
		suite.Run(tc.name, func() {
			_, err := suite.indexData(lib, tc.src)
			if tc.wantErr == "" {
				suite.Require().NoError(err)
				return
			}
			suite.Require().ErrorContains(err, tc.wantErr)
		})
	}
}

// Every place an expression can be written is checked at load.
func (suite *IndexTestSuite) TestDataUnresolvedReadsFailAtEverySite() {
	policy := func(body string) string {
		return "namespace a\npolicy p {\n" + body + "\n  rule ok = true\n  export decision of ok\n}\n"
	}
	sites := map[string]string{
		"rule body":        policy("  rule r = data nope"),
		"rule when":        policy("  rule r = when data nope { yield true }"),
		"rule default":     policy("  rule r = default data nope when false { yield true }"),
		"policy let":       policy("  let x = data nope"),
		"block let":        policy("  rule r = {\n    let x = data nope\n    yield true\n  }"),
		"fact default":     policy("  fact f?: number default data nope"),
		"lambda":           policy("  let x = (n: number) => { yield data nope }"),
		"attachment":       "namespace a\npolicy p {\n  rule ok = true\n  export decision of ok\n    attach why as data nope\n}\n",
		"namespace derive": "namespace a\nderive f = () => { yield data nope }\n",
		"policy derive":    policy("  derive f = () => { yield data nope }"),
		"import with":      policy("  fact f?: number\n  rule r = import decision ok from q with f as data nope") + "policy q {\n  fact f?: number\n  rule ok = true\n  export decision of ok\n}\n",
	}
	for name, src := range sites {
		suite.Run(name, func() {
			_, err := suite.indexData(src)
			suite.Require().ErrorContains(err, "data 'nope' not found")
		})
		suite.Run(name+" resolves", func() {
			_, err := suite.indexData(strings.ReplaceAll(src, "data nope", "data yes"), "namespace a\ndata yes\n")
			suite.Require().NoError(err)
		})
	}
}

func (suite *IndexTestSuite) TestDataDerivesMayReadData() {
	_, err := suite.indexData(`namespace a
data x
derive direct = (n: number) => { yield data x }
derive inLambda = () => { yield collect([1], (n: number) => { yield data x }) }
policy p {
  derive local = () => {
    let v = data x
    yield v
  }
  rule r = filter([1], direct)
  export decision of r
}
`)
	suite.Require().NoError(err)
}

// A declaration is not a value by its bare name, and the error says how to
// read it.
func (suite *IndexTestSuite) TestDataBareNameHint() {
	_, err := suite.indexData("namespace a\ndata roles\npolicy p {\n  rule r = roles\n  export decision of r\n}\n")
	suite.Require().ErrorContains(err, "'roles' is a data declaration; read it with 'data roles'")
}

// The static kind of a read is that of its declared type, resolved where it is
// declared, whatever the bundled value or the reader's shapes say.
func (suite *IndexTestSuite) TestDataStaticKindComesFromTheDeclaredType() {
	lib := "namespace lib\nshape T dict[number]\ndata table: T default \"d.json\"\ndata n: number default \"d.json\"\nexport data table\nexport data n\n"
	read := func(expr string) string {
		return "namespace b\nshape T list[number]\npolicy p {\n  rule r = " + expr + "\n  export decision of r\n}\n"
	}

	// d.json holds a list: the declared kinds win.
	_, err := suite.indexData(lib, read("object_keys(data lib/table)"))
	suite.Require().NoError(err)

	_, err = suite.indexData(lib, read("count(data lib/n)"))
	suite.Require().ErrorContains(err, "count")
}

func (suite *IndexTestSuite) TestDataReadsNameTheirSite() {
	idx, err := suite.indexData(`namespace a
data x
derive f = () => { yield data x }
policy p {
  let held = data x
  let used = count(data x)
  rule r = {
    let inner = data x
    yield data x
  }
  export decision of r
}
`)
	suite.Require().NoError(err)
	reads, err := idx.DataReads(suite.ctx)
	suite.Require().NoError(err)
	var got []string
	for _, r := range reads {
		suite.Equal("a/x", r.Data.FQN.String())
		let, site := "", "derive"
		if r.Let != nil {
			let = r.Let.Name
		}
		if r.Derive == nil {
			site = r.Policy.Name
		}
		got = append(got, fmt.Sprintf("%d %s %q", r.At.From.Line, site, let))
	}
	suite.Equal([]string{`3 derive ""`, `5 p "held"`, `6 p ""`, `8 p "inner"`, `9 p ""`}, got)
}

// The declared type is checked even when no default is bound to it.
func (suite *IndexTestSuite) TestDataTypeMustExist() {
	_, err := suite.indexData("namespace a\ndata x: list[Nope]\n")
	suite.Require().ErrorContains(err, "shape 'Nope' not found")
}

// `data tot / n` reads the name `tot/n`, so when `tot` is a declaration the
// error says how to divide it.
func (suite *IndexTestSuite) TestDataDivisionHint() {
	const hint = "to divide, write '(data tot) / ...'"
	src := func(expr string) string {
		return "namespace a\ndata tot: number\npolicy p {\n  let n = 2\n  rule r = " + expr + "\n  export decision of r\n}\n"
	}
	_, err := suite.indexData(src("data tot / n"))
	suite.Require().ErrorContains(err, "data 'tot/n' not found")
	suite.ErrorContains(err, hint)

	_, err = suite.indexData(src("(data tot) / n"))
	suite.Require().NoError(err)

	_, err = suite.indexData(src("data nope / n"))
	suite.Require().ErrorContains(err, "data 'nope/n' not found")
	suite.NotContains(err.Error(), "to divide")
}

// A pipeline repeats its input for each `#`; the read is written once.
func (suite *IndexTestSuite) TestDataReadRepeatedByAPipelineIsListedOnce() {
	idx, err := suite.indexData("namespace a\ndata x\npolicy p {\n  let held = data x |> union([#], [#])\n  rule r = held\n  export decision of r\n}\n")
	suite.Require().NoError(err)
	reads, err := idx.DataReads(suite.ctx)
	suite.Require().NoError(err)
	suite.Len(reads, 1)
}
