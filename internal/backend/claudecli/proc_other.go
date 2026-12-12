//go:build !unix

package claudecli

import "os/exec"

// killGroup leaves exec's default in place: the process is killed when the
// context ends.
func killGroup(*exec.Cmd) {}
