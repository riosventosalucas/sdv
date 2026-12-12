package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCI(t *testing.T) {
	const cfg = `default:
  image: alpine:3.23
  before_script: [echo inicio]
stages: [build, test]
variables:
  MESSAGE: "a'b"
test:
  script: test "$MESSAGE" = "a'b"
  rules:
    - if: '$CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH'
compile:
  stage: build
  script: echo ok
`
	for _, branch := range []string{"main", "test"} {
		plan, err := parsePlan(cfg, branch, "123456789", "demo/app")
		if err != nil || len(plan) < 1 || plan[0].Name != "compile" {
			t.Fatalf("plan: %v %v", plan, err)
		}
		if (len(plan) == 2) != (branch == "main") {
			t.Fatal("rules")
		}
		for _, s := range plan {
			if out, err := exec.Command("sh", "-c", s.Script).CombinedOutput(); err != nil || !strings.Contains(string(out), "inicio") {
				t.Fatalf("%v %s", err, out)
			}
		}
	}
}
func TestUnsupported(t *testing.T) {
	for _, cfg := range []string{"include: foo.yml", "job:\n  script: echo ok\n  services: [mysql]", "job:\n  script: echo ok\n  rules:\n    - changes: [src]", "job:\n  script: echo ok\n  image: not-approved"} {
		if _, err := parsePlan(cfg, "main", "123456789", "demo/app"); err == nil {
			t.Fatal(cfg)
		}
	}
}
func TestFailure(t *testing.T) {
	plan, err := parsePlan("job:\n  script: ['false','echo later']\n  after_script: echo cleanup", "main", "123456789", "demo/app")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("sh", "-c", plan[0].Script).CombinedOutput()
	if err == nil || string(out) != "cleanup\n" {
		t.Fatalf("%v %s", err, out)
	}
}
func TestMarkdown(t *testing.T) {
	s := string(markdown("# Título\n\n<script>unsafe()</script>\n\n[x](javascript:alert)"))
	if !strings.Contains(s, "<h1>") || strings.Contains(s, "<script>") || strings.Contains(s, "javascript:") {
		t.Fatal(s)
	}
}
