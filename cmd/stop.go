package cmd

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tekikaito/forge/internal/config"
)

var stopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop the Forge MCP gateway daemon",
	RunE: func(cmd *cobra.Command, args []string) error {
		pidFile := config.PIDFile()
		data, err := os.ReadFile(pidFile)
		if os.IsNotExist(err) {
			color.Yellow("Forge is not running (no PID file found).\n")
			return nil
		}
		if err != nil {
			return fmt.Errorf("read pid file: %w", err)
		}

		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || pid <= 0 {
			os.Remove(pidFile)
			return fmt.Errorf("invalid PID in %s", pidFile)
		}

		proc, err := os.FindProcess(pid)
		if err != nil {
			os.Remove(pidFile)
			return fmt.Errorf("find process %d: %w", pid, err)
		}

		if err := proc.Signal(syscall.SIGTERM); err != nil {
			os.Remove(pidFile)
			color.Yellow("Process %d already stopped.\n", pid)
			return nil
		}

		os.Remove(pidFile)
		color.New(color.FgGreen).Printf("✓ Forge gateway (PID %d) stopped.\n", pid)
		return nil
	},
}
