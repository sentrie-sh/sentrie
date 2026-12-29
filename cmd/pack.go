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
	"slices"
	"strings"

	"github.com/binaek/cling"
)

func addPackCmd(cli *cling.CLI) {
	cli.WithCommand(
		cling.NewCommand("pack", packCmd).
			WithDescription("Work with a pack as a whole: sentrie pack describe").
			WithChildCommand(
				cling.NewCommand("describe", packDescribeCmd).
					WithDescription("Report the structure of a pack, or of one item in it, without evaluating it: sentrie pack describe [<fqn>] [--kind <kind>] [--pack-location <dir>] [--format text|json]").
					WithLongDescription(packDescribeLongDescription).
					WithFlag(cling.
						NewStringCmdInput("pack-location").
						WithDefault(".").
						WithDescription("Pack directory to load").
						AsFlag(),
					).
					WithArgument(cling.
						NewStringCmdInput("fqn").
						WithDefault("").
						WithDescription("The namespace, policy, rule, shape or derive to report; the whole pack when left out").
						AsArgument(),
					).
					WithFlag(cling.
						NewStringCmdInput("kind").
						WithDefault("").
						WithDescription("Which item to report when the FQN names more than one: namespace, policy, rule, shape or derive").
						AsFlag(),
					).
					WithFlag(cling.
						NewStringCmdInput("format").
						WithDefault("text").
						WithDescription("Output format: text or json").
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

With an FQN it reports one namespace, policy, rule, shape or derive. When the
FQN names more than one item, --kind chooses. Put --skip-engine-check after the
FQN: the CLI reads the word after a flag as its value.

--format json prints a document with a published schema:
https://raw.githubusercontent.com/sentrie-sh/sentrie/main/cmd/pack_describe.schema.json
It is identical for the same pack on any machine.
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
	FQN             string `cling-name:"fqn"`
	Kind            string `cling-name:"kind"`
	PackLocation    string `cling-name:"pack-location"`
	Format          string `cling-name:"format"`
	SkipEngineCheck bool   `cling-name:"skip-engine-check"`
}

func packDescribeCmd(ctx context.Context, args []string) error {
	fqn, err := describeTarget(args)
	if err != nil {
		return err
	}
	input := packDescribeCmdArgs{}
	if err := cling.Hydrate(ctx, args, &input); err != nil {
		return err
	}
	if input.Kind != "" && !slices.Contains(itemKinds, input.Kind) {
		return fmt.Errorf("unknown --kind %q: use one of %s", input.Kind, strings.Join(itemKinds, ", "))
	}
	if input.Kind != "" && fqn == "" {
		return errors.New("--kind needs an FQN, as in sentrie pack describe a/b/c --kind " + input.Kind)
	}
	if input.Format != "text" && input.Format != "json" {
		return fmt.Errorf("unknown --format %q: use text or json", input.Format)
	}

	idx, err := validatePack(ctx, os.Stderr, input.PackLocation, "", input.SkipEngineCheck)
	if err != nil {
		return err
	}
	if fqn != "" {
		doc, err := describeItem(ctx, idx, fqn, input.Kind)
		if err != nil {
			return err
		}
		if input.Format == "json" {
			return writeDescriptionJSON(os.Stdout, doc)
		}
		return writeItemText(os.Stdout, doc)
	}
	doc, err := describePack(idx)
	if err != nil {
		return err
	}
	if input.Format == "json" {
		return writeDescriptionJSON(os.Stdout, doc)
	}
	return writePackText(os.Stdout, doc)
}

func writeDescriptionJSON(w io.Writer, doc any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false) // keep ">=0.0.5" readable
	return enc.Encode(doc)
}
