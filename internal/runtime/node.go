package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/tekikaito/forge/internal/config"
)

// InstallNode clones a Node.js MCP server and installs its dependencies.
func InstallNode(name, source, installPath string) (*config.ServerConfig, error) {
	// Clone the repository.
	if err := gitClone(source, installPath); err != nil {
		return nil, err
	}

	// Run npm install.
	npm := exec.Command("npm", "install", "--prefix", installPath)
	npm.Stdout = os.Stdout
	npm.Stderr = os.Stderr
	if err := npm.Run(); err != nil {
		return nil, fmt.Errorf("npm install: %w", err)
	}

	// Determine entry point.
	entry, err := nodeEntryPoint(installPath)
	if err != nil {
		return nil, err
	}

	return &config.ServerConfig{
		Name:        name,
		Source:      source,
		Runtime:     string(RuntimeNode),
		Command:     "node",
		Args:        []string{entry},
		Env:         map[string]string{},
		Secrets:     []string{},
		InstallPath: installPath,
		Enabled:     true,
	}, nil
}

// nodeEntryPoint finds the main JS file for a Node project.
func nodeEntryPoint(dir string) (string, error) {
	pkgPath := filepath.Join(dir, "package.json")
	data, err := os.ReadFile(pkgPath)
	if err == nil {
		var pkg struct {
			Main string `json:"main"`
			Bin  interface{} `json:"bin"`
		}
		if json.Unmarshal(data, &pkg) == nil && pkg.Main != "" {
			return filepath.Join(dir, pkg.Main), nil
		}
	}

	// Fallback candidates.
	candidates := []string{"index.js", "src/index.js", "dist/index.js", "build/index.js"}
	for _, c := range candidates {
		p := filepath.Join(dir, c)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}

	return "", fmt.Errorf("could not find entry point in %s — set it manually with forge edit", dir)
}
