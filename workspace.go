package main

import (
	"sort"
	"strings"
)

type workspaceMR struct {
	ID                                         int
	Path, Title, Author, Source, Target, State string
}

func (p *Page) Section() string {
	if p.Current != nil && p.Current.Path != "" {
		return p.Current.Name()
	}
	return map[string]string{"": "Inicio", "groups": "Grupos", "projects": "Proyectos", "apps": "Aplicaciones", "pipelines": "Pipelines", "reviews": "Merge requests", "users": "Usuarios", "mcp": "Agentes MCP", "keys": "Claves SSH"}[p.Tab]
}
func (p *Page) Home() bool { return p.Current != nil && p.Current.Path == "" && p.Tab == "" }
func (p *Page) CanCreate() bool {
	if p.Admin {
		return true
	}
	for _, n := range p.All {
		if n.Level == 3 && !n.IsApp() {
			return true
		}
	}
	return false
}

// Los agregados se filtran en MySQL antes de limitar los resultados.
const visibleRepos = ` (? OR EXISTS(SELECT 1 FROM grants_sdv g WHERE g.name=? AND g.level>0 AND (g.path=n.path OR LOCATE(CONCAT(g.path,'/'),n.path)=1))) `

func (p *Page) overview() error {
	byPath := map[string]*Node{}
	for _, n := range p.All {
		byPath[n.Path] = n
		switch n.Kind {
		case Group:
			p.Groups++
		case Project:
			p.Projects++
		case App:
			p.Apps++
		}
		if n.HasRepo() {
			p.Repositories = append(p.Repositories, n)
		}
	}
	if len(p.Repositories) == 0 {
		return nil
	}
	if p.Home() || p.Tab == "pipelines" {
		limit := 50
		if p.Home() {
			limit = 5
		}
		rows, e := db.Query(`SELECT j.id,n.path,COALESCE(c.branch,'main'),LEFT(j.rev,8),j.state,COALESCE(DATE_FORMAT(j.started,'%Y-%m-%dT%H:%i:%sZ'),'')
 FROM jobs j JOIN nodes n ON n.storage=j.path LEFT JOIN ci_plans c ON c.job=j.id
 WHERE `+visibleRepos+`ORDER BY j.id DESC LIMIT ?`, p.Admin, p.User, limit)
		if e != nil {
			return e
		}
		defer rows.Close()
		recent := map[string]int{}
		for rows.Next() {
			var j Job
			if e = rows.Scan(&j.ID, &j.Path, &j.Branch, &j.Rev, &j.State, &j.Date); e != nil {
				return e
			}
			if node := byPath[j.Path]; node != nil {
				j.Name = node.RepoTitle()
			} else {
				continue
			}
			p.Jobs = append(p.Jobs, j)
			if recent[j.Path] == 0 {
				recent[j.Path] = j.ID
			}
		}
		if e = rows.Err(); e != nil {
			return e
		}
		sort.SliceStable(p.Repositories, func(i, j int) bool { return recent[p.Repositories[i].Path] > recent[p.Repositories[j].Path] })
	}
	if p.Home() || p.Tab == "reviews" {
		query := `SELECT m.id,n.path,m.title,m.author,m.src,m.dst,m.state,COUNT(*) OVER()
 FROM merge_requests m JOIN nodes n ON n.storage=m.path WHERE ` + visibleRepos
		if p.Home() {
			query += " AND m.state='abierta' ORDER BY m.id DESC LIMIT 3"
		} else {
			query += " ORDER BY m.id DESC LIMIT 50"
		}
		rows, e := db.Query(query, p.Admin, p.User)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var mr workspaceMR
			if e = rows.Scan(&mr.ID, &mr.Path, &mr.Title, &mr.Author, &mr.Source, &mr.Target, &mr.State, &p.ReviewCount); e != nil {
				return e
			}
			p.Inbox = append(p.Inbox, mr)
		}
		return rows.Err()
	}
	return nil
}

func (n *Node) RepoTitle() string {
	if !n.IsApp() {
		return n.Name()
	}
	parent := strings.TrimSuffix(n.Path, "/"+n.Name())
	project := parent[strings.LastIndexByte(parent, '/')+1:]
	if n.Storage == parent {
		return project
	}
	return project + " / " + n.Name()
}

type createDialog struct {
	Kind         string
	Parents      []*Node
	Root, Global bool
}

func (p *Page) Creation(kind string) createDialog {
	d := createDialog{Kind: kind, Global: p.Current.Path == "", Root: kind == "group" && p.Admin}
	if d.Global {
		for _, n := range p.All {
			if n.Level == 3 && ((kind == "app" && n.IsProject()) || (kind != "app" && n.IsGroup())) {
				d.Parents = append(d.Parents, n)
			}
		}
	}
	return d
}
