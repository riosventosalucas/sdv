package main

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

var md = goldmark.New(goldmark.WithExtensions(extension.GFM))

func markdown(text string) template.HTML {
	var out bytes.Buffer
	// Goldmark's safe renderer omits raw HTML and unsafe URLs.
	if md.Convert([]byte(text), &out) != nil {
		return ""
	}
	return template.HTML(out.String())
}
func heads(path string) map[string]string {
	refs := map[string]string{}
	for _, line := range strings.Split(git(path, "for-each-ref", "--format=%(refname:strip=2) %(objectname)", "refs/heads/"), "\n") {
		name, id, ok := strings.Cut(line, " ")
		if ok {
			refs[name] = id
		}
	}
	return refs
}

type MR struct {
	ID                                               int
	Title, Author, Source, Target, State, Base, Head string
}
type Review struct {
	Branches                                    []string
	Branch, From, To, Base, Head, Diff, Message string
	Requests                                    []MR
	Active                                      *MR
}

var sha = regexp.MustCompile("^[0-9a-f]{7,40}$")

func resolve(path, ref string, refs map[string]string) string {
	if id := refs[ref]; id != "" {
		return id
	}
	if !sha.MatchString(ref) {
		return ""
	}
	id := git(path, "rev-parse", "--verify", ref+"^{commit}")
	if id == "" || git(path, "for-each-ref", "--count=1", "--contains="+id, "refs/heads/") == "" {
		return ""
	}
	return id
}
func diff(path, base, head string) string {
	args := []string{"--git-dir=" + repo(path), "diff", "--no-color", "--no-ext-diff", base, head, "--"}
	if base == "" {
		args = []string{"--git-dir=" + repo(path), "show", "--format=", "--no-color", "--no-ext-diff", head, "--"}
	}
	cmd := exec.Command("git", args...)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return "No se pudo leer el diff."
	}
	const max = 256 * 1024
	data, _ := io.ReadAll(io.LimitReader(out, max+1))
	out.Close()
	err = cmd.Wait()
	if len(data) > max {
		return string(data[:max]) + "\n… Vista limitada a 256 KiB."
	}
	if err != nil {
		return "No se pudo obtener el diff."
	}
	return string(data)
}
func (p *Page) gitPage(r *http.Request) {
	q := r.URL.Query()
	path := p.Current.Storage
	refs := heads(path)
	for name := range refs {
		p.Branches = append(p.Branches, name)
	}
	slices.Sort(p.Branches)
	p.Branch = q.Get("branch")
	if refs[p.Branch] == "" {
		p.Branch = "main"
		if refs["main"] == "" && len(p.Branches) > 0 {
			p.Branch = p.Branches[0]
		}
	}
	if p.Tab == "" || p.Tab == "commits" {
		p.Repo = repository(path, q.Get("file"), refs[p.Branch])
		if p.Tab == "" && len(p.Repo.Files) > 0 {
			p.Repo.loadHistory(r.Context(), path, refs[p.Branch])
		}
		return
	}
	if p.Tab != "compare" && p.Tab != "mrs" {
		return
	}
	p.From = q.Get("from")
	p.To = q.Get("to")
	if p.Tab == "mrs" {
		rows, err := db.Query("SELECT id,title,author,src,dst,state,base,head FROM merge_requests WHERE path=? ORDER BY id DESC", path)
		if err != nil {
			p.Error = "No se pudieron leer las solicitudes."
			return
		}
		for rows.Next() {
			var m MR
			if rows.Scan(&m.ID, &m.Title, &m.Author, &m.Source, &m.Target, &m.State, &m.Base, &m.Head) != nil {
				continue
			}
			p.Requests = append(p.Requests, m)
			if strconv.Itoa(m.ID) == q.Get("mr") {
				p.Active = &m
			}
		}
		rows.Close()
		if p.Active == nil {
			return
		}
		m := p.Active
		p.From = m.Target
		p.To = m.Source
		p.Base = m.Base
		p.Head = m.Head
		if m.State == "abierta" {
			p.Base = refs[m.Target]
			p.Head = refs[m.Source]
		}
	} else {
		if p.From == "" {
			p.From = "main"
			if refs["main"] == "" {
				p.From = p.Branch
			}
		}
		if p.To == "" {
			p.To = p.Branch
		}
		p.Base = resolve(path, p.From, refs)
		p.Head = resolve(path, p.To, refs)
		if q.Get("commit") != "" {
			p.Head = resolve(path, q.Get("commit"), refs)
			if p.Head != "" {
				p.Base = git(path, "rev-parse", "--verify", p.Head+"^")
				p.From = p.Base
				p.To = p.Head
				p.Diff = diff(path, p.Base, p.Head)
				return
			}
		}
	}
	if p.Head == "" || p.Base == "" {
		p.Message = "Elegí dos ramas o commits disponibles."
		return
	}
	base := p.Base
	if p.Active != nil {
		base = git(path, "merge-base", p.Base, p.Head)
		if base == "" {
			p.Message = "Las ramas no tienen un ancestro común."
			return
		}
	}
	p.Diff = diff(path, base, p.Head)
}
func reviewAction(r *http.Request, user string) string {
	f := r.PostFormValue
	var path string
	if role(user, f("path")) < 2 || db.QueryRow("SELECT storage FROM nodes WHERE path=? AND storage IS NOT NULL", f("path")).Scan(&path) != nil {
		return "Necesitás acceso de escritura."
	}
	pushes.Lock()
	defer pushes.Unlock()
	refs := heads(path)
	if f("action") == "newMR" {
		_, msg := openMR(path, user, f("src"), f("dst"), f("title"), refs)
		return msg
	}
	var src, dst, title string
	id, err := strconv.Atoi(f("id"))
	if err != nil || db.QueryRow("SELECT src,dst,title FROM merge_requests WHERE path=? AND id=? AND state='abierta'", path, id).Scan(&src, &dst, &title) != nil {
		return "Solicitud no disponible."
	}
	state := "cerrada"
	base, head := refs[dst], refs[src]
	if f("action") == "mergeMR" {
		if head == "" || base == "" || head != f("head") || base != f("base") {
			return "Las ramas cambiaron. Revisá el diff actualizado antes de fusionar."
		}
		tree := git(path, "merge-tree", "--write-tree", base, head)
		if !sha.MatchString(tree) {
			return "No se pudo fusionar automáticamente. Resolvé los conflictos en la rama de origen."
		}
		if git(path, "rev-list", "--count", base+".."+head) == "0" {
			return "No quedan cambios pendientes."
		}
		commit := git(path, "-c", "user.name="+user, "-c", "user.email="+user+"@sdv.invalid", "commit-tree", tree, "-p", base, "-p", head, "-m", fmt.Sprintf("Merge !%d: %s", id, title))
		if commit == "" || exec.Command("git", "--git-dir="+repo(path), "update-ref", "refs/heads/"+dst, commit, base).Run() != nil {
			return "No se pudo actualizar el destino."
		}
		state = "fusionada"
		enqueue(path, dst, commit)
	}
	_, err = db.Exec("UPDATE merge_requests SET state=?,base=IF(?='',base,?),head=IF(?='',head,?) WHERE id=?", state, base, base, head, head, id)
	if err != nil {
		return "Revisá el estado del repositorio. Falló la actualización de MySQL."
	}
	return ""
}

func openMR(path, user, src, dst, title string, refs map[string]string) (int64, string) {
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 200 || refs[src] == "" || refs[dst] == "" || src == dst || git(path, "rev-list", "--count", refs[dst]+".."+refs[src]) == "0" {
		return 0, "Elegí dos ramas distintas con cambios pendientes y un título."
	}
	var count int
	db.QueryRow("SELECT COUNT(*) FROM merge_requests WHERE path=? AND src=? AND dst=? AND state='abierta'", path, src, dst).Scan(&count)
	if count > 0 {
		return 0, "Ya hay una solicitud abierta entre estas ramas."
	}
	result, err := db.Exec("INSERT INTO merge_requests(path,src,dst,title,author,state,base,head) VALUES(?,?,?,?,?,'abierta',?,?)", path, src, dst, title, user, refs[dst], refs[src])
	if err != nil {
		return 0, "No se pudo crear la solicitud."
	}
	id, _ := result.LastInsertId()
	return id, ""
}
