//go:build !windows

package mcp

import "os/exec"

func configureSubprocess(_ *exec.Cmd) {}
