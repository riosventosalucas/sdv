package main

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type NodeInput struct {
	Path string `json:"path"`
}
type CreateInput struct {
	Parent string `json:"parent" jsonschema:"Full parent path. Empty only for a root group with global administration."`
	Name   string `json:"name" jsonschema:"Lowercase slug with digits and hyphens"`
}
type CreateProjectInput struct {
	CreateInput
	Mode string `json:"mode,omitempty" jsonschema:"repository (default) creates a direct Git repository. container creates a project only for child applications."`
}
type GrantInput struct {
	NodeInput
	User  string `json:"user"`
	Level int    `json:"level" jsonschema:"0 revoke direct grant, 1 read, 2 write, 3 administer"`
}
type UserInput struct {
	Name     string `json:"name"`
	Password string `json:"password" jsonschema:"Initial password, 12 to 72 bytes. Supply via a secure client."`
}
type MergeInput struct {
	AppInput
	ID   int    `json:"id"`
	Base string `json:"base" jsonschema:"Reviewed target SHA from compare_refs.from"`
	Head string `json:"head" jsonschema:"Reviewed source SHA from compare_refs.to"`
}
type RequestInput struct {
	AppInput
	ID int `json:"id"`
}

func registerActions(s *catalog) {
	register(s, "list_nodes", "List groups, projects and apps in scope, including empty ones. Use next as after.", true, listNodes)
	if s.access < developAccess {
		return
	}
	register(s, "create_branch", "Create a branch from an existing branch or commit. Does not start CI.", false, createBranch)
	register(s, "delete_branch", "Delete a branch already merged into main without open merge requests. Requires its exact SHA.", false, deleteBranch)
	register(s, "commit_files", "Commit text file changes atomically and run matching CI. Use list_branches to obtain expected_head.", false, commitFiles)
	register(s, "close_merge_request", "Close an open merge request without merging.", false, func(a Agent, in RequestInput) (Records, error) {
		return reviewTool(a, in.App, in.ID, "closeMR", "", "")
	})
	register(s, "merge_merge_request", "Merge an open request only if both reviewed SHAs still match. Runs matching CI.", false, func(a Agent, in MergeInput) (Records, error) {
		return reviewTool(a, in.App, in.ID, "mergeMR", in.Base, in.Head)
	})
	register(s, "run_pipeline", "Queue CI for a branch using the same rules as a push. Requires a matching CI configuration.", false, runPipeline)
	register(s, "retry_pipeline", "Queue a new run of a pipeline at its original commit.", false, retryPipeline)
	register(s, "cancel_pipeline", "Cancel a pending pipeline before a runner claims it.", false, cancelPipeline)
	if s.access < adminAccess {
		return
	}
	register(s, "create_group", "Create a group or subgroup.", false, func(a Agent, in CreateInput) (Records, error) { return createNode(a, in, "group", "") })
	register(s, "create_project", "Create a project with its own Git repository by default. Use the returned path as app. No child application is needed.", false, func(a Agent, in CreateProjectInput) (Records, error) {
		return createNode(a, in.CreateInput, "project", in.Mode)
	})
	register(s, "create_application", "Add an optional independent repository below a project only when a separate application is requested.", false, func(a Agent, in CreateInput) (Records, error) { return createNode(a, in, "app", "") })
	register(s, "enable_project_repository", "Initialize an empty Git repository directly on an existing container project. Existing applications and their data stay separate.", false, func(a Agent, in NodeInput) (Records, error) {
		if !a.manages(in.Path) {
			return nil, denied
		}
		if msg := enableProjectRepo(a.Owner, in.Path); msg != "" {
			return nil, errors.New(msg)
		}
		return nodeRecord(in.Path, Project, in.Path), nil
	})
	register(s, "list_members", "List direct grants at a node. Permissions inherited from ancestors still apply.", true, listMembers)
	register(s, "set_member_role", "Set or revoke a user's direct grant on a group, project or app, including descendants.", false, setMember)
	if s.access == globalAccess {
		register(s, "list_users", "List platform usernames. Use next as after.", true, listUsers)
		register(s, "create_user", "Create a user with no initial grants. Never put passwords in chats.", false, func(a Agent, in UserInput) (Records, error) {
			if !a.Global || a.Access != globalAccess || addUser(in.Name, in.Password) != nil {
				return nil, errors.New("Revisá el nombre y la contraseña del usuario.")
			}
			return Records{"user": in.Name}, nil
		})
	}
}

func createNode(a Agent, in CreateInput, action, mode string) (Records, error) {
	if !a.allows(in.Parent) {
		return nil, denied
	}
	f := url.Values{"action": {action}, "path": {in.Parent}, "name": {in.Name}, "mode": {mode}}
	if msg := change(&http.Request{PostForm: f}, a.Owner); msg != "" {
		return nil, errors.New(msg)
	}
	path := strings.TrimPrefix(in.Parent+"/"+in.Name, "/")
	kind := map[string]Kind{"group": Group, "project": Project, "app": App}[action]
	storage := ""
	if kind == App || kind == Project && mode != "container" {
		storage = path
	}
	return nodeRecord(path, kind, storage), nil
}

func nodeRecord(path string, kind Kind, storage string) Records {
	item := Records{"path": path, "kind": map[Kind]string{Group: "group", Project: "project", App: "application"}[kind], "has_repository": storage != ""}
	if storage != "" {
		item["clone_url"] = origin + "/" + storage + ".git"
		item["image"] = registryHost + "/" + storage
		item["app"] = path
	}
	return item
}

