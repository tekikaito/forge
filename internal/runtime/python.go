package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/tekikaito/forge/internal/config"
)

// InstallPython clones a Python MCP server, creates a venv, and installs dependencies.
func InstallPython(name, source, installPath string) (*config.ServerConfig, error) {
	// Clone the repository.
	if err := gitClone(source, installPath); err != nil {
		return nil, err
	}

	venvPath := filepath.Join(installPath, ".venv")

	// Create virtual environment.
	venv := exec.Command("python3", "-m", "venv", venvPath)
	venv.Stdout = os.Stdout
	venv.Stderr = os.Stderr
	if err := venv.Run(); err != nil {
		return nil, fmt.Errorf("create venv: %w", err)
	}

	pip := filepath.Join(venvPath, "bin", "pip")

	// Install dependencies if requirements.txt exists.
	reqFile := filepath.Join(installPath, "requirements.txt")
	if _, err := os.Stat(reqFile); err == nil {
		pipInstall := exec.Command(pip, "install", "-r", reqFile)
		pipInstall.Stdout = os.Stdout
		pipInstall.Stderr = os.Stderr
		if err := pipInstall.Run(); err != nil {
			return nil, fmt.Errorf("pip install requirements: %w", err)
		}
	}

	// Install via setup.py or pyproject.toml if present.
	if _, err := os.Stat(filepath.Join(installPath, "setup.py")); err == nil {
		pipInstall := exec.Command(pip, "install", "-e", ".")
		pipInstall.Dir = installPath
		pipInstall.Stdout = os.Stdout
		pipInstall.Stderr = os.Stderr
		pipInstall.Run() // best-effort
	} else if _, err := os.Stat(filepath.Join(installPath, "pyproject.toml")); err == nil {
		pipInstall := exec.Command(pip, "install", "-e", ".")
		pipInstall.Dir = installPath
		pipInstall.Stdout = os.Stdout
		pipInstall.Stderr = os.Stderr
		pipInstall.Run() // best-effort
	}

	// Find entry point.
	entry, err := pythonEntryPoint(installPath)
	if err != nil {
		return nil, err
	}

	python := filepath.Join(venvPath, "bin", "python")

	return &config.ServerConfig{
		Name:        name,
		Source:      source,
		Runtime:     string(RuntimePython),
		Command:     python,
		Args:        []string{entry},
		Env:         map[string]string{},
		Secrets:     []string{},
		InstallPath: installPath,
		Enabled:     true,
	}, nil
}

// pythonEntryPoint finds the main Python file for a project.
func pythonEntryPoint(dir string) (string, error) {
	candidates := []string{
		"main.py", "server.py", "__main__.py",
		"src/main.py", "src/server.py",
		"app.py",
	}
	for _, c := range candidates {
		p := filepath.Join(dir, c)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("could not find Python entry point in %s — set it manually with forge edit", dir)
}
