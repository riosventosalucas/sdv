package main

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
)

const (
	builderRole = "builder"
	deployRole  = "deployer-dev"
)

type assignment struct {
	ID     int64
	Lease  string
	Plan   releasePlan
	Digest string
}
type completion struct {
	ID     int64
	Lease  string
	OK     bool
	Digest string
	Stage  string
}

func setupDeployments() {
	file := os.Getenv("SDV_DEPLOY_POLICY")
	if file == "" {
		return
	}
	var err error
	policy, err = loadPolicy(file)
	check(err)
	builder, deployer := secret("builder_token"), secret("deployer_dev_token")
	if builder == deployer || builder == runnerKey || deployer == runnerKey || len(builder) < 32 || len(deployer) < 32 {
		log.Fatal("Usá tokens distintos de al menos 32 caracteres para cada worker")
	}
	http.Handle("POST /workers/v1/{role}/{op}", workerHandler(builder, deployer))
}

func workerHandler(builder, deployer string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role, op := r.PathValue("role"), r.PathValue("op")
		key := map[string]string{builderRole: builder, deployRole: deployer}[role]
		w.Header().Set("Cache-Control", "no-store")
		if key == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+key)) != 1 {
			http.NotFound(w, r)
			return
		}
		if op == "next" {
			job, e := claimRelease(role)
			if e != nil {
				log.Print(e)
				http.Error(w, "cola no disponible", 503)
				return
			}
			if job == nil {
				w.WriteHeader(204)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(job)
			return
		}
		var result completion
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&result) != nil || result.ID <= 0 || result.Lease == "" {
			http.Error(w, "datos inválidos", 400)
			return
		}
		if role == builderRole && op == "archive" {
			var path, rev string
			if db.QueryRow("SELECT j.path,j.rev FROM jobs j JOIN deployments d ON d.job=j.id WHERE j.id=? AND j.state='construyendo' AND d.lease=?", result.ID, result.Lease).Scan(&path, &rev) != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/x-tar")
			cmd := exec.CommandContext(r.Context(), "git", "--git-dir="+repo(path), "archive", "--format=tar", rev)
			cmd.Stdout = w
			if cmd.Run() != nil {
				panic(http.ErrAbortHandler)
			}
			return
		}
		if op != "finish" {
			http.NotFound(w, r)
			return
		}
		if !finishRelease(role, result) {
			http.Error(w, "resultado inválido o vencido", 409)
			return
		}
		w.WriteHeader(204)
	})
}

func currentPlan(path string, p releasePlan) bool {
	r, e := policy.verify(p)
	return e == nil && r.AutoApprove == p.AutoApprove && (!p.AutoApprove || r.Environment == "dev") && heads(path)[p.Manifest.Branch] == p.Revision
}
func claimRelease(role string) (*assignment, error) {
	ready, active := "construir", "construyendo"
	if role == deployRole {
		ready, active = "aprobado", "desplegando"
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var job assignment
	var body []byte
	var path, approved string
	err = tx.QueryRow(`SELECT j.id,j.path,d.plan,d.digest,d.approver FROM jobs j JOIN deployments d ON d.job=j.id
 WHERE j.state=? AND NOT EXISTS(SELECT 1 FROM deployments busy WHERE busy.busy_stack=d.stack)
 ORDER BY j.id LIMIT 1 FOR UPDATE SKIP LOCKED`, ready).Scan(&job.ID, &path, &body, &job.Digest, &approved)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(body, &job.Plan) != nil || !currentPlan(path, job.Plan) || (role == deployRole && (!digestPattern.MatchString(job.Digest) || approved == "")) {
		_, err = tx.Exec("UPDATE jobs SET state='cancelado',output=CONCAT(output,?) WHERE id=?", "\nRevisión o política desactualizada.", job.ID)
		if err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	job.Lease = rand.Text()
	_, err = tx.Exec("UPDATE deployments SET lease=?,busy_stack=IF(?,stack,NULL) WHERE job=?", job.Lease, role == deployRole, job.ID)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec("UPDATE jobs SET state=?,started=NOW() WHERE id=?", active, job.ID)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &job, nil
}

func finishRelease(role string, r completion) bool {
	active, state := "construyendo", "aprobar"
	if role == deployRole {
		active, state = "desplegando", "correcto"
	} else if r.OK && !digestPattern.MatchString(r.Digest) {
		return false
	}
	if !r.OK {
		state = "error"
		r.Digest = ""
	}
	if !serviceName.MatchString(r.Stage) {
		return false
	}
	approver := ""
	if role == builderRole && r.OK {
		if r.Stage != "push" {
			return false
		}
		var path string
		var body []byte
		var plan releasePlan
		if db.QueryRow("SELECT j.path,d.plan FROM jobs j JOIN deployments d ON d.job=j.id WHERE j.id=? AND j.state=? AND d.lease=?", r.ID, active, r.Lease).Scan(&path, &body) != nil || json.Unmarshal(body, &plan) != nil {
			return false
		}
		if !currentPlan(path, plan) {
			state = "cancelado"
		} else if plan.AutoApprove && plan.Manifest.Environment == "dev" {
			state = "aprobado"
			approver = "policy:auto_approve"
		}
	}
	msg := fmt.Sprintf("\n%s · %s · %s", role, r.Stage, state)
	if role == builderRole && r.OK {
		msg += " · " + r.Digest
		if approver != "" {
			msg += "\nAprobación automática por política de dev."
		}
		if state == "cancelado" {
			msg += "\nRevisión o política desactualizada."
		}
	}
	res, e := db.Exec(`UPDATE jobs j JOIN deployments d ON d.job=j.id
 SET j.state=?,j.output=CONCAT(j.output,?),d.digest=IF(?,?,d.digest),d.approver=IF(?,?,d.approver),d.busy_stack=NULL,d.lease=''
 WHERE j.id=? AND j.state=? AND d.lease=?`, state, msg, role == builderRole, r.Digest, role == builderRole, approver, r.ID, active, r.Lease)
	if e != nil {
		log.Print(e)
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// Las decisiones manuales requieren una cuenta global y el digest revisado.
func decideRelease(r *http.Request, user string) string {
	f := r.PostFormValue
	id, err := strconv.ParseInt(f("id"), 10, 64)
	if err != nil || id <= 0 || !platformAdmin(user) {
		return "Necesitás administración global."
	}
	const failed = "La solicitud cambió o ya no está disponible."
	var path, digest string
	var raw []byte
	if db.QueryRow(`SELECT j.path,d.plan,d.digest FROM jobs j JOIN deployments d ON j.id=d.job JOIN nodes n ON n.storage=j.path
 WHERE n.path=? AND j.id=? AND j.state='aprobar'`, f("path"), id).Scan(&path, &raw, &digest) != nil {
		return failed
	}
	var plan releasePlan
	if json.Unmarshal(raw, &plan) != nil || digest != f("digest") || plan.Revision != f("revision") || !digestPattern.MatchString(digest) {
		return failed
	}
	state := "cancelado"
	if f("action") == "approveDeploy" {
		if !currentPlan(path, plan) {
			return "Cambió la rama o la política. Generá otro pipeline."
		}
		state = "aprobado"
	}
	res, err := db.Exec(`UPDATE jobs j JOIN deployments d ON d.job=j.id SET j.state=?,d.approver=?,j.output=CONCAT(j.output,?)
 WHERE j.id=? AND j.state='aprobar' AND d.digest=?`, state, user, "\n"+state+" por "+user, id, digest)
	if err != nil {
		return failed
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return failed
	}
	log.Printf("deployment=%d actor=%s decision=%s", id, user, state)
	return ""
}
