package cmd

import (
	"fmt"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tekikaito/forge/internal/registry"
)

var searchLocal bool

var searchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Search the Smithery registry for MCP servers",
	Long: `Search queries the Smithery registry (smithery.ai) and displays matching servers.

By default shows all servers. Use --local to filter to servers that run
on your machine (no cloud dependency).

Examples:
  forge search postgres
  forge search slack --local
  forge search filesystem`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		query := args[0]

		var remoteOnly *bool
		if searchLocal {
			f := false
			remoteOnly = &f
		}

		results, err := registry.Search(query, 15, remoteOnly)
		if err != nil {
			return fmt.Errorf("search failed: %w\n\nCheck your internet connection or visit https://smithery.ai", err)
		}

		if len(results.Servers) == 0 {
			fmt.Printf("No servers found for %q\n", query)
			return nil
		}

		bold := color.New(color.Bold)
		green := color.New(color.FgGreen)
		blue := color.New(color.FgCyan)
		dim := color.New(color.Faint)

		bold.Printf("Found %d result(s) for %q (page 1 of %d)\n\n",
			results.Pagination.TotalCount, query, results.Pagination.TotalPages)

		for _, s := range results.Servers {
			// Name line.
			nameStr := blue.Sprint(s.QualifiedName)
			if s.Verified {
				nameStr += " " + green.Sprint("✓")
			}
			if s.Remote {
				nameStr += " " + dim.Sprint("[remote]")
			} else {
				nameStr += " " + dim.Sprint("[local]")
			}
			fmt.Printf("  %s\n", nameStr)

			// Description (truncated).
			desc := s.Description
			if len(desc) > 80 {
				desc = desc[:77] + "..."
			}
			// Only first line.
			if idx := strings.IndexByte(desc, '\n'); idx >= 0 {
				desc = desc[:idx]
			}
			fmt.Printf("  %s\n", desc)
			fmt.Printf("  %s uses  %s\n\n",
				dim.Sprintf("%d", s.UseCount),
				dim.Sprint("forge add "+s.QualifiedName),
			)
		}

		fmt.Printf("Total: %d servers. ", results.Pagination.TotalCount)
		fmt.Printf("More at %s\n", color.CyanString("https://smithery.ai"))
		return nil
	},
}

func init() {
	searchCmd.Flags().BoolVar(&searchLocal, "local", false, "Only show locally-runnable servers (no cloud dependency)")
}
