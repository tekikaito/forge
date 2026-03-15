package cmd

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tekikaito/forge/internal/config"
	"github.com/tekikaito/forge/internal/registry"
	"github.com/tekikaito/forge/internal/runtime"
)

var (
	addName         string
	addRuntime      string
	addContext      string
	addIsolation       string
	addIsolateNetwork  bool
)

var addCmd = &cobra.Command{
	Use:   "add <source|name>",
	Short: "Add an MCP server (Git URL, or Smithery registry name)",
	Long: `Add installs an MCP server locally in an isolated runtime.

You can specify a server by:
  - Git URL:           forge add https://github.com/example/mcp-server
  - Smithery name:     forge add postgres
  - Qualified name:    forge add namespace/server-name

When given a short name, forge looks it up in the Smithery registry
(smithery.ai) and installs it on your machine — no cloud involved.

Examples:
  forge add postgres
  forge add wonderwhy-er/desktop-commander
  forge add https://github.com/example/mcp-server --name my-server`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		source := args[0]

		if addContext != "" && addContext != config.ContextPinned && addContext != config.ContextAvailable && addContext != config.ContextLazy {
			return fmt.Errorf("invalid --context %q: must be pinned, available, or lazy", addContext)
		}
		if addContext == "" {
			addContext = config.ContextAvailable
		}
		if addIsolation != "" && addIsolation != config.IsolationAuto &&
			addIsolation != config.IsolationNative && addIsolation != config.IsolationBwrap && addIsolation != config.IsolationNone {
			return fmt.Errorf("invalid --isolation %q: must be auto, native, bwrap, or none", addIsolation)
		}

		// Smithery lookup: if source doesn't look like a URL or local path,
		// resolve it from the registry first.
		if !isURL(source) && !isLocalPath(source) {
			return addFromRegistry(source)
		}

		return addFromURL(source)
	},
}

func init() {
	addCmd.Flags().StringVar(&addName, "name", "", "Name for the server (defaults to repo/registry name)")
	addCmd.Flags().StringVar(&addRuntime, "runtime", "", "Runtime override: node or python")
	addCmd.Flags().StringVar(&addContext, "context", "", "Context tier: pinned, available (default), or lazy")
	addCmd.Flags().StringVar(&addIsolation, "isolation", "", "Isolation backend: auto (default), native, bwrap, or none")
	addCmd.Flags().BoolVar(&addIsolateNetwork, "isolate-network", false, "Apply network namespace (no outbound connections; use for local-only servers)")
}

// addFromRegistry resolves a short name via Smithery and installs locally.
func addFromRegistry(qualifiedName string) error {
	bold := color.New(color.Bold)
	dim := color.New(color.Faint)

	fmt.Printf("Looking up %s in Smithery registry...\n", bold.Sprint(qualifiedName))

	detail, err := registry.GetServer(qualifiedName)
	if err != nil {
		return fmt.Errorf("%w\n\nTip: use `forge search %s` to find the exact name", err, qualifiedName)
	}

	name := addName
	if name == "" {
		// Use slug or last segment of qualifiedName.
		parts := strings.Split(detail.QualifiedName, "/")
		name = parts[len(parts)-1]
	}

	// Check for duplicate.
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	for _, s := range cfg.Servers {
		if s.Name == name {
			return fmt.Errorf("server %q already exists — use --name to choose a different name", name)
		}
	}

	// Find a usable stdio connection.
	var serverCfg *config.ServerConfig
	for _, conn := range detail.Connections {
		if conn.Type != "stdio" {
			continue
		}

		stdio := conn.ResolveStdio()
		if stdio == nil && conn.BundleURL == "" {
			continue
		}

		installPath := filepath.Join(config.InstallDir(), name)

		if conn.BundleURL != "" {
			// Download the .mcpb bundle and run it with node.
			fmt.Printf("Downloading bundle for %s...\n", bold.Sprint(name))
			bundlePath, err := downloadBundle(conn.BundleURL, installPath)
			if err != nil {
				return fmt.Errorf("download bundle: %w", err)
			}
			serverCfg = &config.ServerConfig{
				Name:         name,
				Source:       "smithery:" + qualifiedName,
				Runtime:      "node",
				Command:      "node",
				Args:         []string{bundlePath},
				Env:          map[string]string{},
				Secrets:      []string{},
				InstallPath:  installPath,
				Enabled:      true,
				Context:      addContext,
				Isolation:    addIsolation,
				IsolateNetwork: addIsolateNetwork,
			}
		} else if stdio != nil {
			// Use command/args directly (e.g. npx -y @pkg).
			dim.Printf("  command: %s %s\n\n", stdio.Command, strings.Join(stdio.Args, " "))
			serverCfg = &config.ServerConfig{
				Name:         name,
				Source:       "smithery:" + qualifiedName,
				Runtime:      inferRuntimeFromCommand(stdio.Command),
				Command:      stdio.Command,
				Args:         stdio.Args,
				Env:          map[string]string{},
				Secrets:      []string{},
				InstallPath:  "",
				Enabled:      true,
				Context:      addContext,
				Isolation:    addIsolation,
				IsolateNetwork: addIsolateNetwork,
			}
		}
		break
	}

	if serverCfg == nil {
		if detail.Remote {
			return fmt.Errorf(
				"%s is a remote/cloud-hosted server — forge runs servers locally.\n"+
					"Visit %s for the hosted version.",
				bold.Sprint(qualifiedName),
				detail.DeploymentURL,
			)
		}
		return fmt.Errorf("no supported local connection found for %q", qualifiedName)
	}

	cfg.Servers = append(cfg.Servers, *serverCfg)
	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}

	color.New(color.FgGreen, color.Bold).Printf("\n✓ %s added!\n\n", name)
	fmt.Printf("Run %s to start the gateway.\n", color.CyanString("forge up"))
	return nil
}

