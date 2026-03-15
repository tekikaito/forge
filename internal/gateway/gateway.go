package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tekikaito/forge/internal/config"
	"github.com/tekikaito/forge/internal/isolation"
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

// ChildServer wraps a running MCP child process.
type ChildServer struct {
	Config   config.ServerConfig
	Cmd      *exec.Cmd
	writerMu sync.Mutex
	writer   io.Writer

	// Concurrent request demux: maps forge-assigned ID → response channel.
	pendingMu sync.Mutex
	pending   map[int64]chan Response
	nextID    atomic.Int64

	Tools     []ToolInfo
	Resources []ResourceInfo
	Prompts   []PromptInfo

	// loaded tracks whether this child's full tools are visible in tools/list.
	// Always true for pinned servers. Toggled by forge_load / forge_unload.
	loaded bool
}

// send serialises v as JSON to the child's stdin (thread-safe).
func (c *ChildServer) send(v interface{}) error {
	c.writerMu.Lock()
	defer c.writerMu.Unlock()
	return WriteMessage(c.writer, v)
}

// request sends a request to the child and waits for the matching response.
// Safe for concurrent use — uses the demux pending map.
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
func (c *ChildServer) readLoop(reader *bufio.Reader) {
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			c.pendingMu.Lock()
			for id, ch := range c.pending {
				ch <- ErrorResponse(id, CodeInternalError,
					fmt.Sprintf("child %s disconnected: %v", c.Config.Name, err))
				delete(c.pending, id)
			}
			c.pendingMu.Unlock()
			return
		}

		var resp Response
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		if resp.ID == nil {
			continue // notification from child — discard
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
	children      []*ChildServer        // running children (pinned + available + loaded-lazy)
	lazyConfigs   []config.ServerConfig // lazy server configs not yet started
	secrets       config.Secrets
	isolationMode string // global default isolation mode
	mu            sync.RWMutex
	reqID         atomic.Int64

	// toolsChanged is set by forge_load/forge_unload handlers.
	// Run() checks it after each response and sends notifications/tools/list_changed.
	toolsChanged bool
}

// New creates a Gateway. Pinned and available servers get ChildServer instances;
// lazy servers are deferred until forge_load is called.
func New(servers []config.ServerConfig, secrets config.Secrets, isolationMode string) *Gateway {
	g := &Gateway{secrets: secrets, isolationMode: isolationMode}
	for _, s := range servers {
		if !s.Enabled {
			continue
		}
		if s.EffectiveContext() == config.ContextLazy {
			g.lazyConfigs = append(g.lazyConfigs, s)
			continue
		}
		child := g.newChildServer(s)
		if s.EffectiveContext() == config.ContextPinned {
			child.loaded = true
		}
		g.children = append(g.children, child)
	}
	return g
}

