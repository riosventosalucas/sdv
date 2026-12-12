package main

import (
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

type BranchInput struct {
	AppInput
	Branch string `json:"branch"`
}
type NewBranchInput struct {
	BranchInput
	From string `json:"from" jsonschema:"Existing branch or commit SHA"`
}
type FileChange struct {
	Path    string  `json:"path"`
	Action  string  `json:"action" jsonschema:"create, update or delete"`
	Content *string `json:"content,omitempty" jsonschema:"Complete text for create or update, including newlines"`
}
type CommitInput struct {
	BranchInput
	Expected string       `json:"expected_head" jsonschema:"Full current branch SHA. Empty string only for the first main commit in an empty repository."`
	Message  string       `json:"message"`
	Changes  []FileChange `json:"changes"`
}

var branchName = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_./-]{0,199}$")

func validBranch(name string) bool {
	return branchName.MatchString(name) && name != "HEAD" && exec.Command("git", "check-ref-format", "refs/heads/"+name).Run() == nil
}
func validFile(name string) bool {
	if len(name) > 1024 || strings.ContainsAny(name, "\\\x00\r\n\t") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") || len(part) > 255 {
			return false
		}
	}
	return true
}
func createBranch(a Agent, in NewBranchInput) (Records, error) {
	path, e := a.writable(in.App)
	if e != nil {
		return nil, e
	}
	if !validBranch(in.Branch) {
		return nil, errors.New("Nombre de rama inválido.")
	}
	pushes.Lock()
	defer pushes.Unlock()
	id := resolve(path, in.From, heads(path))
	if id == "" || !updateBranch(path, in.Branch, id, "") {
		return nil, errors.New("Origen inválido o rama ya existente.")
	}
	return Records{"branch": in.Branch, "sha": id}, nil
}
func updateBranch(path, branch, id, old string) bool {
	if old == "" {
		old = strings.Repeat("0", 40)
	}
	return exec.Command("git", "--git-dir="+repo(path), "update-ref", "--no-deref", "refs/heads/"+branch, id, old).Run() == nil
}
func commitFiles(a Agent, in CommitInput) (Records, error) {
	path, e := a.writable(in.App)
	if e != nil {
		return nil, e
	}
	pushes.Lock()
	defer pushes.Unlock()
	id, e := writeCommit(repo(path), a.Owner, in)
	if e != nil {
		return nil, e
	}
	if !updateBranch(path, in.Branch, id, in.Expected) {
		return nil, errors.New("La rama cambió. Volvé a consultar list_branches.")
	}
	result := Records{"branch": in.Branch, "sha": id}
	if job := enqueue(path, in.Branch, id); job > 0 {
		result["pipeline_id"] = job
	} else if job < 0 {
		result["warning"] = "Commit guardado. No se pudo registrar el pipeline."
	}
	return result, nil
}