// addFromURL installs a server from a Git URL.
func addFromURL(source string) error {
	name := addName
	if name == "" {
		name = inferName(source)
	}

	rt := runtime.RuntimeType(addRuntime)
	if rt == "" {
		rt = runtime.DetectRuntime(source)
	}
	if rt == runtime.RuntimeUnknown {
		return fmt.Errorf(
			"could not detect runtime for %q\nUse --runtime node|python to specify it manually",
			source,
		)
	}

	bold := color.New(color.Bold)
	fmt.Printf("Adding %s from %s (runtime: %s)\n\n",
		bold.Sprint(name), source, bold.Sprint(rt))

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	for _, s := range cfg.Servers {
		if s.Name == name {
			return fmt.Errorf("server %q already exists — use --name to choose a different name", name)
		}
	}

	serverCfg, err := runtime.Install(name, source, rt)
	if err != nil {
		return fmt.Errorf("install: %w", err)
	}
	serverCfg.Context = addContext
	serverCfg.Isolation = addIsolation
	serverCfg.IsolateNetwork = addIsolateNetwork

	cfg.Servers = append(cfg.Servers, *serverCfg)
	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}

	color.New(color.FgGreen, color.Bold).Printf("\n✓ Server %q added!\n\n", name)
	fmt.Printf("Run %s to start the gateway.\n", color.CyanString("forge up"))
	return nil
}

// downloadBundle downloads a Smithery .mcpb bundle to installPath/server.mcpb.
func downloadBundle(bundleURL, installPath string) (string, error) {
	if err := os.MkdirAll(installPath, 0755); err != nil {
		return "", fmt.Errorf("create install dir: %w", err)
	}
	bundlePath := filepath.Join(installPath, "server.mcpb")

	resp, err := http.Get(bundleURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download bundle: HTTP %d", resp.StatusCode)
	}

	f, err := os.Create(bundlePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	if _, err := io.Copy(f, resp.Body); err != nil {
		return "", err
	}
	return bundlePath, nil
}

// isURL returns true for strings that look like a URL.
func isURL(s string) bool {
	return strings.Contains(s, "://") ||
		strings.HasPrefix(s, "github.com/") ||
		strings.HasPrefix(s, "gitlab.com/")
}

// isLocalPath returns true for explicit local paths.
func isLocalPath(s string) bool {
	return strings.HasPrefix(s, "./") ||
		strings.HasPrefix(s, "/") ||
		strings.HasPrefix(s, "~")
}

// inferRuntimeFromCommand guesses runtime from the command name.
func inferRuntimeFromCommand(cmd string) string {
	switch {
	case cmd == "npx" || cmd == "node" || strings.HasSuffix(cmd, "/node"):
		return string(runtime.RuntimeNode)
	case cmd == "python" || cmd == "python3" || strings.Contains(cmd, "/python"):
		return string(runtime.RuntimePython)
	default:
		return string(runtime.RuntimeNode) // default for unknown
	}
}

// inferName derives a server name from a URL (last path segment, strip .git).
func inferName(source string) string {
	source = strings.TrimRight(source, "/")
	base := filepath.Base(source)
	base = strings.TrimSuffix(base, ".git")
	var sb strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('-')
		}
	}
	name := strings.ToLower(sb.String())
	if name == "" {
		return "mcp-server"
	}
	return name
}

// setSecretCmd is the top-level alias: forge set-secret KEY VALUE
var setSecretCmd = &cobra.Command{
	Use:   "set-secret <KEY> <VALUE>",
	Short: "Alias for: forge secret set <KEY> <VALUE>",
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
