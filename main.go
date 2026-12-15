package main

import (
	"crypto/rand"
	"database/sql"
	_ "embed"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

//go:embed workspace.html
var dashboard string

//go:embed ui.html
var page string
var view = template.Must(template.New("page").Funcs(template.FuncMap{
	"splitDiff": func(s string) []string { return strings.Split(s, "\n") },
	"diffClass": func(line string) string {
		switch {
		case strings.HasPrefix(line, "diff --git"):
			return "filename"
		case strings.HasPrefix(line, "+"):
			return "added"
		case strings.HasPrefix(line, "-"):
			return "removed"
		case strings.HasPrefix(line, "@@"):
			return "hunk"
		}
		return ""
	},
	"initial": func(s string) string {
		if len(s) == 0 {
			return ""
		}
		return strings.ToUpper(string([]rune(s)[0]))
	},
	"registryHost": func() string { return registryHost },
	"roleName":     func(n int) string { return []string{"", "Lectura", "Escritura", "Administración"}[n] },
}).Parse(page + dashboard))
var db *sql.DB
var origin = strings.TrimSuffix(os.Getenv("PUBLIC_URL"), "/")
var slug = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,47}$")

func secret(name string) string {
	b, err := os.ReadFile("/run/secrets/" + name)
	if err != nil {
		log.Fatal(err)
	}
	s := strings.TrimSuffix(string(b), "\n")
	if s == "" {
		log.Fatal("Secreto vacío: ", name)
	}
	return s
}
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func initDB() {
	cfg, pool, err := databaseConfig()
	check(err)
	cfg.Passwd = secret("mysql_password")
	con, err := mysql.NewConnector(cfg)
	check(err)
	db = sql.OpenDB(con)
	db.SetMaxOpenConns(pool.open)
	db.SetMaxIdleConns(pool.idle)
	db.SetConnMaxLifetime(pool.lifetime)
	for i := 1; ; i++ {
		err = db.Ping()
		if err == nil {
			break
		}
		if i >= pool.attempts {
			check(err)
		}
		time.Sleep(pool.delay)
	}
	for _, stmt := range []string{
		"CREATE TABLE IF NOT EXISTS mcp_tokens (id BIGINT AUTO_INCREMENT PRIMARY KEY,owner VARCHAR(48) NOT NULL,label VARCHAR(80) CHARACTER SET utf8mb4,scope VARCHAR(512) NOT NULL,propose TINYINT NOT NULL,digest BINARY(32) UNIQUE NOT NULL,expires DATETIME NOT NULL,INDEX(owner,expires))",
		"CREATE TABLE IF NOT EXISTS ssh_keys (fingerprint varchar(80) PRIMARY KEY,owner varchar(48),label varchar(80) CHARACTER SET utf8mb4)",
		"CREATE TABLE IF NOT EXISTS merge_requests (id bigint AUTO_INCREMENT PRIMARY KEY,path varchar(512),src varchar(512) CHARACTER SET utf8mb4,dst varchar(512) CHARACTER SET utf8mb4,title varchar(200) CHARACTER SET utf8mb4,author varchar(48),state varchar(16),base char(40),head char(40),INDEX(path,id))",
		"CREATE TABLE IF NOT EXISTS deployments (job bigint PRIMARY KEY,stack varchar(64) NOT NULL,plan mediumblob NOT NULL,digest varchar(71) NOT NULL DEFAULT '',approver varchar(48) NOT NULL DEFAULT '',lease varchar(64) NOT NULL DEFAULT '',busy_stack varchar(64) UNIQUE)",
		"CREATE TABLE IF NOT EXISTS ci_plans (job bigint PRIMARY KEY,branch varchar(512) CHARACTER SET utf8mb4,plan mediumblob)",
		"CREATE TABLE IF NOT EXISTS users (name varchar(48) PRIMARY KEY, hash binary(60) NOT NULL)",
		"CREATE TABLE IF NOT EXISTS platform_admins (name varchar(48) PRIMARY KEY, FOREIGN KEY(name) REFERENCES users(name) ON DELETE CASCADE)",
		"CREATE TABLE IF NOT EXISTS nodes (path varchar(512) PRIMARY KEY, kind TINYINT NOT NULL, storage VARCHAR(512) UNIQUE)",
		"CREATE TABLE IF NOT EXISTS grants_sdv (path varchar(512), name varchar(48), level tinyint NOT NULL, PRIMARY KEY(path,name), FOREIGN KEY(path) REFERENCES nodes(path), FOREIGN KEY(name) REFERENCES users(name))",
		"CREATE TABLE IF NOT EXISTS sessions (id char(52) PRIMARY KEY, name varchar(48), expires datetime)",
		"CREATE TABLE IF NOT EXISTS jobs (id bigint AUTO_INCREMENT PRIMARY KEY,path varchar(512),rev char(40),state varchar(16),output mediumblob,started datetime,INDEX(state,id),INDEX(path,id))",
	} {
		_, err = db.Exec(stmt + " ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_bin")
		check(err)
	}
	migrateNodes()
	var n int
	check(db.QueryRow("SELECT COUNT(*) FROM users WHERE name='admin'").Scan(&n))
	if n == 0 {
		check(addUser("admin", secret("admin_password")))
	}
	_, err = db.Exec("INSERT IGNORE INTO platform_admins(name) VALUES('admin')")
	check(err)
}
func addUser(name, pw string) error {
	if !slug.MatchString(name) || len(pw) < 12 {
		return fmt.Errorf("datos inválidos")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), 10)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO users VALUES(?,?)", name, h)
	return err
}
func login(name, pw string) bool {
	var h []byte
	return db.QueryRow("SELECT hash FROM users WHERE name=?", name).Scan(&h) == nil && bcrypt.CompareHashAndPassword(h, []byte(pw)) == nil
}
func role(user, path string) int {
	var n int
	if path == "" || path == "*" {
		db.QueryRow("SELECT 3 FROM platform_admins WHERE name=?", user).Scan(&n)
	} else {
		db.QueryRow("SELECT IF(EXISTS(SELECT 1 FROM platform_admins WHERE name=?),3,COALESCE(MAX(level),0)) FROM grants_sdv WHERE name=? AND (path=? OR LOCATE(CONCAT(path,'/'),?)=1)", user, user, path, path).Scan(&n)
	}
	return n
}
func repo(path string) string                { return "/repos/" + path + ".git" }
func git(path string, args ...string) string { return strings.TrimSpace(gitRaw(path, args...)) }
func gitRaw(path string, args ...string) string {
	b, err := exec.Command("git", append([]string{"--git-dir=" + repo(path)}, args...)...).Output()
	if err != nil {
		return ""
	}
	return string(b)
}

