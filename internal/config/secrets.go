package config

import (
	"fmt"
	"os"
	"sort"

	"gopkg.in/yaml.v3"
)

// Secrets is a map of secret key → value stored at rest in secrets.yaml.
type Secrets map[string]string

// LoadSecrets reads all secrets from disk.
func LoadSecrets() (Secrets, error) {
	data, err := os.ReadFile(SecretsFile())
	if os.IsNotExist(err) {
		return Secrets{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read secrets: %w", err)
	}
	var s Secrets
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse secrets: %w", err)
	}
	if s == nil {
		s = Secrets{}
	}
	return s, nil
}

// SaveSecrets writes secrets to disk with restricted permissions.
func SaveSecrets(s Secrets) error {
	if err := os.MkdirAll(ConfigDir(), 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Errorf("marshal secrets: %w", err)
	}
	return os.WriteFile(SecretsFile(), data, 0600)
}

// SetSecret stores a key/value pair in the secrets file.
func SetSecret(key, value string) error {
	s, err := LoadSecrets()
	if err != nil {
		return err
	}
	s[key] = value
	return SaveSecrets(s)
}

// GetSecret retrieves a single secret value. Returns (value, found, error).
func GetSecret(key string) (string, bool, error) {
	s, err := LoadSecrets()
	if err != nil {
		return "", false, err
	}
	v, ok := s[key]
	return v, ok, nil
}

// DeleteSecret removes a secret by key.
func DeleteSecret(key string) error {
	s, err := LoadSecrets()
	if err != nil {
		return err
	}
	if _, ok := s[key]; !ok {
		return fmt.Errorf("secret %q not found", key)
	}
	delete(s, key)
	return SaveSecrets(s)
}

// ListSecretKeys returns all secret keys in sorted order.
func ListSecretKeys() ([]string, error) {
	s, err := LoadSecrets()
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys, nil
}
