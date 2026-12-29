// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/binaek/cling"
	"github.com/sentrie-sh/sentrie/capabilities"
	"github.com/sentrie-sh/sentrie/constants"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/pack"
	"github.com/sentrie-sh/sentrie/runfile"
	"github.com/sentrie-sh/sentrie/runtime"
	"github.com/sentrie-sh/sentrie/xerr"
)

const (
	runFlagName             = "run"
	devCapabilitiesFlagName = "dev-capabilities"
)

// runFlag is the --run flag shared by exec, serve, bench and validate.
func runFlag() cling.CmdFlag {
	return cling.
		NewStringCmdInput(runFlagName).
		WithDefault("").
		WithDescription("Runfile (sentrie.run.toml) saying how to run the pack and what it may use (default: $" + constants.EnvRun + ")").
		AsFlag()
}

// devCapabilitiesFlag is the --dev-capabilities flag shared by exec, serve and
// bench, the commands that evaluate a pack.
func devCapabilitiesFlag() cling.CmdFlag {
	return cling.NewBoolCmdInput(devCapabilitiesFlagName).
		WithDefault(false).
		WithDescription("Let the pack use every builtin, module and environment variable it asks for. For development only: put it after the arguments").
		AsFlag()
}

// loadRunfile loads the runfile named by the --run flag, or by SENTRIE_RUN when
// the flag is empty. It returns nil when neither names one.
func loadRunfile(flag string) (*runfile.Runfile, error) {
	path := flag
	if path == "" {
		path = os.Getenv(constants.EnvRun)
	}
	if path == "" {
		return nil, nil
	}
	return runfile.Load(path)
}

// resolveGrant returns what the operator lets a pack that is about to be
// evaluated use. It is never nil: with neither a runfile nor dev, it grants
// nothing. dev wins over the runfile's lists, but the runfile must still load,
// and its deterministic_js, which grants nothing, still applies.
func resolveGrant(runFlag string, dev bool, stderr io.Writer) (*capabilities.Capabilities, error) {
	rf, err := loadRunfile(runFlag)
	if err != nil {
		return nil, err
	}
	grant := &capabilities.Capabilities{}
	if rf != nil {
		grant = rf.Capabilities
	}
	if dev {
		grant.Unrestricted = true
		if _, err := fmt.Fprintf(stderr, "warning: --%s lets the pack use everything it asks for; do not use it in production\n", devCapabilitiesFlagName); err != nil {
			return nil, err
		}
	}
	return grant, nil
}

// newGrantedExecutor checks the validated index against grant, builds the
// executor with the grant installed, and then checks every static require() in
// the pack's local TypeScript against it. A pack that uses something outside
// the grant therefore fails at load time, naming the offending span or module,
// rather than on the first request that reaches it. A variable the pack asks
// for but the grant leaves out reads as undefined, so it only gets a warning. A
// nil grant checks nothing. opts are passed to NewExecutor.
func newGrantedExecutor(ctx context.Context, stderr io.Writer, idx *index.Index, grant *capabilities.Capabilities, opts ...runtime.NewExecutorOption) (runtime.Executor, error) {
	if err := idx.CheckCapabilities(ctx, grant); err != nil {
		return nil, explainDenial(err)
	}
	if err := printUngrantedEnvWarnings(stderr, idx.Pack, grant); err != nil {
		return nil, err
	}
	exec, err := runtime.NewExecutor(idx, append(opts, runtime.WithCapabilities(grant))...)
	if err != nil {
		return nil, err
	}
	if err := runtime.CheckModuleGrants(exec); err != nil {
		_ = exec.Close()
		return nil, explainDenial(err)
	}
	return exec, nil
}

// explainDenial says how to grant what err reports as not granted.
func explainDenial(err error) error {
	if !errors.Is(err, xerr.ErrNotGranted) {
		return err
	}
	return fmt.Errorf("%w\ngrant it under [capabilities] in a runfile given with --%s or %s; while developing, exec, serve and bench also take --%s",
		err, runFlagName, constants.EnvRun, devCapabilitiesFlagName)
}

func printUngrantedEnvWarnings(w io.Writer, p *pack.PackFile, grant *capabilities.Capabilities) error {
	if p == nil || p.Permissions == nil {
		return nil
	}
	for _, name := range p.Permissions.Env {
		if grant.AllowsEnv(name) {
			continue
		}
		if _, err := fmt.Fprintf(w, "warning: the pack asks for environment variable %q, which the runfile does not grant; it reads as undefined\n", name); err != nil {
			return err
		}
	}
	return nil
}
