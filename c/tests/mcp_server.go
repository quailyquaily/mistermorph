//go:build ignore

// Interoperability with the Go SDK used by Morph.
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	s := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	type input struct {
		Value string `json:"value"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "echo", Description: "echo input"}, func(_ context.Context, _ *mcp.CallToolRequest, in input) (*mcp.CallToolResult, struct{}, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: in.Value}}}, struct{}{}, nil
	})
	if len(os.Args) == 1 {
		if err := s.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
			panic(err)
		}
		return
	}
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	defer httpServer.Close()
	fmt.Println(httpServer.URL)
	var b [1]byte
	os.Stdin.Read(b[:])
}
