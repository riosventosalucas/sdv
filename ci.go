package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Scripts []string

func (s *Scripts) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!str" {
		*s = []string{n.Value}
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return fmt.Errorf("script debe ser texto o lista")
	}
	*s = Scripts{}
	for _, item := range n.Content {
		if item.Tag != "!!str" {
			return fmt.Errorf("línea %d: se esperaba texto", item.Line)
		}
		*s = append(*s, item.Value)
	}
	return nil
}

type Defaults struct {
	Image  string
	Before Scripts `yaml:"before_script"`
	After  Scripts `yaml:"after_script"`
}
type Task struct {
	Rules        []Rule
	Defaults     `yaml:",inline"`
	Stage        string
	Script       Scripts
	Variables    map[string]string
	Only, Except []string
}
type Pipeline struct {
	Stages    []string
	Default   Defaults
	Defaults  `yaml:",inline"`
	Variables map[string]string
	Tasks     map[string]yaml.Node `yaml:",inline"`
}
type Step struct{ Name, Stage, Image, Script string }

func quoted(v string) string { return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'" }

var variable = regexp.MustCompile("^[a-zA-Z_][a-zA-Z_0-9]*$")

func parsePlan(data, branch, rev, path string) ([]Step, error) {
	var pipeline Pipeline
	d := yaml.NewDecoder(strings.NewReader(data))
	d.KnownFields(true)
	if e := d.Decode(&pipeline); e != nil {
		return nil, e
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("se esperaba un único documento")
	}
	stages := pipeline.Stages
	if stages == nil {
		stages = []string{"build", "test", "deploy"}
	}
	stages = append([]string{".pre"}, append(stages, ".post")...)
	var steps []Step
	for name, node := range pipeline.Tasks {
		if strings.HasPrefix(name, ".") || node.Kind != yaml.MappingNode || len(name) > 120 || strings.ContainsAny(name, "\r\n") {
			return nil, fmt.Errorf("entrada no compatible: %s", name)
		}
		raw, e := yaml.Marshal(&node)
		if e != nil {
			return nil, e
		}
		var t Task
		decoder := yaml.NewDecoder(strings.NewReader(string(raw)))
		decoder.KnownFields(true)
		if e = decoder.Decode(&t); e != nil {
			return nil, fmt.Errorf("%s: %v", name, e)
		}
		if len(t.Script) == 0 {
			return nil, fmt.Errorf("%s requiere script", name)
		}
		if t.Stage == "" {
			t.Stage = "test"
		}
		if !slices.Contains(stages, t.Stage) || strings.ContainsAny(t.Stage, "\r\n") {
			return nil, fmt.Errorf("etapa inválida: %s", t.Stage)
		}
		if t.Rules != nil && (t.Only != nil || t.Except != nil) {
			return nil, fmt.Errorf("rules incompatible con only/except")
		}
		include, err := acceptsRules(t.Rules, branch)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}
		for _, ref := range append(t.Only, t.Except...) {
			if strings.HasPrefix(ref, "/") || strings.Contains(ref, "$") {
				return nil, fmt.Errorf("filtro no compatible: %s", ref)
			}
		}
		matches := func(list []string) bool {
			return slices.Contains(list, branch) || slices.Contains(list, "branches") || slices.Contains(list, "pushes")
		}
		if (t.Only != nil && !matches(t.Only)) || matches(t.Except) {
			continue
		}
		for _, def := range []Defaults{pipeline.Default, pipeline.Defaults} {
			if t.Image == "" {
				t.Image = def.Image
			}
			if t.Before == nil {
				t.Before = def.Before
			}
			if t.After == nil {
				t.After = def.After
			}
		}
		if t.Image == "" {
			t.Image = "alpine:3.23"
		}
		if t.Image != "alpine:3.23" && !slices.Contains(strings.Split(os.Getenv("CI_IMAGES"), ","), t.Image) {
			return nil, fmt.Errorf("imagen fuera de CI_IMAGES: %s", t.Image)
		}
		if !regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9./:_@-]*$").MatchString(t.Image) {
			return nil, fmt.Errorf("imagen inválida")
		}
		var env strings.Builder
		for _, vars := range []map[string]string{pipeline.Variables, t.Variables, {"CI": "true", "CI_PIPELINE_SOURCE": "push", "CI_COMMIT_SHA": rev, "CI_COMMIT_SHORT_SHA": rev[:8], "CI_COMMIT_REF_NAME": branch, "CI_COMMIT_BRANCH": branch, "CI_DEFAULT_BRANCH": "main", "CI_PROJECT_PATH": path, "CI_JOB_NAME": name, "CI_JOB_STAGE": t.Stage, "CI_PROJECT_DIR": "/tmp/project"}} {
			for k, v := range vars {
				if !variable.MatchString(k) || strings.ContainsRune(v, 0) {
					return nil, fmt.Errorf("variable inválida")
				}
				fmt.Fprintf(&env, "export %s=%s\n", k, quoted(v))
			}
		}
		script := env.String() + "(set -e\n" + strings.Join(t.Before, "\n") + "\n" + strings.Join(t.Script, "\n") + "\n)\nstatus=$?\n"
		if len(t.After) > 0 {
			script += "(set -e\n" + strings.Join(t.After, "\n") + "\n)\n"
		}
		script += "exit \"$status\""
		if len(script) > 60000 || len(steps) >= 32 {
			return nil, fmt.Errorf("pipeline demasiado grande")
		}
		steps = append(steps, Step{name, t.Stage, t.Image, script})
	}
	sort.Slice(steps, func(i, j int) bool {
		if steps[i].Stage == steps[j].Stage {
			return steps[i].Name < steps[j].Name
		}
		return slices.Index(stages, steps[i].Stage) < slices.Index(stages, steps[j].Stage)
	})
	if len(pipeline.Tasks) == 0 {
		return nil, fmt.Errorf("sin trabajos")
	}
	return steps, nil
}
func enqueue(path, branch, rev string) int64 {
	var steps []Step
	var err error
	file := rev + ":.gitlab-ci.yml"
	if git(path, "cat-file", "-t", file) == "blob" {
		size, e := strconv.Atoi(git(path, "cat-file", "-s", file))
		if e != nil || size > 60000 {
			err = fmt.Errorf("configuración demasiado grande")
		} else {
			steps, err = parsePlan(gitRaw(path, "cat-file", "blob", file), branch, rev, path)
		}
	} else if branch == "main" && git(path, "cat-file", "-t", rev+":.sdv.sh") == "blob" {
		steps = []Step{{"sdv", "test", "alpine:3.23", "sh .sdv.sh"}}
	}
	release, deployErr := deploymentFor(path, branch, rev)
	state, output := "pendiente", ""
	if err != nil {
		state = "error"
		release = nil
		output = ".gitlab-ci.yml: " + err.Error()
	} else if deployErr != nil {
		state = "error"
		output = ".sdv-deploy.yml: " + deployErr.Error()
	} else if len(steps) == 0 {
		if release == nil {
			return 0
		}
		state = "construir"
	}
	plan, _ := json.Marshal(steps)
	tx, e := db.Begin()
	if e != nil {
		log.Print(e)
		return -1
	}
	defer tx.Rollback()
	res, e := tx.Exec("INSERT INTO jobs(path,rev,state,output) VALUES(?,?,?,?)", path, rev, state, output)
	if e != nil {
		log.Print(e)
		return -1
	}
	id, _ := res.LastInsertId()
	if _, e = tx.Exec("INSERT INTO ci_plans VALUES(?,?,?)", id, branch, plan); e != nil {
		log.Print(e)
		return -1
	}
	if release != nil {
		raw, _ := json.Marshal(release)
		if _, e = tx.Exec("INSERT INTO deployments(job,stack,plan) VALUES(?,?,?)", id, release.Manifest.Stack, raw); e != nil {
			log.Print(e)
			return -1
		}
	}
	if e = tx.Commit(); e != nil {
		log.Print(e)
		return -1
	}
	return id
}
func step(w http.ResponseWriter, r *http.Request) {
	index, e := strconv.Atoi(r.URL.Query().Get("index"))
	var raw []byte
	if e != nil || index < 0 || db.QueryRow("SELECT p.plan FROM ci_plans p JOIN jobs j ON j.id=p.job WHERE j.id=? AND j.state='activo'", r.URL.Query().Get("id")).Scan(&raw) != nil {
		http.NotFound(w, r)
		return
	}
	var plan []Step
	if json.Unmarshal(raw, &plan) != nil {
		http.Error(w, "plan", 500)
		return
	}
	if index >= len(plan) {
		fmt.Fprintln(w, "END")
		return
	}
	s := plan[index]
	fmt.Fprintf(w, "%s\n%s / %s\n%s\n", s.Image, s.Stage, s.Name, s.Script)
}

