package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Context tier constants for ServerConfig.Context.
const (
	ContextPinned    = "pinned"    // always started; full tools always in tools/list
	ContextAvailable = "available" // started at gateway startup; tools loaded on demand
	ContextLazy      = "lazy"      // not started until forge_load is explicitly called
)

// Isolation mode constants for ServerConfig.Isolation and IsolationConfig.Mode.
const (
	IsolationAuto   = "auto"   // pick best available backend (default)
	IsolationNative = "native" // Linux namespaces + Landlock + seccomp
	IsolationBwrap  = "bwrap"  // bubblewrap wrapper
	IsolationNone   = "none"   // no isolation (unsafe, use only for debugging)
)

// IsolationConfig holds the global isolation defaults.
type IsolationConfig struct {
	// Mode sets the default isolation backend for all servers.
	// Per-server ServerConfig.Isolation overrides this value.
	Mode string `yaml:"mode"` // auto | native | bwrap | none
}

// EffectiveMode returns the isolation mode, defaulting to IsolationAuto.
func (ic IsolationConfig) EffectiveMode() string {
	if ic.Mode == "" {
		return IsolationAuto
	}
	return ic.Mode
}

// ServerConfig holds all configuration for a single MCP server managed by forge.
type ServerConfig struct {
	Name        string            `yaml:"name"`
	Source      string            `yaml:"source"`
	Runtime     string            `yaml:"runtime"`
	Command     string            `yaml:"command"`
	Args        []string          `yaml:"args"`
	Env         map[string]string `yaml:"env"`
	Secrets     []string          `yaml:"secrets"`
	InstallPath string            `yaml:"install_path"`
	Enabled     bool              `yaml:"enabled"`
	Context        string `yaml:"context"`              // pinned | available | lazy
	Isolation      string `yaml:"isolation,omitempty"`  // auto | native | bwrap | none
	// IsolateNetwork applies a network namespace so this server has no external
	// connectivity. Only set this for purely local servers (no DB/API access needed).
	IsolateNetwork bool   `yaml:"isolate_network,omitempty"`
}

// EffectiveContext returns the context tier, defaulting to ContextAvailable
// for existing configs that predate this field.
func (s *ServerConfig) EffectiveContext() string {
	if s.Context == "" {
		return ContextAvailable
	}
	return s.Context
}

// Config is the top-level forge configuration.
type Config struct {
	Servers   []ServerConfig  `yaml:"servers"`
	Isolation IsolationConfig `yaml:"isolation,omitempty"`
}

// ConfigDir returns the forge config directory (~/.config/forge).
func ConfigDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".config", "forge")
	}
	return filepath.Join(home, ".config", "forge")
}

// InstallDir returns the directory where servers are installed.
func InstallDir() string {
	return filepath.Join(ConfigDir(), "servers")
}

// SecretsFile returns the path to the secrets file.
func SecretsFile() string {
	return filepath.Join(ConfigDir(), "secrets.yaml")
}

// PIDFile returns the path to the forge daemon PID file.
func PIDFile() string {
	return filepath.Join(ConfigDir(), "forge.pid")
}

func configFile() string {
	return filepath.Join(ConfigDir(), "config.yaml")
}

// Load reads the forge config, creating the config directory and file if they don't exist.
func Load() (*Config, error) {
	if err := os.MkdirAll(ConfigDir(), 0755); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}
	if err := os.MkdirAll(InstallDir(), 0755); err != nil {
		return nil, fmt.Errorf("create install dir: %w", err)
	}

	path := configFile()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		cfg := &Config{}
		return cfg, Save(cfg)
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return &cfg, nil
}

// Save writes the config to disk.
func Save(cfg *Config) error {
	if err := os.MkdirAll(ConfigDir(), 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	return os.WriteFile(configFile(), data, 0644)
}
