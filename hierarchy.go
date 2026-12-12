package main

import (
	"fmt"
	"os"
	"os/exec"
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
func (n *Node) HasRepo() bool   { return n.Storage != "" }
func (n *Node) IsApp() bool     { return n.Kind == App }
func (n *Node) IsProject() bool { return n.Kind == Project }
func (n *Node) IsGroup() bool   { return n.Kind == Group && n.Path != "" }
func (n *Node) Permits(k Kind) bool {
	if n.Path == "" {
		return k == Group
	}
	return (n.IsGroup() && (k == Group || k == Project)) || (n.IsProject() && k == App)
}
func (n *Node) CanEnableRepo() bool {
	if !n.IsProject() || n.HasRepo() {
		return false
	}
	for _, child := range n.Children {
		// Algunas instalaciones antiguas ya usan la ruta corta para una aplicación.
		if child.Storage == n.Path {
			return false
		}
	}
	return true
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
	if n.HasRepo() {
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
	_, err := db.Exec("UPDATE nodes SET kind=?,storage=path WHERE kind=?", Project, legacyProject)
	check(err)
}

// Activar un proyecto existente conserva los repositorios y permisos de sus aplicaciones.
func enableProjectRepo(user, path string) string {
	if role(user, path) != 3 {
		return "Necesitás administración del proyecto."
	}
	tx, err := db.Begin()
	if err != nil {
		return "Base no disponible."
	}
	defer tx.Rollback()
	var canonical string
	if tx.QueryRow("SELECT path FROM nodes WHERE path=? AND kind=? AND storage IS NULL FOR UPDATE", path, Project).Scan(&canonical) != nil || canonical != path {
		return "Elegí un proyecto sin repositorio propio."
	}
	if _, err = tx.Exec("UPDATE nodes SET storage=path WHERE path=?", path); err != nil {
		return "La ruta Git ya está en uso. Revisá las aplicaciones del proyecto."
	}
	if msg := initRepository(path); msg != "" {
		return msg
	}
	if tx.Commit() != nil {
		return "No se pudo guardar."
	}
	return ""
}

func initRepository(path string) string {
	if _, err := os.Lstat(repo(path)); !os.IsNotExist(err) {
		return "La ubicación del repositorio no está disponible."
	}
	if exec.Command("git", "init", "--bare", "-b", "main", repo(path)).Run() != nil {
		return "Error al crear el repositorio."
	}
	return ""
}
