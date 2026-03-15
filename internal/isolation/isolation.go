// Package isolation provides pluggable process-isolation backends for forge.
//
// Backend selection order (mode "auto"):
//  1. BwrapBackend  — bubblewrap binary, if installed
//  2. NativeBackend — Linux namespaces + Landlock + seccomp (pure Go, no root)
//  3. NoneBackend   — no isolation (fallback / non-Linux)
package isolation

import (
	"os/exec"
	"runtime"
)

// Backend is the isolation strategy for spawning a child MCP server process.
type Backend interface {
	// Prepare configures cmd before cmd.Start() is called.
	// It may wrap the command entirely (bwrap) or set SysProcAttr / env vars.
	Prepare(cmd *exec.Cmd, opts Options) error

	// Name returns a human-readable identifier used in logs.
	Name() string

	// Available returns nil if this backend can be used on this system.
	Available() error
}

// Options controls what the sandboxed process is allowed to do.
type Options struct {
	// InstallPath is the server's installation directory.
	// The sandbox grants read access to this path.
	InstallPath string

	// IsolateNetwork applies a network namespace (CLONE_NEWNET) so the child
	// has no network interfaces. Set true only for servers that need no
	// external connectivity. Most MCP servers require network access
	// (database clients, API integrations) so this defaults to false.
	IsolateNetwork bool
}

// SelectBackend returns the best available Backend for the given mode.
// mode: "auto" | "native" | "bwrap" | "none"
func SelectBackend(mode string) Backend {
	for _, b := range candidates(mode) {
		if b.Available() == nil {
			return b
		}
	}
	return &NoneBackend{}
}

func candidates(mode string) []Backend {
	switch mode {
	case "none":
		return []Backend{&NoneBackend{}}
	case "native":
		return []Backend{newNativeBackend()}
	case "bwrap":
		return []Backend{&BwrapBackend{}}
	default: // "auto"
		if runtime.GOOS != "linux" {
			return []Backend{&NoneBackend{}}
		}
		return []Backend{
			&BwrapBackend{},
			newNativeBackend(),
			&NoneBackend{},
		}
	}
}
