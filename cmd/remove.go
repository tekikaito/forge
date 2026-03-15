package cmd

import (
	"fmt"
	"os"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tekikaito/forge/internal/config"
)

var removeFiles bool

var removeCmd = &cobra.Command{
	Use:     "remove <name>",
	Aliases: []string{"rm", "uninstall"},
	Short:   "Remove an MCP server from forge",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]

		cfg, err := config.Load()
		if err != nil {
			return err
		}

		var found *config.ServerConfig
		remaining := cfg.Servers[:0]
		for i := range cfg.Servers {
			if cfg.Servers[i].Name == name {
				found = &cfg.Servers[i]
			} else {
				remaining = append(remaining, cfg.Servers[i])
			}
		}

		if found == nil {
			return fmt.Errorf("server %q not found — run `forge list` to see configured servers", name)
		}

		cfg.Servers = remaining
		if err := config.Save(cfg); err != nil {
			return fmt.Errorf("save config: %w", err)
		}

		if removeFiles && found.InstallPath != "" {
			if err := os.RemoveAll(found.InstallPath); err != nil {
				color.Yellow("Warning: could not remove install directory %s: %v\n", found.InstallPath, err)
			} else {
				fmt.Printf("Removed install directory: %s\n", found.InstallPath)
			}
		}

		color.New(color.FgGreen).Printf("✓ Server %q removed.\n", name)
		if !removeFiles && found.InstallPath != "" {
			color.New(color.Faint).Printf("Install files remain at %s\n", found.InstallPath)
			color.New(color.Faint).Printf("Re-run with --purge to delete them.\n")
		}
		return nil
	},
}

func init() {
	removeCmd.Flags().BoolVar(&removeFiles, "purge", false, "Also delete the server's install directory")
}
