package common

import (
	"context"
	"fmt"
	"log"
	"net"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DialServer connects an in-memory MCP client to server.
// The returned cleanup closes the client session. Server.Connect must run
// before the client connects, which this function does.
func DialServer(ctx context.Context, server *mcp.Server) (*mcp.ClientSession, func(), error) {
	if server == nil {
		return nil, nil, fmt.Errorf("dial MCP server: nil server")
	}
	// CLI calls previously invoked handlers directly, with no size cap on
	// arguments or results. Disable the SDK's frame limit on this local pipe.
	serverConn, clientConn := net.Pipe()
	serverTransport := &mcp.IOTransport{Reader: serverConn, Writer: serverConn, MaxLineLength: -1}
	clientTransport := &mcp.IOTransport{Reader: clientConn, Writer: clientConn, MaxLineLength: -1}
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		closeSession("MCP server pipe", serverConn.Close)
		closeSession("MCP client pipe", clientConn.Close)
		return nil, nil, fmt.Errorf("connect MCP server: %w", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "gsuite-mcp-client", Version: "0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		closeSession("MCP client pipe", clientConn.Close)
		closeSession("MCP server", serverSession.Close)
		return nil, nil, fmt.Errorf("connect MCP client: %w", err)
	}
	cleanup := func() {
		closeSession("MCP client", clientSession.Close)
		closeSession("MCP server", serverSession.Close)
	}
	return clientSession, cleanup, nil
}

// ListServerTools returns every tool registered on server, following pagination.
func ListServerTools(ctx context.Context, server *mcp.Server) ([]*mcp.Tool, error) {
	session, cleanup, err := DialServer(ctx, server)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	var all []*mcp.Tool
	var cursor string
	for {
		result, err := session.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, fmt.Errorf("list tools: %w", err)
		}
		all = append(all, result.Tools...)
		if result.NextCursor == "" || result.NextCursor == cursor {
			return all, nil
		}
		cursor = result.NextCursor
	}
}

// CallTool invokes one registered tool over an in-memory session.
// Arguments are sent as a JSON object. A nil args map is an empty object.
func CallTool(ctx context.Context, server *mcp.Server, name string, args map[string]any) (*mcp.CallToolResult, error) {
	session, cleanup, err := DialServer(ctx, server)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		return nil, fmt.Errorf("call tool %s: %w", name, err)
	}
	return result, nil
}

func closeSession(name string, close func() error) {
	if err := close(); err != nil {
		log.Printf("close %s session: %v", name, err)
	}
}