type Job struct {
	Deployment                           *releasePlan
	Digest                               string
	Branch                               string
	ID                                   int
	Rev, State, Output, Path, Name, Date string
}
type Grant struct {
	Path, Name string
	Level      int
}
type Page struct {
	Groups, Projects, Apps, ReviewCount int
	Repositories                        []*Node
	Inbox                               []workspaceMR
	Admin                               bool
	Accounts                            []Account
	NewToken                            string
	Agents                              []Agent
	Review
	SSH                            string
	Keys                           []Key
	Latest                         map[string]*Job
	User, Origin, Error, Tags, Tab string
	Repo                           Repository
	All                            []*Node
	Current, Root                  *Node
	Crumbs                         []*Node
	Jobs                           []Job
	Grants                         []Grant
}

func change(r *http.Request, user string) string {
	f := r.PostFormValue
	path := f("path")
	name := f("name")
	switch f("action") {
	case "newMR", "closeMR", "mergeMR":
		return reviewAction(r, user)
	case "addKey", "deleteKey":
		return keyAction(r, user)
	case "password":
		if !login(user, f("old")) || len(f("password")) < 12 {
			return "Revisá la contraseña actual y la nueva."
		}
		h, e := bcrypt.GenerateFromPassword([]byte(f("password")), 10)
		if e != nil {
			return "Contraseña demasiado larga."
		}
		if _, e = db.Exec("UPDATE users SET hash=? WHERE name=?", h, user); e != nil {
			return "No se pudo guardar."
		}
		db.Exec("DELETE FROM sessions WHERE name=?", user)
	case "promote", "demote":
		return changeAdmin(user, name, f("action"))
	case "user":
		if !platformAdmin(user) || addUser(name, f("password")) != nil {
			return "Revisá el usuario y la contraseña (12 a 72 bytes)."
		}
	case "grant":
		if role(user, path) < 3 || !slug.MatchString(name) || name == "admin" {
			return "Permisos insuficientes."
		}
		switch level := f("level"); level {
		case "0":
			_, e := db.Exec("DELETE FROM grants_sdv WHERE path=? AND name=?", path, name)
			if e != nil {
				return "Error al quitar acceso."
			}
		case "1", "2", "3":
			_, e := db.Exec("INSERT INTO grants_sdv VALUES(?,?,?) ON DUPLICATE KEY UPDATE level=?", path, name, level, level)
			if e != nil {
				return "Verificá el nombre de usuario."
			}
		default:
			return "Rol inválido."
		}
	case "approveDeploy", "rejectDeploy":
		return decideRelease(r, user)
	case "enableRepo":
		return enableProjectRepo(user, path)
	case "group", "project", "app":
		if role(user, path) < 3 || !slug.MatchString(name) {
			return "Revisá el nombre y los permisos."
		}
		parent := Node{Path: path}
		if path != "" && db.QueryRow("SELECT kind FROM nodes WHERE path=?", path).Scan(&parent.Kind) != nil {
			return "Destino inválido."
		}
		kind := map[string]Kind{"group": Group, "project": Project, "app": App}[f("action")]
		if !parent.Permits(kind) {
			return "Los grupos contienen subgrupos y proyectos. Las aplicaciones solo se crean dentro de proyectos."
		}
		full := strings.TrimPrefix(path+"/"+name, "/")
		if len(full) > 512 || strings.Split(full, "/")[0] == "v2" {
			return "Ruta no admitida."
		}
		var storage any
		if kind == Project && f("mode") != "" && f("mode") != "repository" && f("mode") != "container" {
			return "Tipo de proyecto inválido."
		}
		if kind == App || (kind == Project && f("mode") != "container") {
			storage = full
		}
		tx, e := db.Begin()
		if e != nil {
			return "Base no disponible."
		}
		defer tx.Rollback()
		if _, e = tx.Exec("INSERT INTO nodes(path,kind,storage) VALUES(?,?,?)", full, kind, storage); e != nil {
			return "El nombre ya existe o no está disponible."
		}
		if storage != nil {
			if msg := initRepository(full); msg != "" {
				return msg
			}
		}
		if tx.Commit() != nil {
			return "No se pudo guardar."
		}
	default:
		return "Acción inválida."
	}
	return ""
}
func ui(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	p := Page{Origin: origin}
	c, _ := r.Cookie("sdv")
	if c != nil {
		db.QueryRow("SELECT name FROM sessions WHERE id=? AND expires>NOW()", c.Value).Scan(&p.User)
	}
	if r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if r.Header.Get("Origin") != origin {
			http.Error(w, "Origen inválido", 403)
			return
		}
		f := r.PostFormValue
		switch f("action") {
		case "login":
			if !login(f("name"), f("password")) {
				p.Error = "Usuario o contraseña incorrectos."
				break
			}
			id := rand.Text()
			db.Exec("DELETE FROM sessions WHERE expires<=NOW()")
			if _, err := db.Exec("INSERT INTO sessions VALUES(?,?,NOW()+INTERVAL 12 HOUR)", id, f("name")); err != nil {
				http.Error(w, "Error de sesión", 500)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sdv", Value: id, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(origin, "https:"), SameSite: http.SameSiteLaxMode})
		case "logout":
			if c != nil {
				db.Exec("DELETE FROM sessions WHERE id=?", c.Value)
			}
		default:
			if p.User == "" {
				http.Error(w, "Ingresá primero", 401)
				return
			}
			if f("action") == "newMCP" || f("action") == "revokeMCP" {
				if r.URL.Query().Get("tab") != "mcp" || r.URL.Query().Get("p") != "" {
					http.Error(w, "Ruta inválida", 400)
					return
				}
				p.Error = p.tokenAction(r)
			} else {
				p.Error = change(r, p.User)
			}
		}
		if p.Error == "" && p.NewToken == "" {
			target := r.URL.RequestURI()
			if !strings.HasPrefix(target, "/?") || f("action") == "logout" {
				target = "/"
			}
			http.Redirect(w, r, target, 303)
			return
		}
	}
	if p.User != "" {
		path := r.URL.Query().Get("p")
		p.Root = &Node{Level: role(p.User, "")}
		p.Admin = p.Root.Level == 3
		rows, e := db.Query("SELECT n.path,n.kind,COALESCE(n.storage,''),IF(?,3,COALESCE(MAX(g.level),0)) AS access_level FROM nodes n LEFT JOIN grants_sdv g ON g.name=? AND (g.path=n.path OR LOCATE(CONCAT(g.path,'/'),n.path)=1) GROUP BY n.path,n.kind,n.storage HAVING access_level>0 ORDER BY n.path", p.Admin, p.User)
		if e != nil {
			http.Error(w, "MySQL", 503)
			return
		}
		var all []*Node
		for rows.Next() {
			n := new(Node)
			if err := rows.Scan(&n.Path, &n.Kind, &n.Storage, &n.Level); err != nil {
				rows.Close()
				http.Error(w, "MySQL", 503)
				return
			}
			all = append(all, n)
		}
		rows.Close()
		p.tree(all, path)
		if p.Current == nil {
			http.NotFound(w, r)
			return
		}
		p.All = all
		p.Tab = r.URL.Query().Get("tab")
		if p.Current.HasRepo() || p.Tab == "keys" {
			p.loadKeys()
		}
		switch p.Tab {
		case "users":
			if path != "" || !p.Admin {
				http.NotFound(w, r)
				return
			}
			if e := p.loadAccounts(); e != nil {
				http.Error(w, "MySQL", 500)
				return
			}
		case "applications":
			if !p.Current.IsProject() || !p.Current.HasRepo() {
				p.Tab = ""
			} else {
				p.latestJobs()
			}
		case "pipelines": // Disponible en todos los niveles.
		case "reviews":
			if path != "" {
				p.Tab = ""
			}
		case "members":
			if p.Current.Level != 3 || path == "" {
				p.Tab = ""
			}
		case "images", "commits", "compare", "mrs":
			if !p.Current.HasRepo() {
				p.Tab = ""
			}
		case "groups", "projects", "apps", "keys", "mcp":
			if path != "" {
				p.Tab = ""
			}
		default:
			p.Tab = ""
		}
		if path == "" && (p.Tab == "" || p.Tab == "pipelines" || p.Tab == "reviews") {
			if err := p.overview(); err != nil {
				log.Print(err)
				http.Error(w, "No se pudo cargar el resumen", 500)
				return
			}
		}
		if p.Tab == "mcp" {
			p.tokens()
		}
		if p.Current.HasRepo() && p.Tab != "applications" {
			if p.Tab == "images" {
				p.Tags = tags(p.Current.Storage)
			}
			p.gitPage(r)
		}
		if p.Tab == "" || p.Tab == "pipelines" {
			p.activity()
			if p.Current.IsProject() && !p.Current.HasRepo() && p.Tab == "" {
				p.latestJobs()
			}
		}
		if path != "" && p.Current.Level == 3 {
			if rows, e = db.Query("SELECT path,name,level FROM grants_sdv WHERE path=? OR LOCATE(CONCAT(path,'/'),?)=1 ORDER BY path,name", path, path); e == nil {
				for rows.Next() {
					var g Grant
					rows.Scan(&g.Path, &g.Name, &g.Level)
					p.Grants = append(p.Grants, g)
				}
				rows.Close()
			}
		}
	}
	if err := view.Execute(w, &p); err != nil {
		log.Print(err)
	}
}
func main() {
	if len(os.Args) > 1 {
		check(runWorker(os.Args[1]))
		return
	}
	check(configureURLs())
	initDB()
	startSSH()
	setup()
	setupDeployments()
	agents := mcpHandler()
	http.Handle("/mcp", agents)
	http.Handle("GET /api/v1/tools", agents)
	http.Handle("POST /api/v1/tools/{tool}", agents)
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if db.Ping() != nil {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	http.HandleFunc("/logo.svg", static)
	http.HandleFunc("/inter.woff2", static)
	http.HandleFunc("/Inter-LICENSE.txt", static)
	http.HandleFunc("/ui.js", static)
	http.HandleFunc("/highlight.min.js", static)
	http.HandleFunc("/ui.css", static)
	http.HandleFunc("/{$}", ui)
	srv := http.Server{Addr: ":8080", ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 45 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
