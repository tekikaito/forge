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
		header.Printf("%-24s  %-8s  %-8s  %s\n", "NAME", "RUNTIME", "ENABLED", "SOURCE")
		fmt.Println(repeatStr("─", 80))

		for _, s := range cfg.Servers {
			enabled := red.Sprint("✗")
			if s.Enabled {
				enabled = green.Sprint("✓")
			}

			source := s.Source
			if len(source) > 40 {
				source = source[:37] + "..."
			}

			fmt.Printf("%-24s  %-8s  %-8s  %s\n",
				s.Name,
				s.Runtime,
				enabled,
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
