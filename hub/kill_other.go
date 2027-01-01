//go:build !unix

package hub

import "os/exec"

func killGroup(*exec.Cmd) {}
