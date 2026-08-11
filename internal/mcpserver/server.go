// Package mcpserver exposes a QMK/VIA keyboard to MCP clients.
//
// Read-only tools are always available. Tools that write to the keyboard are
// registered only when Config.AllowWrite is set, so a misbehaving client cannot
// leave the operator unable to type.
package mcpserver

import (
	"context"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yindia/qmkmcp/internal/device"
	"github.com/yindia/qmkmcp/internal/via"
)

// Version is reported to MCP clients during initialization.
//
// It is a var rather than a const so release builds can stamp the real tag in
// with -ldflags "-X ...mcpserver.Version=v1.2.3". The default is what a plain
// `go build` produces.
var Version = "dev"

// callTimeout bounds a single tool invocation. A healthy VIA exchange completes
// in milliseconds; this only guards against a wedged or unplugged device.
const callTimeout = 15 * time.Second

// Config describes which keyboard to drive and what the server may do to it.
type Config struct {
	// Filter narrows discovery when several QMK keyboards are attached. The
	// zero value matches any of them.
	Filter device.Filter
	// Serial pins the server to one keyboard by serial number.
	Serial string
	// AllowWrite registers the tools that modify the keyboard.
	AllowWrite bool
	// MatrixRows and MatrixCols give the switch matrix geometry. The VIA
	// protocol does not report it, so full-layer reads depend on these.
	MatrixRows int
	MatrixCols int
}

// keyboard is the connection a Server drives. The device.Manager satisfies it;
// tests supply a stand-in so tool logic can be exercised without hardware.
type keyboard interface {
	via.Transport
	Info(ctx context.Context) (device.Info, error)
	Close() error
}

// Server holds the keyboard connection shared by every tool.
type Server struct {
	cfg    Config
	kb     keyboard
	client *via.Client

	// lightingMu guards the cached lighting channel, which is discovered once
	// per process because it is fixed by the firmware build.
	lightingMu sync.Mutex
	lighting   *via.Lighting
}

// New builds a Server that talks to a real keyboard over USB.
func New(cfg Config) *Server {
	return newServer(cfg, device.NewManager(device.Options{
		Filter: cfg.Filter,
		Serial: cfg.Serial,
	}))
}

// newServer builds a Server over any keyboard connection.
func newServer(cfg Config, kb keyboard) *Server {
	return &Server{
		cfg:    cfg,
		kb:     kb,
		client: via.NewClient(kb),
	}
}

// Close releases the keyboard handle.
func (s *Server) Close() error { return s.kb.Close() }

// MCPServer returns an MCP server with every permitted tool registered.
func (s *Server) MCPServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "qmk",
		Title:   "QMK / VIA Keyboard",
		Version: Version,
	}, nil)

	s.registerInfoTools(srv)
	s.registerLightingTools(srv)
	s.registerKeymapTools(srv)
	s.registerMacroTools(srv)
	s.registerAdminTools(srv)
	return srv
}

// Run serves MCP over stdin/stdout until the client disconnects or ctx ends.
func (s *Server) Run(ctx context.Context) error {
	return s.MCPServer().Run(ctx, &mcp.StdioTransport{})
}

// resolveLighting returns the firmware's lighting channel, discovering it on
// first use.
func (s *Server) resolveLighting(ctx context.Context) (via.Lighting, error) {
	s.lightingMu.Lock()
	defer s.lightingMu.Unlock()

	if s.lighting != nil {
		return *s.lighting, nil
	}
	detected, err := s.client.DetectLighting(ctx)
	if err != nil {
		return via.Lighting{}, err
	}
	s.lighting = &detected
	return detected, nil
}

// readOnly and mutating annotate tools so clients can distinguish safe reads
// from writes that change the keyboard.
func readOnly(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:        title,
		ReadOnlyHint: true,
	}
}

func mutating(title string, destructive bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    false,
		DestructiveHint: &destructive,
	}
}

// withTimeout bounds a tool handler so an unplugged keyboard surfaces an error
// instead of hanging the client.
func withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, callTimeout)
}
