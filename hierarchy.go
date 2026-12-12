package main

import (
	"fmt"
	"strings"
)

type Kind int

const (
	Group Kind = iota
	legacyProject
	Project
	App
)

func (k Kind) String() string {
	return [...]string{"Grupo", "Anterior", "Proyecto", "Aplicación"}[k]
}

type Node struct {
	Path, Storage  string
	Kind           Kind
	Level          int
	Children       []*Node
	Selected, Open bool
}

func (n *Node) Name() string    { return n.Path[strings.LastIndex(n.Path, "/")+1:] }
func (n *Node) IsApp() bool     { return n.Kind == App }
func (n *Node) IsProject() bool { return n.Kind == Project }
func (n *Node) IsGroup() bool   { return n.Kind == Group && n.Path != "" }
func (n *Node) Permits(k Kind) bool {
	if n.Path == "" {
		return k == Group
	}
	return (n.IsGroup() && (k == Group || k == Project)) || (n.IsProject() && k == App)
}
func (n *Node) Count(k Kind) int {
	count := 0
	for _, c := range n.Children {
		if c.Kind == k {
			count++
		}
	}
	return count
}
func (n *Node) Summary() string {
	if n.IsApp() {
		return "Repositorio Git"
	}
	if n.IsProject() {
		return fmt.Sprintf("%d apps", len(n.Children))
	}
	return fmt.Sprintf("%d subgrupos · %d proyectos", n.Count(Group), n.Count(Project))
}

// Paths are loaded in lexical order, so visible parents precede their children.
// A direct grant can expose a subtree without exposing its ancestors.
func (p *Page) tree(nodes []*Node, path string) {
	visible := map[string]*Node{"": p.Root}
	for _, n := range nodes {
		parent := p.Root
		if i := strings.LastIndex(n.Path, "/"); i >= 0 && visible[n.Path[:i]] != nil {
			parent = visible[n.Path[:i]]
		}
		parent.Children = append(parent.Children, n)
		visible[n.Path] = n
		n.Selected = n.Path == path
		n.Open = n.Selected || strings.HasPrefix(path, n.Path+"/") || path == ""
		if n.Open && path != "" && !n.Selected {
			p.Crumbs = append(p.Crumbs, n)
		}
	}
	p.Current = visible[path]
}

// The original boolean values 0 and 1 identify groups and unmigrated projects.
// Keep the original repository and OCI paths so clones, images and jobs survive.
func migrateNodes() {
	var legacy int
	check(db.QueryRow("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='nodes' AND column_name='project'").Scan(&legacy))
	if legacy > 0 {
		_, err := db.Exec("ALTER TABLE nodes CHANGE project kind TINYINT NOT NULL, ADD storage VARCHAR(512) UNIQUE")
		check(err)
	}
	tx, err := db.Begin()
	check(err)
	defer tx.Rollback()
	_, err = tx.Exec("INSERT INTO nodes(path,kind,storage) SELECT CONCAT(path,'/principal'),?,path FROM nodes WHERE kind=?", App, legacyProject)
	check(err)
	_, err = tx.Exec("UPDATE nodes SET kind=? WHERE kind=?", Project, legacyProject)
	check(err)
	check(tx.Commit())
}
