package main

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

func deployFixture(t *testing.T) (deployPolicy, releasePlan) {
	t.Helper()
	p, e := loadPolicy("examples/deploy/policy.yml")
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile("examples/deploy/.sdv-deploy.yml")
	if e != nil {
		t.Fatal(e)
	}
	plan, e := p.parse(raw, "empresa/saas/tienda", "dev", strings.Repeat("a", 40))
	if e != nil || plan == nil {
		t.Fatal(e)
	}
	return p, *plan
}
func TestDeployPolicy(t *testing.T) {
	p, plan := deployFixture(t)
	raw, _ := os.ReadFile("examples/deploy/.sdv-deploy.yml")
	if a, e := p.parse(raw, plan.Repository, "main", plan.Revision); a != nil || e != nil {
		t.Fatal("rama distinta")
	}
	for _, s := range []string{
		strings.Replace(string(raw), "environment: dev", "environment: prod", 1),
		strings.Replace(string(raw), "tienda-dev", "otra-dev", 1),
		strings.Replace(string(raw), "migrations: true", "migrations: false", 1),
		strings.Replace(string(raw), "imagenes.ejemplo.com", "otro.example", 1),
		string(raw) + "service: otro\n", string(raw) + "---\nstack: otro-dev\n",
	} {
		if _, e := p.parse([]byte(s), plan.Repository, "dev", plan.Revision); e == nil {
			t.Fatal(s)
		}
	}
	if _, e := p.match("empresa/saas/otra", plan.Manifest); e == nil {
		t.Fatal("otro repositorio")
	}
	if _, e := (deployPolicy{}).verify(plan); e == nil {
		t.Fatal("sin política")
	}
	r := p.Rules[0]
	r.Scope = "empresa/saa/*"
	if r.valid() {
		t.Fatal("prefijo parcial")
	}
	r = p.Rules[0]
	r.Environment = "production"
	if r.valid() {
		t.Fatal("producción")
	}
	r = p.Rules[0]
	r.Stack = "tienda-prod"
	if r.valid() {
		t.Fatal("stack ajeno a dev")
	}
	p.Rules[0].Service = "otro"
	if _, e := p.verify(plan); e == nil {
		t.Fatal("cambió la política")
	}
}

func TestDeployer(t *testing.T) {
	p, plan := deployFixture(t)
	target := p.Rules[0]
	job := assignment{ID: 13, Plan: plan, Digest: "sha256:" + strings.Repeat("c", 64)}
	pinned := target.Image + "@" + job.Digest
	for _, fail := range []string{"", "inspect", "migration", "update", "verify"} {
		t.Run("failure_"+fail, func(t *testing.T) {
			var steps []string
			w := releaseWorker{role: deployRole}
			w.docker = func(ctx context.Context, input io.Reader, args ...string) (string, error) {
				switch args[0] {
				case "pull":
					if args[1] != pinned {
						t.Fatal(args)
					}
					steps = append(steps, "pull")
				case "run":
					if !slices.Contains(args, pinned) || !slices.Contains(args, "/run/secrets/tienda-dev-env") || !slices.Contains(args, target.Network) || !slices.Contains(args, "./bin/migrate") || slices.Contains(args, "/var/run/docker.sock") {
						t.Fatal(args)
					}
					steps = append(steps, "migration")
					if fail == "migration" {
						return "", errors.New("migration failed")
					}
				case "service":
					if args[len(args)-1] != "tienda-dev_web" {
						t.Fatal(args)
					}
					if args[1] == "update" {
						steps = append(steps, "update")
						if !slices.Contains(args, pinned) {
							t.Fatal(args)
						}
						if fail == "update" {
							return "", errors.New("update failed")
						}
					} else if len(steps) == 0 {
						steps = append(steps, "inspect")
						if fail == "inspect" {
							return "{}", nil
						}
						return `{"com.docker.stack.namespace":"tienda-dev","sdv.environment":"dev","sdv.repository":"empresa/saas/tienda"}`, nil
					} else {
						steps = append(steps, "verify")
						if fail == "verify" {
							return "old-image", nil
						}
						return pinned, nil
					}
				default:
					t.Fatal(args)
				}
				return "", nil
			}
			var result completion
			ok := w.deploy(context.Background(), job, target, &result)
			expected := []string{"inspect", "pull", "migration", "update", "verify"}
			if fail != "" {
				expected = expected[:slices.Index(expected, fail)+1]
			}
			if ok != (fail == "") || !slices.Equal(expected, steps) {
				t.Fatal(ok, steps)
			}
		})
	}
}