// newChildServer builds a ChildServer (does not start it).
func (g *Gateway) newChildServer(s config.ServerConfig) *ChildServer {
	env := os.Environ()
	for k, v := range s.Env {
		env = append(env, k+"="+v)
	}
	for _, secretKey := range s.Secrets {
		if val, ok := g.secrets[secretKey]; ok {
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

	// Apply isolation. Per-server setting overrides the global mode.
	isoMode := s.Isolation
	if isoMode == "" {
		isoMode = g.isolationMode
	}
	backend := isolation.SelectBackend(isoMode)
	opts := isolation.Options{
		InstallPath:    s.InstallPath,
		IsolateNetwork: s.IsolateNetwork,
	}
	if err := backend.Prepare(child.Cmd, opts); err != nil {
		fmt.Fprintf(os.Stderr, "[forge] warning: isolation setup for %q failed (%s): %v\n",
			s.Name, backend.Name(), err)
	} else {
		fmt.Fprintf(os.Stderr, "[forge] isolation: %s → %s\n", s.Name, backend.Name())
	}

	return child
}

// Start launches all pinned and available child servers.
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

	go child.readLoop(bufio.NewReader(stdout))

	// MCP initialization handshake.
	resp, err := child.request("initialize", map[string]interface{}{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]interface{}{},
		"clientInfo":      map[string]interface{}{"name": "forge-gateway", "version": "0.1.0"},
	})
	if err != nil {
		return fmt.Errorf("initialize: %w", err)
	}
	if resp.Error != nil {
		return fmt.Errorf("initialize error: %s", resp.Error.Message)
	}

	child.send(NewNotification("notifications/initialized", nil))

	if toolsResp, err := child.request("tools/list", map[string]interface{}{}); err == nil && toolsResp.Error == nil {
		var result struct {
			Tools []ToolInfo `json:"tools"`
		}
		if ParseResult(toolsResp, &result) == nil {
			child.Tools = result.Tools
		}
	}

	if resResp, err := child.request("resources/list", map[string]interface{}{}); err == nil && resResp.Error == nil {
		var result struct {
			Resources []ResourceInfo `json:"resources"`
		}
		if ParseResult(resResp, &result) == nil {
			child.Resources = result.Resources
		}
	}

	if promptsResp, err := child.request("prompts/list", map[string]interface{}{}); err == nil && promptsResp.Error == nil {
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

// createAndStartChild_nolock builds, starts, and handshakes a new child from cfg.
// Does NOT modify g.children or g.lazyConfigs — caller manages those.
// Safe to call without holding g.mu.
func (g *Gateway) createAndStartChild_nolock(cfg config.ServerConfig) (*ChildServer, error) {
	child := g.newChildServer(cfg)
	if err := g.startChild(child); err != nil {
		return nil, err
	}
	child.loaded = true
	return child, nil
}

// Stop gracefully shuts down all running child servers.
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
// After each response it flushes any pending tools/list_changed notification.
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

		// Flush tools/list_changed notification set by forge_load / forge_unload.
		// Safe without a mutex: Run() is the only writer to stdout, and toolsChanged
		// is only set from within handleRequest (same goroutine).
		if g.toolsChanged {
			g.toolsChanged = false
			WriteMessage(os.Stdout, NewNotification("notifications/tools/list_changed", nil))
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
		return ErrorResponse(req.ID, CodeMethodNotFound,
			fmt.Sprintf("method not found: %s", req.Method))
	}
}

// ── Tool list ──────────────────────────────────────────────────────────────

func (g *Gateway) handleToolsList(req *Request) Response {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var tools []ToolInfo

	// Forge meta-tools (always present).
	tools = append(tools,
		g.forgeLoadTool(),
		g.forgeUnloadTool(),
		g.forgeServersTool(),
	)

	// Child tools: pinned always, available/lazy only when loaded.
	for _, child := range g.children {
		if child.Config.EffectiveContext() == config.ContextPinned || child.loaded {
			tools = append(tools, child.Tools...)
		}
	}

	return SuccessResponse(req.ID, map[string]interface{}{"tools": tools})
}

// ── Forge meta-tool descriptors (called under RLock) ──────────────────────

func (g *Gateway) forgeLoadTool() ToolInfo {
	var sb strings.Builder
	sb.WriteString("Load an MCP server to make its full tools available in this session.\n")

	var availLines []string
	for _, child := range g.children {
		if child.Config.EffectiveContext() != config.ContextPinned && !child.loaded {
			names := make([]string, len(child.Tools))
			for i, t := range child.Tools {
				names[i] = t.Name
			}
			availLines = append(availLines,
				fmt.Sprintf("  %s: [%s]", child.Config.Name, strings.Join(names, ", ")))
		}
	}
	if len(availLines) > 0 {
		sb.WriteString("\nAvailable (not loaded):\n")
		for _, l := range availLines {
			sb.WriteString(l + "\n")
		}
	}

	if len(g.lazyConfigs) > 0 {
		sb.WriteString("\nLazy (will start on load):\n")
		for _, lc := range g.lazyConfigs {
			sb.WriteString(fmt.Sprintf("  %s\n", lc.Name))
		}
	}

	return ToolInfo{
		Name:        "forge_load",
		Description: sb.String(),
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"server": {"type": "string", "description": "Name of the server to load"}
			},
			"required": ["server"]
		}`),
	}
}

func (g *Gateway) forgeUnloadTool() ToolInfo {
	var sb strings.Builder
	sb.WriteString("Unload a loaded MCP server to remove its tools from context.\n")

	var loaded []string
	for _, child := range g.children {
		if child.Config.EffectiveContext() != config.ContextPinned && child.loaded {
			loaded = append(loaded, child.Config.Name)
		}
	}
	if len(loaded) > 0 {
		sb.WriteString("\nCurrently loaded (can be unloaded):\n")
		for _, n := range loaded {
			sb.WriteString("  " + n + "\n")
		}
	}

	return ToolInfo{
		Name:        "forge_unload",
		Description: sb.String(),
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"server": {"type": "string", "description": "Name of the server to unload"}
			},
			"required": ["server"]
		}`),
	}
}

func (g *Gateway) forgeServersTool() ToolInfo {
	return ToolInfo{
		Name:        "forge_servers",
		Description: "List all forge-managed servers with their current state (pinned/loaded/available/lazy).",
		InputSchema: json.RawMessage(`{"type": "object", "properties": {}}`),
	}
}

// ── Tool call routing ──────────────────────────────────────────────────────

func (g *Gateway) handleToolsCall(req *Request) Response {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return ErrorResponse(req.ID, CodeInvalidParams, "invalid params")
	}

	// Route forge meta-tools before any child lookup.
	switch params.Name {
	case "forge_load":
		return g.handleForgeLoad(req, params.Arguments)
	case "forge_unload":
		return g.handleForgeUnload(req, params.Arguments)
	case "forge_servers":
		return g.handleForgeServers(req)
	}

	// Child tool routing.
	g.mu.RLock()
	var owner *ChildServer
	for _, child := range g.children {
		if child.Config.EffectiveContext() != config.ContextPinned && !child.loaded {
			continue // tools not currently exposed
		}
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
		return ErrorResponse(req.ID, CodeMethodNotFound,
			fmt.Sprintf("tool not found: %s", params.Name))
	}
	return g.forwardToChild(owner, req)
}

