package cmd

import (
	"fmt"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tekikaito/forge/internal/config"
)

var secretCmd = &cobra.Command{
	Use:   "secret",
	Short: "Manage secrets injected into MCP server environments",
}

var secretSetCmd = &cobra.Command{
	Use:   "set <KEY> <VALUE>",
	Short: "Store a secret",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		key, value := args[0], args[1]
		if err := config.SetSecret(key, value); err != nil {
			return err
		}
		color.New(color.FgGreen).Printf("✓ Secret %q stored.\n", key)
		return nil
	},
}

var secretListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all stored secret keys (values are not shown)",
	RunE: func(cmd *cobra.Command, args []string) error {
		keys, err := config.ListSecretKeys()
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			fmt.Println("No secrets stored yet.")
			fmt.Printf("Use %s to add one.\n", color.CyanString("forge secret set KEY VALUE"))
			return nil
		}
		bold := color.New(color.Bold)
		bold.Println("Stored secrets:")
		for _, k := range keys {
			fmt.Printf("  • %s\n", k)
		}
		return nil
	},
}

var secretDeleteCmd = &cobra.Command{
	Use:     "delete <KEY>",
	Aliases: []string{"rm", "remove"},
	Short:   "Delete a stored secret",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		key := args[0]
		if err := config.DeleteSecret(key); err != nil {
			return err
		}
		color.New(color.FgGreen).Printf("✓ Secret %q deleted.\n", key)
		return nil
	},
}

func init() {
	secretCmd.AddCommand(secretSetCmd)
	secretCmd.AddCommand(secretListCmd)
	secretCmd.AddCommand(secretDeleteCmd)
}