// Un índice temporal por operación evita tocar el checkout o materializar rutas del usuario.
func writeCommit(dir, user string, in CommitInput) (string, error) {
	bad := errors.New("Revisá la rama, el mensaje y los cambios (1 a 64 archivos de texto de hasta 128 KiB).")
	if !validBranch(in.Branch) || strings.TrimSpace(in.Message) == "" || len(in.Message) > 4096 || len(in.Changes) < 1 || len(in.Changes) > 64 {
		return "", bad
	}
	tmp, e := os.MkdirTemp("", "sdv-index-")
	if e != nil {
		return "", errors.New("Índice temporal no disponible.")
	}
	defer os.RemoveAll(tmp)
	run := func(stdin string, args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"--git-dir=" + dir, "--literal-pathspecs"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+tmp+"/index")
		cmd.Stdin = strings.NewReader(stdin)
		b, e := cmd.Output()
		return strings.TrimSuffix(string(b), "\n"), e
	}
	stale := errors.New("La rama cambió o no existe. Consultá list_branches antes de escribir.")
	args := []string{"-c", "user.name=" + user, "-c", "user.email=" + user + "@sdv.invalid", "commit-tree"}
	if in.Expected == "" {
		ref, err := run("", "for-each-ref", "--count=1", "refs/heads/")
		if in.Branch != "main" || err != nil || ref != "" {
			return "", stale
		}
	} else {
		head, err := run("", "rev-parse", "--verify", "refs/heads/"+in.Branch)
		if err != nil || head != in.Expected || len(head) != 40 || !sha.MatchString(head) {
			return "", stale
		}
		if _, err = run("", "read-tree", head); err != nil {
			return "", stale
		}
	}
	seen := map[string]bool{}
	var index strings.Builder
	for _, c := range in.Changes {
		if !validFile(c.Path) || seen[c.Path] || (c.Content != nil && (len(*c.Content) > 128*1024 || strings.ContainsRune(*c.Content, 0))) {
			return "", bad
		}
		seen[c.Path] = true
		mode := "100644"
		var entry string
		if in.Expected != "" {
			entry, e = run("", "ls-tree", "-z", in.Expected, "--", c.Path)
			if e != nil {
				return "", bad
			}
			if entry != "" {
				mode, _, _ = strings.Cut(entry, " ")
				if mode != "100644" && mode != "100755" {
					return "", bad
				}
			}
		}
		var hash string
		switch c.Action {
		case "delete":
			if entry == "" || c.Content != nil {
				return "", bad
			}
			mode = "0"
			hash = strings.Repeat("0", 40)
		case "create", "update":
			if c.Content == nil || (c.Action == "create") != (entry == "") {
				return "", bad
			}
			hash, e = run(*c.Content, "hash-object", "-w", "--stdin")
			if e != nil {
				return "", bad
			}
		default:
			return "", bad
		}
		index.WriteString(mode + " " + hash + "\t" + c.Path + "\x00")
	}
	if _, e = run(index.String(), "update-index", "-z", "--index-info"); e != nil {
		return "", bad
	}
	tree, e := run("", "write-tree")
	if e != nil {
		return "", bad
	}
	args = append(args, tree)
	if in.Expected != "" {
		old, _ := run("", "rev-parse", in.Expected+"^{tree}")
		if tree == old {
			return "", errors.New("No hay cambios para guardar.")
		}
		args = append(args, "-p", in.Expected)
	}
	id, e := run(in.Message, args...)
	if e != nil {
		return "", bad
	}
	return id, nil
}

type DeleteBranchInput struct {
	BranchInput
	Expected string `json:"expected_head" jsonschema:"Full SHA of the branch being removed"`
}

func deleteBranch(a Agent, in DeleteBranchInput) (Records, error) {
	path, e := a.writable(in.App)
	if e != nil {
		return nil, e
	}
	if in.Branch == "main" || !validBranch(in.Branch) || len(in.Expected) != 40 || !sha.MatchString(in.Expected) {
		return nil, errors.New("Rama o SHA inválido. No se puede borrar main.")
	}
	pushes.Lock()
	defer pushes.Unlock()
	refs := heads(path)
	if refs[in.Branch] != in.Expected || refs["main"] == "" || exec.Command("git", "--git-dir="+repo(path), "merge-base", "--is-ancestor", in.Expected, refs["main"]).Run() != nil {
		return nil, errors.New("La rama cambió o tiene cambios sin fusionar en main.")
	}
	var pending int
	if db.QueryRow("SELECT COUNT(*) FROM merge_requests WHERE path=? AND state='abierta' AND (src=? OR dst=?)", path, in.Branch, in.Branch).Scan(&pending) != nil || pending > 0 {
		return nil, errors.New("Revisá las solicitudes abiertas de la rama.")
	}
	if exec.Command("git", "--git-dir="+repo(path), "update-ref", "--no-deref", "-d", "refs/heads/"+in.Branch, in.Expected).Run() != nil {
		return nil, errors.New("No se pudo borrar la rama.")
	}
	return Records{"deleted": in.Branch}, nil
}
