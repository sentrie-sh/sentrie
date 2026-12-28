// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/binaek/cling"
)

func addPackCmd(cli *cling.CLI) {
	cli.WithCommand(
		cling.NewCommand("pack", packCmd).
			WithDescription("Work with a pack as a whole: sentrie pack describe").
			WithChildCommand(
				cling.NewCommand("describe", packDescribeCmd).
					WithDescription("Report a pack's structure without evaluating it: sentrie pack describe [--pack-location <dir>] [--format json]").
					WithLongDescription(packDescribeLongDescription).
					WithFlag(cling.
						NewStringCmdInput("pack-location").
						WithDefault(".").
						WithDescription("Pack directory to load").
						AsFlag(),
					).
					WithFlag(cling.
						NewStringCmdInput("format").
						WithDefault("json").
						WithDescription("Output format: json").
						AsFlag(),
					).
					WithFlag(skipEngineCheckFlag()),
			),
	)
}

const packDescribeLongDescription = `Loads the pack, runs the same checks as sentrie validate, and reports what the
pack is, what it requires, and what every namespace and policy in it declares.
It evaluates no rule. An invalid pack exits non-zero and prints nothing on
stdout. Warnings go to stderr, so stdout holds only the report.

The report is a JSON document whose schema is cmd/pack_describe.schema.json.
The document is identical for the same pack on any machine.
`

// packCmd runs for sentrie pack with no subcommand. cling also hands it an
// unknown subcommand, as a positional.
func packCmd(_ context.Context, args []string) error {
	const known = "the subcommands are: describe"
	if len(args) > 0 && !strings.HasPrefix(args[0], "--") {
		return fmt.Errorf("pack has no subcommand %q; %s", args[0], known)
	}
	return errors.New("pack needs a subcommand; " + known)
}

type packDescribeCmdArgs struct {
	PackLocation    string `cling-name:"pack-location"`
	Format          string `cling-name:"format"`
	SkipEngineCheck bool   `cling-name:"skip-engine-check"`
}

func packDescribeCmd(ctx context.Context, args []string) error {
	input := packDescribeCmdArgs{}
	if err := cling.Hydrate(ctx, args, &input); err != nil {
		return err
	}
	// cling binds positionals without complaint, as in validateCmd.
	for _, a := range args {
		if !strings.HasPrefix(a, "--") {
			return fmt.Errorf("pack describe takes no arguments, got %q: it reports the whole pack given by --pack-location", a)
		}
	}
	if input.Format != "json" {
		return fmt.Errorf("unknown --format %q: use json", input.Format)
	}

	idx, err := validatePack(ctx, os.Stderr, input.PackLocation, "", input.SkipEngineCheck)
	if err != nil {
		return err
	}
	doc, err := describePack(idx)
	if err != nil {
		return err
	}
	return writePackJSON(os.Stdout, doc)
}

func writePackJSON(w io.Writer, doc *packDescription) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false) // keep ">=0.0.5" readable
	return enc.Encode(doc)
}
