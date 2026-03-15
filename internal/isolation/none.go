package isolation

import "os/exec"

// NoneBackend performs no isolation — current behaviour, always available.
type NoneBackend struct{}

func (n *NoneBackend) Name() string              { return "none" }
func (n *NoneBackend) Available() error          { return nil }
func (n *NoneBackend) Prepare(*exec.Cmd, Options) error { return nil }
