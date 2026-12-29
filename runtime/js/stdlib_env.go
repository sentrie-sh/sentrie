// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package js

import (
	"context"
	"os"
	"strings"

	"github.com/sentrie-sh/sentrie/pack"
)

// setupEnvStdLib exposes the environment variables that the pack asks for in
// `[permissions] env` and the operator's grant allows.
func (ar *AliasRuntime) setupEnvStdLib(_ context.Context, pack *pack.PackFile) error {
	env := ar.VM.NewObject()

	// range through the os.Environ() and add to env
	for _, kv := range os.Environ() {
		key, value, found := strings.Cut(kv, "=")
		if !found {
			continue // skip malformed environment variables
		}

		if pack != nil && pack.Permissions != nil && pack.Permissions.CheckEnvAccess(key) && ar.grant().AllowsEnv(key) {
			if err := env.Set(key, value); err != nil {
				return err
			}
		}
	}

	if err := ar.VM.Set("env", env); err != nil {
		return err
	}
	return nil
}
