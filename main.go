package main

import (
	"github.com/tekikaito/forge/cmd"
	"github.com/tekikaito/forge/internal/isolation"
)

func main() {
	// Must be checked before cobra runs: if this process was launched as a
	// sandbox trampoline by the native isolation backend, apply Landlock +
	// seccomp and exec the real MCP server. On a normal forge invocation this
	// returns immediately.
	isolation.RunTrampolineIfNeeded()

	cmd.Execute()
}
