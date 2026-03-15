package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tekikaito/forge/internal/config"
)

// ToolInfo describes an MCP tool offered by a child server.
type ToolInfo struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	ownerIndex  int
}

// ResourceInfo describes an MCP resource offered by a child server.
type ResourceInfo struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
	ownerIndex  int
}

// PromptInfo describes an MCP prompt offered by a child server.
type PromptInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	ownerIndex  int
}

// ChildServer wraps a running MCP child process with a concurrent request demux.
type ChildServer struct {
	Config    config.ServerConfig
	Cmd       *exec.Cmd
	writerMu  sync.Mutex
	writer    io.Writer

	// Pending request demux: maps forge-assigned ID → response channel.
	pendingMu sync.Mutex
	pending   map[int64]chan Response
	nextID    atomic.Int64

	Tools     []ToolInfo
	Resources []ResourceInfo
	Prompts   []PromptInfo
}

// send serializes v as JSON to the child's stdin (thread-safe).
func (c *ChildServer) send(v interface{}) error {
	c.writerMu.Lock()
	defer c.writerMu.Unlock()
	return WriteMessage(c.writer, v)
}

// request sends a request to the child and waits for the matching response.
// It is safe to call concurrently from multiple goroutines.
func (c *ChildServer) request(method string, params interface{}) (Response, error) {
	id := c.nextID.Add(1)
	ch := make(chan Response, 1)

	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}()

	if err := c.send(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		return Response{}, fmt.Errorf("send %s: %w", method, err)
	}

	select {
	case resp := <-ch:
		return resp, nil
	case <-time.After(30 * time.Second):
		return Response{}, fmt.Errorf("timeout waiting for %s response from %s", method, c.Config.Name)
	}
}

// readLoop runs in a goroutine, routing child responses to pending channels.
// Child messages are read as raw JSON and unmarshaled directly as Response so
// that the "result" field is not lost (Request has no Result field).
func (c *ChildServer) readLoop(reader *bufio.Reader) {
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			// Child exited or pipe closed — unblock all pending requests.
			c.pendingMu.Lock()
			for id, ch := range c.pending {
				ch <- ErrorResponse(id, CodeInternalError, fmt.Sprintf("child %s disconnected: %v", c.Config.Name, err))
				delete(c.pending, id)
			}
			c.pendingMu.Unlock()
			return
		}

		var resp Response
		if err := json.Unmarshal(line, &resp); err != nil {
			continue // malformed line, skip
		}

		// Skip notifications (no ID) — child shouldn't send these during a
		// request/response cycle, but handle gracefully if it does.
		if resp.ID == nil {
			continue
		}

		id := extractIntID(resp.ID)

		c.pendingMu.Lock()
		ch, ok := c.pending[id]
		c.pendingMu.Unlock()

		if ok {
			ch <- resp
		}
	}
}

// extractIntID coerces a JSON ID (float64 or int) to int64.
func extractIntID(v interface{}) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	}
	return -1
}

// Gateway is the parent MCP server that aggregates all child servers.
type Gateway struct {
	children []*ChildServer
	mu       sync.RWMutex
	reqID    atomic.Int64
}

// New creates a Gateway from the enabled servers in the config.
func New(servers []config.ServerConfig, secrets config.Secrets) *Gateway {
	g := &Gateway{}
	for _, s := range servers {
		if !s.Enabled {
			continue
		}
		env := os.Environ()
		for k, v := range s.Env {
			env = append(env, k+"="+v)
		}
		for _, secretKey := range s.Secrets {
			if val, ok := secrets[secretKey]; ok {
				env = append(env, secretKey+"="+val)
			}
		}

		child := &ChildServer{
			Config:  s,
			pending: make(map[int64]chan Response),
		}
		child.Cmd = exec.Command(s.Command, s.Args...)
		child.Cmd.Env = env
		child.Cmd.Stderr = os.Stderr

		g.children = append(g.children, child)
	}
	return g
}

