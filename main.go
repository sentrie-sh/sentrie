// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/google/uuid"
	"github.com/sentrie-sh/sentrie/cmd"
	"github.com/sentrie-sh/sentrie/constants"
	vers "github.com/sentrie-sh/sentrie/version"
)

// these values are overridden at build time using -ldflags
// Example: -ldflags "-X main.version=v1.0.0 -X main.builtBy=make"
//
//nolint:gochecknoglobals
var (
	version   = ""
	commit    = ""
	treeState = ""
	date      = ""
	builtBy   = ""
)

var versionOnce = sync.OnceValue(func() vers.Info {
	return vers.GetVersionInfo(
		vers.WithAppDetails("Sentrie", "Extensible policy evaluation engine", website),
		vers.WithASCIIName(asciiArt),
		func(i *vers.Info) {
			if version != "" {
				i.GitVersion = version
			}
			if commit != "" {
				i.GitCommit = commit
			}
			if treeState != "" {
				i.GitTreeState = treeState
			}
			if date != "" {
				i.BuildDate = date
			}
			if builtBy != "" {
				i.BuiltBy = builtBy
			}
		},
	)
})

func main() {
	ctx := context.Background()

	// SIGTERM is what Docker, Kubernetes and systemd send; SIGKILL cannot be
	// caught, so it is not listed (#117). syscall.SIGTERM exists on Windows too.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	// After the first signal restore the default behaviour, so a second signal
	// during a slow graceful shutdown terminates the process at once.
	go func() {
		<-ctx.Done()
		stop()
	}()

	// set an exit code
	exitCode := 0

	cmd.SetEngineVersion(versionOnce().GitVersion)
	vers := versionOnce().String()
	logger := setupDefaultLogger(vers)
	slog.SetDefault(logger)

	cli := cmd.Setup(ctx, vers)
	if err := cmd.Execute(ctx, cli, os.Args); err != nil {
		// On stderr, so stdout stays parseable: exec --output json prints every
		// rule's result and still fails when a rule failed (#143).
		fmt.Fprintf(os.Stderr, "Error: %s\n", cmd.Printable(err.Error()))
		exitCode = 1
	}
	os.Exit(exitCode)
}

func setupDefaultLogger(version string) *slog.Logger {
	logLevel := slog.LevelVar{}

	if _, ok := os.LookupEnv(constants.EnvDebug); ok {
		// force debug log if we are running in DEBUG mode
		_ = os.Setenv(constants.EnvLogLevel, "DEBUG")
	}

	// set log level from env
	switch strings.ToUpper(os.Getenv(constants.EnvLogLevel)) { // DEBUG, INFO, WARN, ERROR
	case "DEBUG":
		logLevel.Set(slog.LevelDebug)
	case "INFO":
		logLevel.Set(slog.LevelInfo)
	case "WARN":
		logLevel.Set(slog.LevelWarn)
	case "ERROR":
		logLevel.Set(slog.LevelError)
	default:
		logLevel.Set(slog.LevelInfo)
	}

	attrs := []slog.Attr{
		slog.String("version", version),

		// generate a unique instance id - so that we may track logs from a separate instances (if at all)
		slog.String("instance", uuid.NewString()),
	}
	if _, ok := os.LookupEnv(constants.EnvDebug); ok {
		attrs = append(
			attrs,
			slog.Bool("debug", true),
			slog.Any("args", os.Args),
		)
		if exec, err := os.Executable(); err == nil {
			attrs = append(attrs, slog.String("executable", exec))
		}
	}

	logHandler := slog.NewJSONHandler(cmd.JSONWriter(os.Stdout), &slog.HandlerOptions{
		AddSource: true,
		Level:     &logLevel,
	}).WithAttrs(attrs)

	logger := slog.New(logHandler)

	return logger
}

const website = "https://sentrie.sh"

//go:embed art.txt
var asciiArt string
