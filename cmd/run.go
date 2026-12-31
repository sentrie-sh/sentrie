// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/binaek/cling"
	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/capabilities"
	"github.com/sentrie-sh/sentrie/constants"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/pack"
	"github.com/sentrie-sh/sentrie/ports"
	"github.com/sentrie-sh/sentrie/runfile"
	"github.com/sentrie-sh/sentrie/runtime"
	"github.com/sentrie-sh/sentrie/xerr"
)

const (
	runFlagName             = "run"
	dataFileFlagName        = "data-file"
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

// dataFileFlag is the --data-file flag shared by exec and bench.
func dataFileFlag() cling.CmdFlag {
	return cling.
		NewStringCmdInput(dataFileFlagName).
		WithDefault("").
		WithDescription("JSON file with values for data declarations, by full name; used instead of their defaults and binds").
		AsFlag()
}

// checkGrantFlags fails when --run, --data-file or --dev-capabilities is
// repeated, or one of the first two is given without a value. cling silently
// keeps the first of a repeated flag, and an empty --run, as from an unset
// variable in a script, would drop the runfile the operator meant: either way
// the pack could run, or pass validate, under a wider grant than the command
// line says. An empty --data-file would likewise evaluate other data. args are
// the action's: its positionals, then every flag given as --name=value.
func checkGrantFlags(args []string) error {
	seen := map[string]bool{}
	for _, arg := range args {
		name, value, _ := strings.Cut(arg, "=")
		if name != "--"+runFlagName && name != "--"+dataFileFlagName && name != "--"+devCapabilitiesFlagName {
			continue
		}
		if seen[name] {
			return fmt.Errorf("%s is given more than once", name)
		}
		seen[name] = true
		if name == "--"+runFlagName && value == "" {
			return fmt.Errorf("%s needs a file; leave it out to use %s", name, constants.EnvRun)
		}
		if name == "--"+dataFileFlagName && value == "" {
			return fmt.Errorf("%s needs a file", name)
		}
	}
	return nil
}

// loadRunfile loads the runfile named by the --run flag, or by SENTRIE_RUN when
// the flag is absent. It returns nil when neither names one.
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

// resolveRunfile returns how to run a pack that is about to be evaluated. It is
// never nil: with neither a runfile nor dev, it grants nothing. dev wins over
// the runfile's lists, but the runfile must still load, and its ports and its
// deterministic_js, which grants nothing, still apply.
func resolveRunfile(runFlag string, dev bool, stderr io.Writer) (*runfile.Runfile, error) {
	rf, err := loadRunfile(runFlag)
	if err != nil {
		return nil, err
	}
	if rf == nil {
		rf = &runfile.Runfile{Capabilities: &capabilities.Capabilities{}}
	}
	if dev {
		rf.Capabilities.Unrestricted = true
		if _, err := fmt.Fprintf(stderr, "warning: --%s lets the pack use everything it asks for; do not use it in production\n", devCapabilitiesFlagName); err != nil {
			return nil, err
		}
	}
	return rf, nil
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

// checkBinds fails when the runfile feeds data that the pack does not declare,
// and warns about data that its port refreshes too rarely.
func checkBinds(stderr io.Writer, idx *index.Index, rf *runfile.Runfile) error {
	if err := ports.Check(rf, idx); err != nil {
		return err
	}
	for _, warning := range ports.Warnings(rf, idx) {
		if _, err := fmt.Fprintf(stderr, "warning: %s\n", oneLine(warning)); err != nil {
			return err
		}
	}
	return nil
}

// loadDataOnce fills exec's data for a command that evaluates and then exits:
// it waits for every bind, so that a default is used only if the load failed,
// which it warns about. Values from dataFile, "" for none, come first: a bind
// loads only for what the file leaves out. It fails when a declaration ends up
// without a value.
// serve loads in the background instead and starts without a value. validate
// loads nothing, since the pack itself is sound.
func loadDataOnce(ctx context.Context, stderr io.Writer, exec runtime.Executor, rf *runfile.Runfile, dataFile string) error {
	supplied, err := applyDataFile(ctx, exec, dataFile)
	if err != nil {
		return fmt.Errorf("--%s %s: %w", dataFileFlagName, dataFile, err)
	}
	rf = withoutData(rf, supplied)

	var errs []error
	for _, d := range ports.Unfed(rf, exec.Index()) {
		if _, ok := supplied[d.FQN.String()]; ok {
			continue
		}
		errs = append(errs, fmt.Errorf("data '%s' at %s has no value: it declares no default, and no bind in a runfile feeds it", d.FQN, d.Statement.Span()))
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	data, err := ports.New(rf, os.Getenv)
	if err != nil {
		return err
	}
	loadErr := data.LoadOnce(ctx, exec.Data())
	if loadErr == nil {
		return nil
	}
	if ctx.Err() != nil {
		return loadErr
	}
	fed := map[string]bool{}
	for _, b := range rf.Binds {
		for _, name := range b.Data {
			fed[name] = true
		}
	}
	warnings := strings.Split(loadErr.Error(), "\n")
	for _, d := range exec.Data().Status() {
		if !d.Ready {
			errs = append(errs, fmt.Errorf("data '%s' cannot be read: %s", d.Name, d.Problem))
		} else if fed[d.Name] && d.Bind == runtime.DefaultBind {
			warnings = append(warnings, fmt.Sprintf("data '%s' has its default value", d.Name))
		}
	}
	if len(errs) > 0 {
		return errors.Join(append([]error{loadErr}, errs...)...)
	}
	for _, warning := range warnings {
		if _, err := fmt.Fprintf(stderr, "warning: %s\n", oneLine(warning)); err != nil {
			return err
		}
	}
	return nil
}

// applyDataFile gives exec's declarations the values in the file at path and
// returns those values by full name. An empty path supplies nothing.
func applyDataFile(ctx context.Context, exec runtime.Executor, path string) (map[string]box.Value, error) {
	if path == "" {
		return nil, nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Unlike version 1 of the package, this rejects a name that occurs twice.
	var raw map[string]jsontext.Value
	err = json.Unmarshal(content, &raw)
	if mistyped := (*json.SemanticError)(nil); errors.As(err, &mistyped) || (err == nil && raw == nil) {
		return nil, errors.New("must be a JSON object whose keys are full names of data, such as \"acme/authz/teams\"")
	}
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	values := map[string]box.Value{}
	for _, d := range exec.Index().AllData() {
		name := d.FQN.String()
		if value, ok := raw[name]; ok {
			if values[name], err = loader.DecodeDataJSON(value); err != nil {
				return nil, fmt.Errorf("data '%s': %w", name, err)
			}
			delete(raw, name)
		}
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		errs = append(errs, fmt.Errorf("the pack does not declare data '%s'", name))
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return values, exec.Data().Deliver(ctx, runtime.DataDelivery{
		Bind: dataFileFlagName, Version: fmt.Sprintf("sha256:%x", sha256.Sum256(content)), Fixed: true, Values: values,
	})
}

// withoutData returns rf with binds only for data that is not in supplied.
func withoutData(rf *runfile.Runfile, supplied map[string]box.Value) *runfile.Runfile {
	out := *rf
	out.Binds = map[string]*runfile.Bind{}
	for name, b := range rf.Binds {
		left := *b
		left.Data = slices.DeleteFunc(slices.Clone(b.Data), func(data string) bool {
			_, ok := supplied[data]
			return ok
		})
		if len(left.Data) > 0 {
			out.Binds[name] = &left
		}
	}
	return &out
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
		if _, err := fmt.Fprintf(w, "warning: the pack asks for environment variable %q, which is not granted; it reads as undefined\n", name); err != nil {
			return err
		}
	}
	return nil
}
