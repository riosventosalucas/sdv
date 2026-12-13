package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// El manifiesto describe la intención. Solo el archivo del operador define destinos y migraciones.
type manifest struct {
	Branch      string
	Environment string
	Image       string
	Stack       string
	Test        Scripts
	Migrations  bool
}
type target struct {
	Scope       string
	Repository  string
	Branch      string
	Environment string
	Stack       string
	Service     string
	Image       string
	Migration   []string
	Network     string
	EnvSecret   bool `yaml:"env_secret"`
	// Decisión exclusiva de SDV. No cambia el hash que verifican los workers.
	AutoApprove bool `yaml:"auto_approve" json:"-"`
}
type deployPolicy struct{ Rules []target }
type releasePlan struct {
	Repository  string
	Revision    string
	Manifest    manifest
	PolicyHash  string
	AutoApprove bool `json:",omitempty"`
}

var policy deployPolicy
var digestPattern = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
var revisionPattern = regexp.MustCompile("^[0-9a-f]{40}$")
var deployBranch = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_./-]{0,199}$")
var serviceName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,62}$")
var imageHost = regexp.MustCompile("^[a-z0-9][a-z0-9.-]*(:[0-9]{1,5})?$")
var blocked = errors.New("Despliegue denegado por la política central.")

func strictYAML(data []byte, out any) error {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(out); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("se admite un solo documento YAML")
	}
	return nil
}
func loadPolicy(file string) (deployPolicy, error) {
	var p deployPolicy
	data, e := os.ReadFile(file)
	if e != nil {
		return p, e
	}
	if e = strictYAML(data, &p); e != nil {
		return p, e
	}
	seen := map[string]bool{}
	for i, r := range p.Rules {
		if !r.valid() || seen[r.Stack] {
			return deployPolicy{}, fmt.Errorf("regla de despliegue %d inválida o stack repetido", i+1)
		}
		seen[r.Stack] = true
	}
	return p, nil
}
func (r target) valid() bool {
	if r.Environment != "dev" || !slug.MatchString(r.Stack) || !strings.HasSuffix(r.Stack, "-dev") || !serviceName.MatchString(r.Service) || !deployBranch.MatchString(r.Branch) {
		return false
	}
	if len(r.Repository) > 512 || !strings.Contains(r.Repository, "/") {
		return false
	}
	for _, part := range strings.Split(r.Repository, "/") {
		if !slug.MatchString(part) {
			return false
		}
	}
	if r.Scope != r.Repository && !(strings.HasSuffix(r.Scope, "/*") && strings.HasPrefix(r.Repository, strings.TrimSuffix(r.Scope, "*"))) {
		return false
	}
	host, path, ok := strings.Cut(r.Image, "/")
	if !ok || !imageHost.MatchString(host) || (!strings.ContainsAny(host, ".:") && host != "localhost") || path != r.Repository {
		return false
	}
	if len(r.Migration) == 0 {
		return r.Network == "" && !r.EnvSecret
	}
	return validCommand(r.Migration) && serviceName.MatchString(r.Network) && r.Network != "host" && r.Network != "bridge" && r.Network != "none" && strings.HasPrefix(r.Network, r.Stack+"_")
}
func validCommand(argv []string) bool {
	if len(argv) == 0 || len(argv) > 64 || argv[0] == "" || strings.HasPrefix(argv[0], "-") {
		return false
	}
	for _, v := range argv {
		if strings.ContainsRune(v, 0) || len(v) > 4096 {
			return false
		}
	}
	return true
}
func (r target) hash() string {
	b, _ := json.Marshal(r)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (p deployPolicy) match(repo string, m manifest) (target, error) {
	for _, r := range p.Rules {
		if r.Repository == repo && r.Stack == m.Stack && r.Environment == m.Environment && r.Branch == m.Branch && r.Image == m.Image && (len(r.Migration) > 0) == m.Migrations && r.valid() && validCommand(m.Test) {
			return r, nil
		}
	}
	return target{}, blocked
}
func (p deployPolicy) verify(plan releasePlan) (target, error) {
	r, e := p.match(plan.Repository, plan.Manifest)
	if e != nil || r.hash() != plan.PolicyHash || !revisionPattern.MatchString(plan.Revision) {
		return target{}, blocked
	}
	return r, nil
}
func (p deployPolicy) parse(data []byte, repo, branch, rev string) (*releasePlan, error) {
	var m manifest
	if len(data) > 16384 || strictYAML(data, &m) != nil || !deployBranch.MatchString(m.Branch) || !validCommand(m.Test) {
		return nil, errors.New("Manifiesto inválido. Revisá la rama, el comando test y los campos YAML.")
	}
	if m.Branch != branch {
		return nil, nil
	}
	r, e := p.match(repo, m)
	if e != nil {
		return nil, e
	}
	return &releasePlan{Repository: repo, Revision: rev, Manifest: m, PolicyHash: r.hash(), AutoApprove: r.AutoApprove}, nil
}
func deploymentFor(path, branch, rev string) (*releasePlan, error) {
	if len(policy.Rules) == 0 {
		return nil, nil
	}
	obj := rev + ":.sdv-deploy.yml"
	if git(path, "cat-file", "-t", obj) != "blob" {
		return nil, nil
	}
	var size int
	if _, e := fmt.Sscan(git(path, "cat-file", "-s", obj), &size); e != nil || size > 16384 {
		return nil, errors.New("Límite de 16 KiB.")
	}
	var repo string
	if db.QueryRow("SELECT path FROM nodes WHERE storage=?", path).Scan(&repo) != nil {
		return nil, blocked
	}
	return policy.parse([]byte(gitRaw(path, "cat-file", "blob", obj)), repo, branch, rev)
}
