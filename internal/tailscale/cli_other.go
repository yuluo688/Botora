//go:build !windows

package tailscale

import "os/exec"

func configureCLIProcess(*exec.Cmd) {}
