package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "forge",
	Short: "Forge — Local MCP Runtime Manager",
	Long: `Forge is an offline-first, single-binary MCP runtime manager.

It installs MCP servers in isolated runtimes (Python venvs, npm environments),
manages their secrets, and exposes a single local gateway endpoint to your
AI clients (Claude Desktop, Cursor, etc.).

Unlike cloud-based solutions, everything runs on your machine:
  - No data leaves your network
  - Works offline after installation
  - Isolated runtimes prevent dependency conflicts
  - One endpoint for all your MCP servers

GETTING STARTED
  forge search postgres         Search the Smithery registry
  forge add postgres            Install a server by name
  forge add <github-url>        Install from a Git repository
  forge up                      Start the local gateway daemon
  forge list                    View all configured servers

CONNECT TO CLAUDE DESKTOP
  Add to your MCP config:
    { "command": "forge", "args": ["up", "--foreground"] }`,
}

// Execute is the entry point for the CLI.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.AddCommand(addCmd)
	rootCmd.AddCommand(removeCmd)
	rootCmd.AddCommand(listCmd)
	rootCmd.AddCommand(searchCmd)
	rootCmd.AddCommand(upCmd)
	rootCmd.AddCommand(stopCmd)
	rootCmd.AddCommand(secretCmd)
	rootCmd.AddCommand(setSecretCmd)
	rootCmd.AddCommand(enableCmd)
	rootCmd.AddCommand(disableCmd)
}
