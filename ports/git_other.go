// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package ports

import "os/exec"

// killTree does nothing here: the end of cmd's context kills only cmd.
func killTree(*exec.Cmd) {}
