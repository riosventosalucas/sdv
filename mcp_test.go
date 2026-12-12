package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPScope(t *testing.T) {
	a := Agent{Scope: "equipo/web"}
	for path, want := range map[string]bool{"equipo/web": true, "equipo/web/app": true, "equipo/web-privada/app": false, "equipo": false, "": false} {
		if a.allows(path) != want {
			t.Errorf("alcance incorrecto en %q", path)
		}
	}
}
func TestMCPRejectsUnauthenticated(t *testing.T) {
	h := mcpHandler()
	for from, status := range map[string]int{"": 401, "https://external.invalid": 403} {
		req := httptest.NewRequest("POST", "/mcp", nil)
		req.Header.Set("Origin", from)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Errorf("estado %d, esperado %d", rec.Code, status)
		}
	}
}
func TestMCPPermissions(t *testing.T) {
	for _, propose := range []bool{false, true} {
		ctx := context.Background()
		server := agentServer(propose)
		handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
		srv := httptest.NewServer(handler)
		defer srv.Close()
		client := mcp.NewClient(&mcp.Implementation{Name: "sdv-test", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
		if err != nil {
			t.Fatal(err)
		}
		result, err := session.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		writes := 0
		for _, tool := range result.Tools {
			if !tool.Annotations.ReadOnlyHint {
				writes++
				if tool.Name != "create_merge_request" {
					t.Fatal(tool.Name)
				}
			}
		}
		if (writes == 1) != propose || len(result.Tools)-writes != 10 {
			t.Fatalf("herramientas inesperadas: %d", len(result.Tools))
		}
		session.Close()
	}
}
