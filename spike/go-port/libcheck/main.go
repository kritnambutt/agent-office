// libcheck runs each library the Go office would build on once, end to end, so the choice in
// docs/go-port.md rests on code that ran rather than on READMEs:
//
//   - github.com/aymanbagabas/go-pty: a PTY (ConPTY on Windows), spawn, resize, read, exit code
//   - github.com/coder/websocket: a WebSocket server and client, text frames both ways
//   - github.com/modelcontextprotocol/go-sdk: an MCP server with one tool, called by an MCP client
//
//	go run .
package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/aymanbagabas/go-pty"
	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func check(name string, err error) {
	if err != nil {
		fmt.Printf("FAIL %s: %v\n", name, err)
		os.Exit(1)
	}
	fmt.Printf("ok   %s\n", name)
}

func ptyCheck() error {
	p, err := pty.New()
	if err != nil {
		return err
	}
	defer p.Close()
	if err := p.Resize(100, 30); err != nil {
		return err
	}
	cmd := p.Command("sh", "-c", `stty size; printf '\033[1mbold\033[0m ภาษาไทย\n'; exit 3`)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	if err := cmd.Start(); err != nil {
		return err
	}
	out := make(chan string)
	go func() {
		b, _ := io.ReadAll(p)
		out <- string(b)
	}()
	werr := cmd.Wait()
	p.Close()
	got := <-out
	if !strings.Contains(got, "30 100") || !strings.Contains(got, "\x1b[1mbold") || !strings.Contains(got, "ภาษาไทย") {
		return fmt.Errorf("unexpected output %q", got)
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 3 {
		return fmt.Errorf("exit code: %v", werr)
	}
	return nil
}

func wsCheck() error {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			typ, b, err := c.Read(r.Context())
			if err != nil {
				return
			}
			c.Write(r.Context(), typ, append([]byte("echo:"), b...))
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		return err
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"t":"hello"}`)); err != nil {
		return err
	}
	_, b, err := c.Read(ctx)
	if err != nil {
		return err
	}
	if string(b) != `echo:{"t":"hello"}` {
		return fmt.Errorf("got %q", b)
	}
	return c.Close(websocket.StatusNormalClosure, "")
}

type hireArgs struct {
	Name string `json:"name" jsonschema:"who to hire"`
}

func mcpCheck() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := mcp.NewServer(&mcp.Implementation{Name: "office-workers", Version: "0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "hire_worker", Description: "Hire a worker"},
		func(ctx context.Context, req *mcp.CallToolRequest, a hireArgs) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "hired " + a.Name}}}, nil, nil
		})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return err
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "check", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		return err
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	if len(tools.Tools) != 1 || tools.Tools[0].InputSchema == nil {
		return fmt.Errorf("tools: %+v", tools.Tools)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "hire_worker", Arguments: map[string]any{"name": "Ada"}})
	if err != nil {
		return err
	}
	if t, ok := res.Content[0].(*mcp.TextContent); !ok || t.Text != "hired Ada" {
		return fmt.Errorf("result: %+v", res.Content)
	}
	return nil
}

func main() {
	check("pty: spawn, resize, read, exit code (go-pty)", ptyCheck())
	check("websocket: accept, dial, text both ways (coder/websocket)", wsCheck())
	check("mcp: server tool listed with schema and called (go-sdk)", mcpCheck())
}