func listNodes(a Agent, in ListInput) (Records, error) {
	rows, e := db.Query("SELECT path,kind,COALESCE(storage,'') FROM nodes WHERE (?='*' OR path=? OR LOCATE(CONCAT(?,'/'),path)=1) AND path>? ORDER BY path LIMIT 101", a.Scope, a.Scope, a.Scope, in.After)
	if e != nil {
		return nil, denied
	}
	defer rows.Close()
	nodes := []Records{}
	next := ""
	for rows.Next() {
		if len(nodes) == 100 {
			next = nodes[99]["path"].(string)
			break
		}
		var path, storage string
		var kind Kind
		if rows.Scan(&path, &kind, &storage) != nil || !a.allows(path) {
			return nil, denied
		}
		item := nodeRecord(path, kind, storage)
		nodes = append(nodes, item)
	}
	return Records{"scope": a.Scope, "nodes": nodes, "next": next}, rows.Err()
}

func listUsers(a Agent, in ListInput) (Records, error) {
	if !a.Global || a.Access != globalAccess {
		return nil, denied
	}
	rows, e := db.Query("SELECT name FROM users WHERE name>? ORDER BY name LIMIT 101", in.After)
	if e != nil {
		return nil, denied
	}
	defer rows.Close()
	users := []string{}
	next := ""
	for rows.Next() {
		if len(users) == 100 {
			next = users[99]
			break
		}
		var name string
		if rows.Scan(&name) != nil {
			return nil, denied
		}
		users = append(users, name)
	}
	return Records{"users": users, "next": next}, rows.Err()
}

func (a Agent) manages(path string) bool {
	var exact string
	return a.Access >= adminAccess && a.allows(path) && role(a.Owner, path) == 3 && db.QueryRow("SELECT path FROM nodes WHERE path=?", path).Scan(&exact) == nil && exact == path
}
func listMembers(a Agent, in NodeInput) (Records, error) {
	if !a.manages(in.Path) {
		return nil, denied
	}
	rows, e := db.Query("SELECT name,level FROM grants_sdv WHERE path=? ORDER BY name", in.Path)
	if e != nil {
		return nil, denied
	}
	defer rows.Close()
	grants := []Records{}
	for rows.Next() {
		var name string
		var level int
		if rows.Scan(&name, &level) != nil {
			return nil, denied
		}
		grants = append(grants, Records{"user": name, "level": level})
	}
	return Records{"members": grants}, rows.Err()
}
func setMember(a Agent, in GrantInput) (Records, error) {
	if !a.manages(in.Path) || !slug.MatchString(in.User) || in.User == a.Owner {
		return nil, denied
	}
	f := url.Values{"action": {"grant"}, "path": {in.Path}, "name": {in.User}, "level": {strconv.Itoa(in.Level)}}
	if msg := change(&http.Request{PostForm: f}, a.Owner); msg != "" {
		return nil, errors.New(msg)
	}
	return Records{"path": in.Path, "user": in.User, "level": in.Level}, nil
}
func (a Agent) writable(app string) (string, error) {
	if a.Access < developAccess || !a.allows(app) || role(a.Owner, app) < 2 {
		return "", denied
	}
	return a.app(app)
}
func reviewTool(a Agent, app string, id int, action, base, head string) (Records, error) {
	if _, e := a.writable(app); e != nil {
		return nil, e
	}
	f := url.Values{"action": {action}, "path": {app}, "id": {strconv.Itoa(id)}, "base": {base}, "head": {head}}
	if msg := reviewAction(&http.Request{PostForm: f}, a.Owner); msg != "" {
		return nil, errors.New(msg)
	}
	return Records{"id": id, "merged": action == "mergeMR"}, nil
}
func queueTool(storage, branch, rev string) (Records, error) {
	if rev == "" {
		return nil, errors.New("Rama o commit inexistente.")
	}
	id := enqueue(storage, branch, rev)
	if id <= 0 {
		return nil, errors.New("No se encoló el pipeline. Revisá la configuración CI y sus reglas.")
	}
	return Records{"id": id, "sha": rev, "branch": branch}, nil
}
func runPipeline(a Agent, in BranchInput) (Records, error) {
	storage, e := a.writable(in.App)
	if e != nil {
		return nil, e
	}
	return queueTool(storage, in.Branch, heads(storage)[in.Branch])
}
func retryPipeline(a Agent, in PipelineInput) (Records, error) {
	storage, e := a.writable(in.App)
	if e != nil {
		return nil, e
	}
	var branch, rev string
	if db.QueryRow("SELECT p.branch,j.rev FROM jobs j JOIN ci_plans p ON j.id=p.job WHERE j.path=? AND j.id=? AND j.state NOT IN ('pendiente','activo','construir','construyendo','aprobar','aprobado','desplegando')", storage, in.ID).Scan(&branch, &rev) != nil || git(storage, "cat-file", "-t", rev) != "commit" {
		return nil, errors.New("Pipeline terminado no disponible.")
	}
	return queueTool(storage, branch, rev)
}
func cancelPipeline(a Agent, in PipelineInput) (Records, error) {
	storage, e := a.writable(in.App)
	if e != nil {
		return nil, e
	}
	result, e := db.Exec("UPDATE jobs SET state='cancelado' WHERE path=? AND id=? AND state IN ('pendiente','construir')", storage, in.ID)
	if e != nil {
		return nil, denied
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return nil, errors.New("Solo se pueden cancelar pipelines pendientes.")
	}
	return Records{"id": in.ID, "status": "cancelado"}, nil
}
