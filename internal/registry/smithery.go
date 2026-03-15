package registry

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	BaseURL    = "https://registry.smithery.ai"
	httpTimeout = 10 * time.Second
)

var client = &http.Client{Timeout: httpTimeout}

// Server is a Smithery registry entry from the list endpoint.
type Server struct {
	QualifiedName string  `json:"qualifiedName"`
	DisplayName   string  `json:"displayName"`
	Description   string  `json:"description"`
	IconURL       string  `json:"iconUrl"`
	Verified      bool    `json:"verified"`
	UseCount      int     `json:"useCount"`
	Remote        bool    `json:"remote"`
	IsDeployed    bool    `json:"isDeployed"`
	Homepage      string  `json:"homepage"`
}

// ServerDetail is the full Smithery server entry from the detail endpoint.
type ServerDetail struct {
	QualifiedName string       `json:"qualifiedName"`
	DisplayName   string       `json:"displayName"`
	Description   string       `json:"description"`
	Remote        bool         `json:"remote"`
	DeploymentURL string       `json:"deploymentUrl"`
	Connections   []Connection `json:"connections"`
}

// Connection describes how to connect to an MCP server.
type Connection struct {
	Type          string `json:"type"`           // "stdio" | "http"
	Runtime       string `json:"runtime"`        // "node" | "python"
	BundleURL     string `json:"bundleUrl"`      // pre-compiled bundle URL
	StdioFunction string `json:"stdioFunction"`  // JS function string "(config) => ({command, args})"
	DeploymentURL string `json:"deploymentUrl"`  // for HTTP connections
}

// StdioCommand holds the resolved command and args from a Connection.
type StdioCommand struct {
	Command string
	Args    []string
}

// ResolveStdio extracts the runnable command from a stdio Connection.
// Returns nil if the connection cannot be resolved to a local command.
func (c *Connection) ResolveStdio() *StdioCommand {
	if c.Type != "stdio" {
		return nil
	}

	// Pattern 1: stdioFunction — parse the JS arrow function string.
	if c.StdioFunction != "" {
		return parseStdioFunction(c.StdioFunction)
	}

	// Pattern 2: bundleUrl — download and run as node bundle.
	if c.BundleURL != "" {
		return &StdioCommand{
			Command: "node",
			Args:    nil, // bundle path is set after download
		}
	}

	return nil
}

// parseStdioFunction extracts command/args from a JS function string like:
// "(config) => ({ command: 'npx', args: ['-y', '@pkg/name'] })"
func parseStdioFunction(fn string) *StdioCommand {
	cmdRe := regexp.MustCompile(`command:\s*['"]([^'"]+)['"]`)
	argsRe := regexp.MustCompile(`args:\s*\[([^\]]*)\]`)

	cmdMatch := cmdRe.FindStringSubmatch(fn)
	if len(cmdMatch) < 2 {
		return nil
	}
	cmd := cmdMatch[1]

	var args []string
	if argsMatch := argsRe.FindStringSubmatch(fn); len(argsMatch) >= 2 {
		argStr := argsMatch[1]
		// Split on commas, trim quotes and whitespace.
		for _, part := range strings.Split(argStr, ",") {
			part = strings.TrimSpace(part)
			part = strings.Trim(part, `'"`)
			if part != "" {
				args = append(args, part)
			}
		}
	}

	return &StdioCommand{Command: cmd, Args: args}
}

// Pagination holds paging info from a list response.
type Pagination struct {
	CurrentPage int `json:"currentPage"`
	PageSize    int `json:"pageSize"`
	TotalPages  int `json:"totalPages"`
	TotalCount  int `json:"totalCount"`
}

// SearchResults is the response from the list endpoint.
type SearchResults struct {
	Servers    []Server   `json:"servers"`
	Pagination Pagination `json:"pagination"`
}

// Search queries the Smithery registry.
// Pass remoteOnly=false to filter to locally-runnable servers.
func Search(query string, pageSize int, remoteOnly *bool) (*SearchResults, error) {
	params := url.Values{}
	params.Set("q", query)
	params.Set("pageSize", fmt.Sprintf("%d", pageSize))
	if remoteOnly != nil && !*remoteOnly {
		params.Set("remote", "false")
	}

	endpoint := fmt.Sprintf("%s/servers?%s", BaseURL, params.Encode())
	resp, err := client.Get(endpoint)
	if err != nil {
		return nil, fmt.Errorf("smithery search: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("smithery search: HTTP %d", resp.StatusCode)
	}

	var result SearchResults
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("smithery search decode: %w", err)
	}
	return &result, nil
}

// GetServer fetches the full detail for a single server by qualifiedName.
func GetServer(qualifiedName string) (*ServerDetail, error) {
	endpoint := fmt.Sprintf("%s/servers/%s", BaseURL, url.PathEscape(qualifiedName))
	resp, err := client.Get(endpoint)
	if err != nil {
		return nil, fmt.Errorf("smithery get %s: %w", qualifiedName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("server %q not found in Smithery registry", qualifiedName)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("smithery get %s: HTTP %d", qualifiedName, resp.StatusCode)
	}

	var detail ServerDetail
	if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil {
		return nil, fmt.Errorf("smithery get decode: %w", err)
	}
	return &detail, nil
}
