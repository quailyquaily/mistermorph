package mcphost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/quailyquaily/mistermorph/tools"
)

type hostTestTool struct {
	name string
}

func (t hostTestTool) Name() string          { return t.name }
func (hostTestTool) Description() string     { return "test tool" }
func (hostTestTool) ParameterSchema() string { return `{}` }
func (hostTestTool) Execute(context.Context, map[string]any) (string, error) {
	return "ok", nil
}

func TestRegisterHostToolsReturnsCollisionAndCleansHost(t *testing.T) {
	reg := tools.NewRegistry()
	original := hostTestTool{name: "duplicate"}
	if err := reg.Register(original); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	host := &Host{tools: []tools.Tool{
		hostTestTool{name: "fresh"},
		hostTestTool{name: "duplicate"},
	}}

	err := RegisterHostTools(host, reg)
	if err == nil {
		t.Fatal("RegisterHostTools() error = nil, want collision error")
	}
	if !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("RegisterHostTools() error = %q, want tool name", err)
	}
	got, ok := reg.Get("duplicate")
	if !ok || got != original {
		t.Fatalf("registry tool = %v, want original tool", got)
	}
	if got := host.Tools(); len(got) != 0 {
		t.Fatalf("host tools after collision = %v, want closed host", got)
	}
	if _, ok := reg.Get("fresh"); ok {
		t.Fatal("tool registered before collision was not rolled back")
	}
}

func TestConnectRunsServersConcurrentlyAndPreservesOrder(t *testing.T) {
	arrived := &atomic.Int32{}
	bothArrived := make(chan struct{})
	var once sync.Once

	makeBarrierServer := func(toolName string) string {
		server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil)
		mcp.AddTool(server, &mcp.Tool{Name: toolName, Description: "tool " + toolName}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, struct{}, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, struct{}{}, nil
		})
		handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
		var firstHit atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if firstHit.CompareAndSwap(false, true) {
				if arrived.Add(1) >= 2 {
					once.Do(func() { close(bothArrived) })
				}
				select {
				case <-bothArrived:
				case <-r.Context().Done():
					return
				}
			}
			handler.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}

	urlA := makeBarrierServer("alpha")
	urlB := makeBarrierServer("beta")

	host, err := Connect(context.Background(), []ServerConfig{
		httpServerConfig("first", urlA),
		httpServerConfig("second", urlB),
	}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = host.Close() })

	servers := host.Servers()
	if len(servers) != 2 || servers[0].Config.Name != "first" || servers[1].Config.Name != "second" {
		t.Fatalf("Servers() = %+v, want [first second]", servers)
	}
	toolsList := host.Tools()
	if len(toolsList) != 2 || toolsList[0].Name() != "mcp_first__alpha" || toolsList[1].Name() != "mcp_second__beta" {
		t.Fatalf("Tools() = [%s, %s], want [mcp_first__alpha, mcp_second__beta]", toolsList[0].Name(), toolsList[1].Name())
	}
}