// Start launches all child servers and performs the MCP initialization handshake.
func (g *Gateway) Start() error {
	for _, child := range g.children {
		if err := g.startChild(child); err != nil {
			fmt.Fprintf(os.Stderr, "[forge] warning: failed to start %q: %v\n", child.Config.Name, err)
		}
	}
	return nil
}

func (g *Gateway) startChild(child *ChildServer) error {
	stdin, err := child.Cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("stdin pipe: %w", err)
	}
	child.writer = stdin

	stdout, err := child.Cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}

	if err := child.Cmd.Start(); err != nil {
		return fmt.Errorf("start process: %w", err)
	}

	reader := bufio.NewReader(stdout)

	// Start background reader — routes responses to pending channels.
	go child.readLoop(reader)

	// --- MCP initialization handshake ---
	initParams := map[string]interface{}{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]interface{}{},
		"clientInfo":      map[string]interface{}{"name": "forge-gateway", "version": "0.1.0"},
	}
	resp, err := child.request("initialize", initParams)
	if err != nil {
		return fmt.Errorf("initialize: %w", err)
	}
	if resp.Error != nil {
		return fmt.Errorf("initialize error: %s", resp.Error.Message)
	}

	// Send initialized notification (no response expected).
	child.send(NewNotification("notifications/initialized", nil))

	// Collect tools.
	toolsResp, err := child.request("tools/list", map[string]interface{}{})
	if err == nil && toolsResp.Error == nil {
		var result struct {
			Tools []ToolInfo `json:"tools"`
		}
		if ParseResult(toolsResp, &result) == nil {
			child.Tools = result.Tools
		}
	}

	// Collect resources (optional).
	resResp, err := child.request("resources/list", map[string]interface{}{})
	if err == nil && resResp.Error == nil {
		var result struct {
			Resources []ResourceInfo `json:"resources"`
		}
		if ParseResult(resResp, &result) == nil {
			child.Resources = result.Resources
		}
	}

	// Collect prompts (optional).
	promptsResp, err := child.request("prompts/list", map[string]interface{}{})
	if err == nil && promptsResp.Error == nil {
		var result struct {
			Prompts []PromptInfo `json:"prompts"`
		}
		if ParseResult(promptsResp, &result) == nil {
			child.Prompts = result.Prompts
		}
	}

	fmt.Fprintf(os.Stderr, "[forge] started %q (%d tools, %d resources)\n",
		child.Config.Name, len(child.Tools), len(child.Resources))
	return nil
}

// Stop gracefully shuts down all child servers.
func (g *Gateway) Stop() {
	for _, child := range g.children {
		if child.Cmd != nil && child.Cmd.Process != nil {
			child.Cmd.Process.Signal(os.Interrupt)
		}
	}
	done := make(chan struct{})
	go func() {
		for _, child := range g.children {
			if child.Cmd != nil {
				child.Cmd.Wait()
			}
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		for _, child := range g.children {
			if child.Cmd != nil && child.Cmd.Process != nil {
				child.Cmd.Process.Kill()
			}
		}
	}
}

// Run is the main gateway loop: reads from stdin, routes, writes to stdout.
func (g *Gateway) Run(ctx context.Context) error {
	reader := bufio.NewReader(os.Stdin)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		req, err := ReadMessage(reader)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			WriteMessage(os.Stdout, ErrorResponse(nil, CodeParseError, err.Error()))
			continue
		}

		if req.IsNotification() {
			g.handleNotification(req)
			continue
		}

		resp := g.handleRequest(req)
		if err := WriteMessage(os.Stdout, resp); err != nil {
			return fmt.Errorf("write response: %w", err)
		}
	}
}

func (g *Gateway) handleNotification(req *Request) {
	if req.Method == "notifications/initialized" {
		for _, child := range g.children {
			child.send(NewNotification(req.Method, nil))
		}
	}
}

