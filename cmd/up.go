package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tekikaito/forge/internal/config"
	"github.com/tekikaito/forge/internal/gateway"
)

var foreground bool

var upCmd = &cobra.Command{
	Use:   "up",
	Short: "Start the Forge MCP gateway",
	Long: `Start starts all configured MCP servers and exposes a unified gateway.

By default the gateway runs as a background daemon. Use --foreground to run
it in the current terminal (required when used as an MCP command).`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if foreground {
			return runForeground()
		}
		return runDaemon()
	},
}

func init() {
	upCmd.Flags().BoolVar(&foreground, "foreground", false, "Run in foreground (blocking)")
}

func runForeground() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	secrets, err := config.LoadSecrets()
	if err != nil {
		return fmt.Errorf("load secrets: %w", err)
	}

	gw := gateway.New(cfg.Servers, secrets, cfg.Isolation.EffectiveMode())
	if err := gw.Start(); err != nil {
		return fmt.Errorf("start gateway: %w", err)
	}
	defer gw.Stop()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	return gw.Run(ctx)
}

func runDaemon() error {
	// Check if already running.
	pidFile := config.PIDFile()
	if data, err := os.ReadFile(pidFile); err == nil {
		pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		if pid > 0 {
			if proc, err := os.FindProcess(pid); err == nil {
				if err := proc.Signal(syscall.Signal(0)); err == nil {
					color.Yellow("Forge is already running (PID %d).\n", pid)
					color.Yellow("Run `forge stop` first.\n")
					return nil
				}
			}
		}
	}

	// Re-launch self with --foreground.
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("get executable path: %w", err)
	}

	child := exec.Command(self, "up", "--foreground")
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	child.Stdout = nil
	child.Stderr = nil
	child.Stdin = nil

	if err := child.Start(); err != nil {
		return fmt.Errorf("start daemon: %w", err)
	}

	pid := child.Process.Pid
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(pid)), 0644); err != nil {
		return fmt.Errorf("write pid file: %w", err)
	}

	green := color.New(color.FgGreen, color.Bold)
	green.Printf("✓ Forge gateway started (PID %d)\n\n", pid)

	printMCPSnippet()
	return nil
}

func printMCPSnippet() {
	self, _ := os.Executable()
	bold := color.New(color.Bold)
	cyan := color.New(color.FgCyan)

	fmt.Println("Add this to your Claude Desktop / Cursor MCP config:")
	fmt.Println()
	bold.Println(`{`)
	bold.Println(`  "mcpServers": {`)
	bold.Println(`    "forge": {`)
	cyan.Printf(`      "command": "%s",`+"\n", self)
	cyan.Println(`      "args": ["up", "--foreground"]`)
	bold.Println(`    }`)
	bold.Println(`  }`)
	bold.Println(`}`)
}
