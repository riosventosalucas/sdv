package main

import (
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

//go:embed ui.css ui.js highlight.min.js logo.svg inter.woff2 Inter-LICENSE.txt
var assets embed.FS

// Calculate validators once so navigating between server-rendered pages reuses assets.
var assetTags = func() map[string]string {
	tags := map[string]string{}
	files, _ := assets.ReadDir(".")
	for _, file := range files {
		data, _ := assets.ReadFile(file.Name())
		tags["/"+file.Name()] = fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	}
	return tags
}()

func static(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", assetTags[r.URL.Path])
	http.FileServer(http.FS(assets)).ServeHTTP(w, r)
}

type Entry struct {
	Name, Path string
	Folder     bool
}
type Repository struct {
	Author                string
	Last                  map[string]Commit
	Readme                template.HTML
	Commits               []Commit
	Files                 []Entry
	Path, Parent, Content string
	IsFile, Unavailable   bool
}
type Commit struct{ Hash, Date, Message string }

func repository(storage, path, rev string) Repository {
	var repo Repository
	if rev == "" {
		return repo
	}
	log := git(storage, "log", "-20", "--format=%h%x09%cs%x09%an%x09%s", rev)
	for _, line := range strings.Split(log, "\n") {
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) == 4 {
			if len(repo.Commits) == 0 {
				repo.Author = parts[2]
			}
			repo.Commits = append(repo.Commits, Commit{parts[0], parts[1], parts[3]})
		}
	}
	if len(repo.Commits) == 0 {
		return repo
	}
	if strings.ContainsRune(path, 0) || len(path) > 4096 {
		return repo
	}
	repo.Path = path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		repo.Parent = path[:i]
	}
	ref := rev + ":" + path
	if path != "" && git(storage, "cat-file", "-t", ref) == "blob" {
		repo.IsFile = true
		size, e := strconv.Atoi(git(storage, "cat-file", "-s", ref))
		if e != nil || size > 128*1024 {
			repo.Unavailable = true
			repo.Content = "Vista previa limitada a 128 KiB."
			return repo
		}
		repo.Content = gitRaw(storage, "cat-file", "blob", ref)
		if !utf8.ValidString(repo.Content) || strings.ContainsRune(repo.Content, 0) {
			repo.Unavailable = true
			repo.Content = "Archivo binario."
		} else if strings.HasSuffix(strings.ToLower(path), ".md") {
			repo.Readme = markdown(repo.Content)
		}
		return repo
	}
	for _, item := range strings.Split(git(storage, "ls-tree", "-z", ref), "\x00") {
		meta, name, ok := strings.Cut(item, "\t")
		if !ok {
			continue
		}
		full := name
		if path != "" {
			full = path + "/" + name
		}
		if strings.EqualFold(name, "README.md") && strings.Contains(meta, " blob ") {
			target := rev + ":" + full
			if size, e := strconv.Atoi(git(storage, "cat-file", "-s", target)); e == nil && size <= 128*1024 {
				repo.Readme = markdown(gitRaw(storage, "cat-file", "blob", target))
			}
		}
		repo.Files = append(repo.Files, Entry{name, full, strings.Contains(meta, " tree ")})
	}
	return repo
}

func (p *Page) activity() {
	if p.Current.Path == "" {
		return
	}
	rows, err := db.Query(`SELECT COALESCE((SELECT branch FROM ci_plans WHERE job=j.id),'main'),j.id,LEFT(j.rev,8),j.state,IF(?,COALESCE(j.output,''),''),n.path,COALESCE(DATE_FORMAT(j.started,'%Y-%m-%dT%H:%i:%sZ'),''),d.plan,COALESCE(d.digest,'')
 FROM jobs j JOIN nodes n ON n.storage=j.path LEFT JOIN deployments d ON d.job=j.id
 WHERE n.path=? OR (? AND LOCATE(CONCAT(?,'/'),n.path)=1) ORDER BY j.id DESC LIMIT 10`, p.Current.HasRepo(), p.Current.Path, !p.Current.HasRepo(), p.Current.Path)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var j Job
		var raw []byte
		if rows.Scan(&j.Branch, &j.ID, &j.Rev, &j.State, &j.Output, &j.Path, &j.Date, &raw, &j.Digest) == nil {
			if raw != nil {
				json.Unmarshal(raw, &j.Deployment)
			}
			j.Name = j.Path[strings.LastIndex(j.Path, "/")+1:]
			p.Jobs = append(p.Jobs, j)
		}
	}
}

// The activity feed is limited to ten runs. Fetch the last job per app
// separately so busy siblings cannot push an app's status out of the list.
func (p *Page) latestJobs() {
	rows, err := db.Query(`SELECT n.path,j.id,j.state FROM nodes n JOIN jobs j
 ON j.id=(SELECT id FROM jobs WHERE path=n.storage ORDER BY id DESC LIMIT 1)
 WHERE n.path LIKE CONCAT(?, '/%')`, p.Current.Path)
	if err != nil {
		return
	}
	defer rows.Close()
	p.Latest = make(map[string]*Job)
	for rows.Next() {
		var j Job
		if rows.Scan(&j.Path, &j.ID, &j.State) == nil {
			p.Latest[j.Path] = &j
		}
	}
}
