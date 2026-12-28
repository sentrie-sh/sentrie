// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/binaek/cling"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/loader"
)

func addValidateCmd(cli *cling.CLI) {
	cli.WithCommand(
		cling.NewCommand("validate", validateCmd).
			WithDescription("Check a pack without evaluating it: sentrie validate [--pack-location <dir>]").
			WithLongDescription(validateLongDescription).
			WithFlag(cling.
				NewStringCmdInput("pack-location").
				WithDefault(".").
				WithDescription("Pack directory to load").
				AsFlag(),
			).
			WithFlag(capabilitiesFlag()).
			WithFlag(skipEngineCheckFlag()),
	)
}

const validateLongDescription = `Loads the pack, indexes every policy and runs the static checks, without
evaluating any rule: parse errors, unknown names, cycles and self-references,
type and shape names, call targets and builtin calls, constraint arguments,
pack data and the capabilities grant. It exits non-zero on the first failing
check and prints nondeterminism warnings on stderr. It takes no arguments and
no facts; use sentrie exec to evaluate a rule.
`

type validateCmdArgs struct {
	PackLocation    string `cling-name:"pack-location"`
	Capabilities    string `cling-name:"capabilities"`
	SkipEngineCheck bool   `cling-name:"skip-engine-check"`
}

func validateCmd(ctx context.Context, args []string) error {
	input := validateCmdArgs{}
	if err := cling.Hydrate(ctx, args, &input); err != nil {
		return err
	}
	// validate used to accept a rule target and facts and ignore both (#155).
	if err := rejectArguments("validate", "checks", args); err != nil {
		return err
	}

	_, err := validatePack(ctx, os.Stderr, input.PackLocation, input.Capabilities, input.SkipEngineCheck)
	return err
}

// rejectArguments fails when a command that works on the whole pack is given
// a positional; does says what the command does with the pack. cling hands the
// action its positionals followed by every flag as --name=value, and binds
// positionals without complaint; a single-dash word such as -x is a positional
// to cling, so only a "--" prefix marks a flag.
func rejectArguments(command, does string, args []string) error {
	for _, a := range args {
		if strings.HasPrefix(a, "--") {
			continue
		}
		if strings.HasPrefix(a, "-") {
			return fmt.Errorf("%s: unknown flag %q: flags take two dashes, as in --pack-location", command, a)
		}
		return fmt.Errorf("%s takes no arguments, got %q: it %s the whole pack given by --pack-location", command, a, does)
	}
	return nil
}

// validatePack loads the pack at location, indexes it and runs every static
// check, without evaluating a rule. Warnings go to stderr. The executor is
// built and closed only for the checks that run with it: the capabilities
// grant and the declared types of the pack's data. An empty capabilitiesPath
// grants everything and compiles no TypeScript.
func validatePack(ctx context.Context, stderr io.Writer, location, capabilitiesPath string, skipEngineCheck bool) (*index.Index, error) {
	pack, err := loader.LoadPack(ctx, location)
	if err != nil {
		return nil, err
	}
	if err := checkEngine(pack, skipEngineCheck, stderr); err != nil {
		return nil, err
	}
	if err := printUnenforcedPermissionWarnings(stderr, pack); err != nil {
		return nil, err
	}

	idx := index.CreateIndex()

	if err := idx.SetPack(ctx, pack); err != nil {
		return nil, err
	}

	programs, err := loader.LoadPrograms(ctx, pack)
	if err != nil {
		return nil, err
	}

	for _, program := range programs {
		if err := idx.AddProgram(ctx, program); err != nil {
			return nil, err
		}
	}

	if err := idx.Validate(ctx); err != nil {
		return nil, err
	}

	exec, err := newGrantedExecutor(ctx, idx, capabilitiesPath)
	if err != nil {
		return nil, err
	}
	if err := exec.Close(); err != nil {
		return nil, err
	}

	if err := printNondeterminismWarnings(ctx, stderr, idx); err != nil {
		return nil, err
	}
	return idx, nil
}
