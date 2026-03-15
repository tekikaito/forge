package runtime

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tekikaito/forge/internal/config"
)

// RuntimeType identifies the language runtime for an MCP server.
type RuntimeType string

const (
	RuntimeNode    RuntimeType = "node"
	RuntimePython  RuntimeType = "python"
	RuntimeUnknown RuntimeType = "unknown"
)

// DetectRuntime infers the runtime from the source URL or path.
func DetectRuntime(source string) RuntimeType {
	lower := strings.ToLower(source)

	nodeHints := []string{
		"package.json", "index.js", ".js", "/node/", "npm:", "npx:",
		"typescript", ".ts",
	}
	for _, h := range nodeHints {
		if strings.Contains(lower, h) {
			return RuntimeNode
		}
	}

	pythonHints := []string{
		"requirements.txt", "setup.py", "pyproject.toml", ".py",
		"python", "/py/",
	}
	for _, h := range pythonHints {
		if strings.Contains(lower, h) {
			return RuntimePython
		}
	}

	return RuntimeUnknown
}

// Install clones and sets up an MCP server in the forge install directory.
func Install(name, source string, rt RuntimeType) (*config.ServerConfig, error) {
	installPath := filepath.Join(config.InstallDir(), name)

	switch rt {
	case RuntimeNode:
		return InstallNode(name, source, installPath)
	case RuntimePython:
		return InstallPython(name, source, installPath)
	default:
		return nil, fmt.Errorf(
			"unsupported or unknown runtime %q — use --runtime node|python to specify manually",
			rt,
		)
	}
}
