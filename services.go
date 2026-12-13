package main

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"

	"net/http"
	"net/http/cgi"
	"net/http/httputil"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

var registry = os.Getenv("REGISTRY_URL")
var runnerKey string
var gitURL = regexp.MustCompile("^/(.+)\\.git/(info/refs|git-upload-pack|git-receive-pack)$")
var imageURL = regexp.MustCompile("^/v2/(.+)/(tags/list|manifests/[^/]+|blobs/sha256:[a-f0-9]+|blobs/uploads/[^/]*)$")
var pushes sync.Mutex

func setup() {
	runnerKey = secret("runner_token")
	http.HandleFunc("/ci/", ci)
	http.HandleFunc("/v2/", images)
	http.HandleFunc("/", serveGit)
}
func authorize(w http.ResponseWriter, r *http.Request, path string, write bool) bool {
	user, pw, ok := r.BasicAuth()
	var agent Agent
	usingToken := user == "sdv-agent" && strings.HasPrefix(pw, "sdv_mcp_")
	if usingToken {
		agent, ok = authenticateAgent(r.Context(), pw)
		ok = ok && agent.Access >= developAccess
		user = agent.Owner
	} else {
		ok = ok && login(user, pw)
	}
	if !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="SDV"`)
		http.Error(w, "Ingresá tus credenciales", 401)
		return false
	}
	if path == "" {
		return true
	}
	var appPath string
	if db.QueryRow("SELECT path FROM nodes WHERE storage=?", path).Scan(&appPath) != nil {
		http.NotFound(w, r)
		return false
	}
	level := role(user, appPath)
	if level < 1 || (usingToken && !agent.allows(appPath)) {
		http.NotFound(w, r)
		return false
	}
	if write && level < 2 {
		http.Error(w, "Solo lectura", 403)
		return false
	}
	return true
}
func serveGit(w http.ResponseWriter, r *http.Request) {
	m := gitURL.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	svc := m[2]
	if svc == "info/refs" && r.Method == "GET" {
		svc = r.URL.Query().Get("service")
		if r.URL.RawQuery != "service="+svc {
			http.Error(w, "Servicio inválido", 400)
			return
		}
	} else if r.Method != "POST" || m[2] == "info/refs" {
		http.Error(w, "Método inválido", 405)
		return
	}
	if svc != "git-receive-pack" && svc != "git-upload-pack" {
		http.NotFound(w, r)
		return
	}
	path := m[1]
	if !authorize(w, r, path, svc == "git-receive-pack") {
		return
	}
	if len(r.TransferEncoding) > 0 {
		tmp, e := os.CreateTemp("", "pack")
		if e != nil {
			http.Error(w, "Disco", 500)
			return
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		n, e := io.Copy(tmp, http.MaxBytesReader(w, r.Body, 512<<20))
		if e != nil {
			http.Error(w, "Pack inválido", 413)
			return
		}
		tmp.Seek(0, 0)
		r.Body = tmp
		r.ContentLength = n
		r.TransferEncoding = nil
	}
	user, _, _ := r.BasicAuth()
	r.Header.Del("Authorization")
	r.Header.Del("Cookie")
	if m[2] == "git-receive-pack" {
		pushes.Lock()
		defer pushes.Unlock()
		old := heads(path)
		defer func() {
			for branch, rev := range heads(path) {
				if old[branch] != rev {
					enqueue(path, branch, rev)
				}
			}
		}()
	}
	h := cgi.Handler{Path: "/usr/bin/git", Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=/repos", "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + user}}
	h.ServeHTTP(w, r)
}
func images(w http.ResponseWriter, r *http.Request) {
	if registry == "" {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/v2/" {
		w.Header().Set("Docker-Distribution-Api-Version", "registry/2.0")
		if authorize(w, r, "", false) {
			fmt.Fprint(w, "{}")
		}
		return
	}
	m := imageURL.FindStringSubmatch(r.URL.Path)
	if m == nil || r.URL.RawPath != "" {
		http.NotFound(w, r)
		return
	}
	if !authorize(w, r, m[1], r.Method != "GET" && r.Method != "HEAD") {
		return
	}
	proxy := httputil.ReverseProxy{ModifyResponse: func(res *http.Response) error {
		// Mantener las cargas por partes dentro del proxy autenticado de SDV.
		if res.StatusCode == http.StatusAccepted && strings.Contains(r.URL.Path, "/blobs/uploads/") && res.Header.Get("Location") != "" {
			loc, err := res.Location()
			if err != nil || !strings.HasPrefix(loc.Path, "/v2/"+m[1]+"/blobs/uploads/") {
				return fmt.Errorf("ubicación de carga inválida")
			}
			res.Header.Set("Location", loc.RequestURI())
		}
		return nil
	}, Rewrite: func(p *httputil.ProxyRequest) {
		q := p.Out.URL.Query()
		q.Del("mount")
		q.Del("from")
		p.Out.URL.RawQuery = q.Encode()
		p.SetURL(registryTarget)
		p.Out.Header.Del("Authorization")
		p.Out.Header.Del("Cookie")
	}}
	proxy.ServeHTTP(w, r)
}
func tags(path string) string {
	if registry == "" {
		return "Desactivado"
	}
	client := http.Client{Timeout: 2 * time.Second}
	res, e := client.Get(registry + "/v2/" + path + "/tags/list")
	if e != nil {
		return "Sin conexión"
	}
	defer res.Body.Close()
	var t struct{ Tags []string }
	json.NewDecoder(res.Body).Decode(&t)
	return strings.Join(t.Tags, ", ")
}
func ci(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+runnerKey)) != 1 {
		http.NotFound(w, r)
		return
	}
	var id int64
	var path, rev string
	switch {
	case r.URL.Path == "/ci/next" && r.Method == "POST":
		db.Exec("UPDATE jobs SET state='expirado' WHERE state='activo' AND started<NOW()-INTERVAL 10 MINUTE")
		if db.QueryRow("SELECT id FROM jobs WHERE state='pendiente' ORDER BY id LIMIT 1").Scan(&id) != nil {
			return
		}
		res, e := db.Exec("UPDATE jobs SET state='activo',started=NOW() WHERE id=? AND state='pendiente'", id)
		if e != nil {
			return
		}
		if n, _ := res.RowsAffected(); n == 1 {
			fmt.Fprint(w, id)
		}
	case r.URL.Path == "/ci/step" && r.Method == "GET":
		step(w, r)
	case r.URL.Path == "/ci/archive" && r.Method == "GET":
		if db.QueryRow("SELECT path,rev FROM jobs WHERE id=? AND state='activo'", r.URL.Query().Get("id")).Scan(&path, &rev) != nil {
			http.NotFound(w, r)
			return
		}
		cmd := exec.CommandContext(r.Context(), "git", "--git-dir="+repo(path), "archive", rev)
		cmd.Stdout = w
		if e := cmd.Run(); e != nil {
			http.Error(w, "Error de archivo", 500)
		}
	case r.URL.Path == "/ci/result" && r.Method == "POST":
		b, e := io.ReadAll(io.LimitReader(r.Body, 65536))
		if e != nil {
			return
		}
		state := "error"
		if r.URL.Query().Get("ok") == "1" {
			state = "correcto"
		}
		_, e = db.Exec("UPDATE jobs SET state=IF(? AND EXISTS(SELECT 1 FROM deployments WHERE job=jobs.id),'construir',?),output=? WHERE id=? AND state='activo'", state == "correcto", state, b, r.URL.Query().Get("id"))
		if e != nil {
			http.Error(w, "MySQL", 500)
		}
	default:
		http.NotFound(w, r)
	}
}
