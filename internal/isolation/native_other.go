//go:build !linux

package isolation

import (
	"errors"
	"os/exec"
)

// RunTrampolineIfNeeded is a no-op on non-Linux platforms.
func RunTrampolineIfNeeded() {}

func newNativeBackend() Backend {
	return &unavailableBackend{name: "native", reason: "Linux required"}
}

// unavailableBackend is a Backend that always reports itself as unavailable.
type unavailableBackend struct {
	name   string
	reason string
}

func (u *unavailableBackend) Name() string                        { return u.name }
func (u *unavailableBackend) Available() error                    { return errors.New(u.reason) }
func (u *unavailableBackend) Prepare(_ *exec.Cmd, _ Options) error { return errors.New(u.reason) }