func (g *Gateway) handleRequest(req *Request) Response {
	switch req.Method {
	case "initialize":
		return SuccessResponse(req.ID, map[string]interface{}{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]interface{}{
				"tools":     map[string]interface{}{},
				"resources": map[string]interface{}{},
				"prompts":   map[string]interface{}{},
			},
			"serverInfo": map[string]interface{}{
				"name":    "forge-gateway",
				"version": "0.1.0",
			},
		})
	case "ping":
		return SuccessResponse(req.ID, map[string]interface{}{})
	case "tools/list":
		return g.handleToolsList(req)
	case "tools/call":
		return g.handleToolsCall(req)
	case "resources/list":
		return g.handleResourcesList(req)
	case "resources/read":
		return g.handleResourcesRead(req)
	case "prompts/list":
		return g.handlePromptsList(req)
	default:
		return ErrorResponse(req.ID, CodeMethodNotFound, fmt.Sprintf("method not found: %s", req.Method))
	}
}

func (g *Gateway) handleToolsList(req *Request) Response {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var tools []ToolInfo
	for _, child := range g.children {
		tools = append(tools, child.Tools...)
	}
	if tools == nil {
		tools = []ToolInfo{}
	}
	return SuccessResponse(req.ID, map[string]interface{}{"tools": tools})
}

func (g *Gateway) handleToolsCall(req *Request) Response {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return ErrorResponse(req.ID, CodeInvalidParams, "invalid params")
	}

	g.mu.RLock()
	var owner *ChildServer
	for _, child := range g.children {
		for _, t := range child.Tools {
			if t.Name == params.Name {
				owner = child
				break
			}
		}
		if owner != nil {
			break
		}
	}
	g.mu.RUnlock()

	if owner == nil {
		return ErrorResponse(req.ID, CodeMethodNotFound, fmt.Sprintf("tool not found: %s", params.Name))
	}

	return g.forwardToChild(owner, req)
}

func (g *Gateway) handleResourcesList(req *Request) Response {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var resources []ResourceInfo
	for _, child := range g.children {
		resources = append(resources, child.Resources...)
	}
	if resources == nil {
		resources = []ResourceInfo{}
	}
	return SuccessResponse(req.ID, map[string]interface{}{"resources": resources})
}

func (g *Gateway) handleResourcesRead(req *Request) Response {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return ErrorResponse(req.ID, CodeInvalidParams, "invalid params")
	}

	g.mu.RLock()
	var owner *ChildServer
	for _, child := range g.children {
		for _, r := range child.Resources {
			if r.URI == params.URI {
				owner = child
				break
			}
		}
		if owner != nil {
			break
		}
	}
	g.mu.RUnlock()

	if owner == nil {
		return ErrorResponse(req.ID, CodeMethodNotFound, fmt.Sprintf("resource not found: %s", params.URI))
	}

	return g.forwardToChild(owner, req)
}

func (g *Gateway) handlePromptsList(req *Request) Response {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var prompts []PromptInfo
	for _, child := range g.children {
		prompts = append(prompts, child.Prompts...)
	}
	if prompts == nil {
		prompts = []PromptInfo{}
	}
	return SuccessResponse(req.ID, map[string]interface{}{"prompts": prompts})
}

// forwardToChild sends req to a child and returns its response.
// Safe for concurrent use — uses the child's request demux.
func (g *Gateway) forwardToChild(child *ChildServer, req *Request) Response {
	id := g.reqID.Add(1)
	ch := make(chan Response, 1)

	child.pendingMu.Lock()
	child.pending[id] = ch
	child.pendingMu.Unlock()

	defer func() {
		child.pendingMu.Lock()
		delete(child.pending, id)
		child.pendingMu.Unlock()
	}()

	if err := child.send(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  req.Method,
		"params":  req.Params,
	}); err != nil {
		return ErrorResponse(req.ID, CodeInternalError, fmt.Sprintf("forward: %v", err))
	}

	select {
	case resp := <-ch:
		resp.ID = req.ID // remap to original client ID
		return resp
	case <-time.After(30 * time.Second):
		return ErrorResponse(req.ID, CodeInternalError, fmt.Sprintf("timeout forwarding to %s", child.Config.Name))
	}
}
