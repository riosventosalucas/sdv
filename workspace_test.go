package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkspace(t *testing.T) {
	group := &Node{Kind: Group, Path: "equipo", Level: 1}
	project := &Node{Kind: Project, Path: "equipo/principal", Storage: "equipo/principal", Level: 3}
	app := &Node{Kind: App, Path: "equipo/principal/web", Storage: "equipo/principal/web", Level: 3}
	p := &Page{User: "ana", Root: &Node{}, All: []*Node{group, project, app}, Repositories: []*Node{project, app}}
	p.tree(p.All, "")
	if p.Creation("group").Root || len(p.Creation("project").Parents) != 0 || len(p.Creation("app").Parents) != 1 {
		t.Fatal("incorrect creation permissions")
	}
	var out bytes.Buffer
	if err := view.Execute(&out, p); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`data-repo="equipo/principal"`, "principal / web", `data-open="app"`, `href="/?tab=reviews"`} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("missing %s", part)
		}
	}
	if strings.Contains(out.String(), `data-open="project"`) {
		t.Fatal("read-only group offered for creation")
	}
	app.Storage = "equipo/principal"
	app.Path = "equipo/principal/principal"
	if app.RepoTitle() != "principal" {
		t.Fatal("legacy storage title")
	}
}

func TestStaticRevalidation(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/ui.css", nil)
	rec := httptest.NewRecorder()
	static(rec, req)
	if rec.Code != 200 || rec.Header().Get("ETag") == "" {
		t.Fatal("missing validator")
	}
	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	rec = httptest.NewRecorder()
	static(rec, req)
	if rec.Code != 304 || rec.Body.Len() != 0 {
		t.Fatal("unchanged asset sent twice")
	}
}
