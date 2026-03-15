package cmd

import (
	"fmt"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tekikaito/forge/internal/config"
)

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List all configured MCP servers",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}

		if len(cfg.Servers) == 0 {
			fmt.Println("No servers configured yet.")
			fmt.Printf("Run %s to add one.\n", color.CyanString("forge add <source>"))
			return nil
		}

		header := color.New(color.Bold)
		green := color.New(color.FgGreen)
		red := color.New(color.FgRed)

		// Print header.
		header.Printf("%-24s  %-9s  %-8s  %-9s  %s\n", "NAME", "RUNTIME", "ENABLED", "CONTEXT", "SOURCE")
		fmt.Println(repeatStr("─", 90))

		for _, s := range cfg.Servers {
			enabled := red.Sprint("✗")
			if s.Enabled {
				enabled = green.Sprint("✓")
			}

			source := s.Source
			if len(source) > 36 {
				source = source[:33] + "..."
			}

			fmt.Printf("%-24s  %-9s  %-8s  %-9s  %s\n",
				s.Name,
				s.Runtime,
				enabled,
				s.EffectiveContext(),
				source,
			)
		}
		return nil
	},
}

func repeatStr(s string, n int) string {
	result := ""
	for i := 0; i < n; i++ {
		result += s
	}
	return result
}