// ── Forge meta-tool handlers ───────────────────────────────────────────────

func (g *Gateway) handleForgeLoad(req *Request, args json.RawMessage) Response {
	var a struct {
		Server string `json:"server"`
	}
	if err := json.Unmarshal(args, &a); err != nil || a.Server == "" {
		return ErrorResponse(req.ID, CodeInvalidParams, "missing required argument: server")
	}

	g.mu.Lock()

	// Case 1: available child, not yet loaded → promote it.
	for _, child := range g.children {
		if child.Config.Name == a.Server {
			tier := child.Config.EffectiveContext()
			if tier == config.ContextPinned {
				g.mu.Unlock()
				return SuccessResponse(req.ID, textContent(
					fmt.Sprintf("Server %q is pinned — its tools are always available.", a.Server)))
			}
			if child.loaded {
				g.mu.Unlock()
				return SuccessResponse(req.ID, textContent(
					fmt.Sprintf("Server %q is already loaded (%d tools).", a.Server, len(child.Tools))))
			}
			child.loaded = true
			g.toolsChanged = true
			g.mu.Unlock()
			return SuccessResponse(req.ID, textContent(
				fmt.Sprintf("Loaded %q — %d tools now available.", a.Server, len(child.Tools))))
		}
	}

	// Case 2: lazy config not yet started → start it now.
	for i, lc := range g.lazyConfigs {
		if lc.Name == a.Server {
			// Drop the write lock before the blocking start call.
			g.mu.Unlock()

			child, err := g.createAndStartChild_nolock(lc)
			if err != nil {
				return ErrorResponse(req.ID, CodeInternalError,
					fmt.Sprintf("failed to start %q: %v", a.Server, err))
			}

			g.mu.Lock()
			g.children = append(g.children, child)
			g.lazyConfigs = append(g.lazyConfigs[:i], g.lazyConfigs[i+1:]...)
			g.toolsChanged = true
			g.mu.Unlock()

			return SuccessResponse(req.ID, textContent(
				fmt.Sprintf("Started and loaded %q — %d tools now available.", a.Server, len(child.Tools))))
		}
	}

	g.mu.Unlock()
	return ErrorResponse(req.ID, CodeInvalidParams,
		fmt.Sprintf("unknown server %q — use forge_servers to see available servers", a.Server))
}

func (g *Gateway) handleForgeUnload(req *Request, args json.RawMessage) Response {
	var a struct {
		Server string `json:"server"`
	}
	if err := json.Unmarshal(args, &a); err != nil || a.Server == "" {
		return ErrorResponse(req.ID, CodeInvalidParams, "missing required argument: server")
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	for _, child := range g.children {
		if child.Config.Name == a.Server {
			if child.Config.EffectiveContext() == config.ContextPinned {
				return ErrorResponse(req.ID, CodeInvalidParams,
					fmt.Sprintf("server %q is pinned and cannot be unloaded", a.Server))
			}
			if !child.loaded {
				return SuccessResponse(req.ID, textContent(
					fmt.Sprintf("Server %q is already unloaded.", a.Server)))
			}
			child.loaded = false
			g.toolsChanged = true
			return SuccessResponse(req.ID, textContent(
				fmt.Sprintf("Unloaded %q — %d tools removed from context.", a.Server, len(child.Tools))))
		}
	}

	return ErrorResponse(req.ID, CodeInvalidParams,
		fmt.Sprintf("unknown server: %s", a.Server))
}

func (g *Gateway) handleForgeServers(req *Request) Response {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("%-24s  %-10s  %-12s  %s\n", "NAME", "TIER", "STATE", "TOOLS"))
	sb.WriteString(strings.Repeat("─", 56) + "\n")

	for _, child := range g.children {
		tier := child.Config.EffectiveContext()
		state := "available"
		if tier == config.ContextPinned {
			state = "pinned"
		} else if child.loaded {
			state = "loaded"
		}
		sb.WriteString(fmt.Sprintf("%-24s  %-10s  %-12s  %d\n",
			child.Config.Name, tier, state, len(child.Tools)))
	}

	for _, lc := range g.lazyConfigs {
		sb.WriteString(fmt.Sprintf("%-24s  %-10s  %-12s  %s\n",
			lc.Name, "lazy", "not started", "?"))
	}

	return SuccessResponse(req.ID, textContent(sb.String()))
}

// ── Resource and prompt routing (unchanged) ────────────────────────────────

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
		return ErrorResponse(req.ID, CodeMethodNotFound,
			fmt.Sprintf("resource not found: %s", params.URI))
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

// ── Child forwarding ───────────────────────────────────────────────────────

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
		resp.ID = req.ID
		return resp
	case <-time.After(30 * time.Second):
		return ErrorResponse(req.ID, CodeInternalError,
			fmt.Sprintf("timeout forwarding to %s", child.Config.Name))
	}
}

// ── Helpers ────────────────────────────────────────────────────────────────

// textContent wraps a string in MCP tool result content format.
func textContent(text string) map[string]interface{} {
	return map[string]interface{}{
		"content": []map[string]interface{}{
			{"type": "text", "text": text},
		},
	}
}
