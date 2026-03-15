package cmd

import (
	"fmt"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tekikaito/forge/internal/config"
)

var enableCmd = &cobra.Command{
	Use:   "enable <name>",
	Short: "Enable a configured server",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return setEnabled(args[0], true)
	},
}

var disableCmd = &cobra.Command{
	Use:   "disable <name>",
	Short: "Disable a configured server (keeps it configured, stops it from starting)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return setEnabled(args[0], false)
	},
}

func setEnabled(name string, enabled bool) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	for i, s := range cfg.Servers {
		if s.Name == name {
			if s.Enabled == enabled {
				state := "enabled"
				if !enabled {
					state = "disabled"
				}
				fmt.Printf("Server %q is already %s.\n", name, state)
				return nil
			}
			cfg.Servers[i].Enabled = enabled
			if err := config.Save(cfg); err != nil {
				return fmt.Errorf("save config: %w", err)
			}
			green := color.New(color.FgGreen, color.Bold)
			if enabled {
				green.Printf("✓ Server %q enabled.\n", name)
				fmt.Printf("Run %s to apply.\n", color.CyanString("forge up"))
			} else {
				color.New(color.FgYellow, color.Bold).Printf("✓ Server %q disabled.\n", name)
				fmt.Printf("Run %s to apply.\n", color.CyanString("forge up"))
			}
			return nil
		}
	}

	return fmt.Errorf("server %q not found — use %s to see configured servers",
		name, color.CyanString("forge list"))
}