type Rule struct{ If, When string }

var condition = regexp.MustCompile(`^\$(CI_COMMIT_BRANCH|CI_COMMIT_REF_NAME|CI_DEFAULT_BRANCH|CI_PIPELINE_SOURCE)(?:\s*(==|!=)\s*(?:"([^"]*)"|'([^']*)'|\$(CI_DEFAULT_BRANCH|CI_COMMIT_BRANCH)))?$`)

func acceptsRules(rules []Rule, branch string) (bool, error) {
	if rules == nil {
		return true, nil
	}
	vars := map[string]string{"CI_COMMIT_BRANCH": branch, "CI_COMMIT_REF_NAME": branch, "CI_DEFAULT_BRANCH": "main", "CI_PIPELINE_SOURCE": "push"}
	found, include := false, false
	for _, rule := range rules {
		if rule.When != "" && rule.When != "on_success" && rule.When != "never" {
			return false, fmt.Errorf("rules:when no compatible: %s", rule.When)
		}
		match := true
		if rule.If != "" {
			m := condition.FindStringSubmatch(strings.TrimSpace(rule.If))
			if m == nil {
				return false, fmt.Errorf("rules:if no compatible: %s", rule.If)
			}
			value := m[3] + m[4] + vars[m[5]]
			switch m[2] {
			case "==":
				match = vars[m[1]] == value
			case "!=":
				match = vars[m[1]] != value
			default:
				match = vars[m[1]] != ""
			}
		}
		if !found && match {
			found = true
			include = rule.When != "never"
		}
	}
	return include, nil
}
