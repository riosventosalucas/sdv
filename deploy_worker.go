package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

type releaseWorker struct {
	role, server, key string
	rules             deployPolicy
	docker            func(context.Context, io.Reader, ...string) (string, error)
}

var workerHTTP = &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirección de worker bloqueada") }}

func (w releaseWorker) request(op string, body completion) (*http.Response, error) {
	data, _ := json.Marshal(body)
	req, e := http.NewRequest("POST", w.server+"/workers/v1/"+w.role+"/"+op, bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+w.key)
	req.Header.Set("Content-Type", "application/json")
	res, e := workerHTTP.Do(req)
	if e != nil {
		return nil, e
	}
	if res.StatusCode != 200 && res.StatusCode != 204 {
		res.Body.Close()
		return nil, fmt.Errorf("worker %s HTTP %d", op, res.StatusCode)
	}
	return res, nil
}
func runWorker(role string) error {
	if role != builderRole && role != deployRole {
		return errors.New("worker inválido")
	}
	u, e := endpoint("SERVER", os.Getenv("SERVER"))
	if e != nil {
		return e
	}
	if u.Scheme != "https" && u.Host != "app:8080" {
		return errors.New("el worker remoto requiere HTTPS")
	}
	rules, e := loadPolicy(os.Getenv("SDV_DEPLOY_POLICY"))
	if e != nil {
		return e
	}
	w := releaseWorker{role, u.String(), secret(strings.ReplaceAll(role, "-", "_") + "_token"), rules, dockerCommand}
	for {
		worked, err := w.poll()
		if err != nil {
			log.Print(err)
		}
		if !worked || err != nil {
			time.Sleep(5 * time.Second)
		}
	}
}
func (w releaseWorker) poll() (bool, error) {
	res, e := w.request("next", completion{})
	if e != nil {
		return false, e
	}
	defer res.Body.Close()
	if res.StatusCode == 204 {
		return false, nil
	}
	var job assignment
	if err := json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(&job); err != nil {
		return false, err
	}
	result := completion{ID: job.ID, Lease: job.Lease, Stage: "policy"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if target, err := w.rules.verify(job.Plan); err == nil {
		if w.role == builderRole {
			result.OK = w.build(ctx, job, target, &result)
		} else if digestPattern.MatchString(job.Digest) {
			result.OK = w.deploy(ctx, job, target, &result)
		}
	}
	log.Printf("job=%d role=%s stage=%s success=%t", job.ID, w.role, result.Stage, result.OK)
	// Reintentar solo el acuse. Nunca volver a ejecutar la migración automáticamente.
	for attempt := 0; attempt < 3; attempt++ {
		done, err := w.request("finish", result)
		if err == nil {
			done.Body.Close()
			return true, nil
		}
		e = err
		if attempt < 2 {
			time.Sleep(time.Second * time.Duration(attempt+1))
		}
	}
	return true, fmt.Errorf("job %d sin confirmación: %w", job.ID, e)
}

// Conservar solo la cola de stdout. Los logs del contenedor podrían incluir credenciales.
type tailBuffer []byte

func (t *tailBuffer) Write(b []byte) (int, error) {
	const limit = 8192
	n := len(b)
	if n > limit {
		b = b[n-limit:]
	}
	*t = append(*t, b...)
	if len(*t) > limit {
		*t = (*t)[len(*t)-limit:]
	}
	return n, nil
}
func dockerCommand(ctx context.Context, input io.Reader, args ...string) (string, error) {
	var out tailBuffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = input
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimSpace(string(out)), err
}

var pushDigest = regexp.MustCompile(`(?m)digest: (sha256:[0-9a-f]{64}) size: [0-9]+\s*$`)

func (w releaseWorker) build(ctx context.Context, j assignment, t target, result *completion) bool {
	result.Stage = "archive"
	archive, e := w.request("archive", *result)
	if e != nil {
		return false
	}
	defer archive.Body.Close()
	tag := fmt.Sprintf("%s:%s-%d", t.Image, j.Plan.Revision, j.ID)
	result.Stage = "build"
	if _, e = w.docker(ctx, archive.Body, "build", "--tag", tag, "-"); e != nil {
		return false
	}
	result.Stage = "test"
	if !w.runContainer(ctx, j, tag, j.Plan.Manifest.Test, "none", false) {
		return false
	}
	result.Stage = "push"
	output, e := w.docker(ctx, nil, "push", tag)
	if e != nil {
		return false
	}
	match := pushDigest.FindAllStringSubmatch(output, -1)
	if len(match) == 0 {
		return false
	}
	result.Digest = match[len(match)-1][1]
	return true
}
func (w releaseWorker) runContainer(ctx context.Context, j assignment, image string, cmd []string, network string, env bool) bool {
	name := fmt.Sprintf("sdv-%s-%d", w.role, j.ID)
	args := []string{"run", "--rm", "--name", name, "--network", network, "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", setting("SDV_TASK_MEMORY", "256m"), "--cpus", setting("SDV_TASK_CPUS", "1"), "--pids-limit", "128", "--log-driver", "none"}
	if env {
		args = append(args, "--env-file", "/run/secrets/"+j.Plan.Manifest.Stack+"-env")
	}
	args = append(args, "--entrypoint", cmd[0], image)
	_, e := w.docker(ctx, nil, append(args, cmd[1:]...)...)
	if ctx.Err() != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		w.docker(cleanup, nil, "rm", "-f", name)
	}
	return e == nil
}
func (w releaseWorker) deploy(ctx context.Context, j assignment, t target, result *completion) bool {
	service := t.Stack + "_" + t.Service
	image := t.Image + "@" + j.Digest
	result.Stage = "inspect"
	raw, e := w.docker(ctx, nil, "service", "inspect", "--format", "{{json .Spec.Labels}}", service)
	var labels map[string]string
	if e != nil || json.Unmarshal([]byte(raw), &labels) != nil || labels["com.docker.stack.namespace"] != t.Stack || labels["sdv.environment"] != "dev" || labels["sdv.repository"] != t.Repository {
		return false
	}
	if len(t.Migration) > 0 {
		result.Stage = "pull"
		if _, e = w.docker(ctx, nil, "pull", image); e != nil {
			return false
		}
		result.Stage = "migration"
		if !w.runContainer(ctx, j, image, t.Migration, t.Network, t.EnvSecret) {
			return false
		}
	}
	result.Stage = "update"
	if _, e = w.docker(ctx, nil, "service", "update", "--detach=false", "--with-registry-auth", "--image", image, service); e != nil {
		return false
	}
	result.Stage = "verify"
	current, e := w.docker(ctx, nil, "service", "inspect", "--format", "{{.Spec.TaskTemplate.ContainerSpec.Image}}", service)
	return e == nil && current == image
}
