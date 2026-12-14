"""Solo para una instalación descartable con tests/workers.yml, sin runner."""
import http.cookiejar
import json
import os
import re
import secrets
import time
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import HTTPCookieProcessor, Request, build_opener

base = "http://localhost:13087"
repo = "equipo/saas/demo"
web = build_opener(HTTPCookieProcessor(http.cookiejar.CookieJar()))


def form(route, **args):
    return web.open(Request(base + route, urlencode(args).encode(), {"Origin": base})).read().decode()


def secret(name):
    return Path(".secrets/" + name).read_text().strip()


def post(route, token, data=None, status=200):
    raw = json.dumps(data or {}).encode()
    headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
    try:
        res = build_opener().open(Request(base + route, raw, headers))
    except HTTPError as e:
        res = e
    assert res.status == status, (route, res.status)
    return res.read()


def api(tool, **args):
    return json.loads(post("/api/v1/tools/" + tool, token, args))


def pipeline(job):
    return api("get_pipeline_log", app=repo, id=job)["status"]


form("/", action="login", name="admin", password=secret("admin_password"))
page = form("/?tab=mcp", action="newMCP", scope="*", access=3, label="worker-test", days=1)
token = re.search(r'id="issued-token"[^>]*>([^<]+)', page)[1]
api("create_group", parent="", name="equipo")
api("create_group", parent="equipo", name="saas")
api("create_project", parent="equipo/saas", name="demo")
manifest = """branch: dev
environment: dev
stack: demo-dev
image: 127.0.0.1:15086/equipo/saas/demo
test: [/bin/true]
migrations: true
"""
def file(path, content, action="create"):
    return dict(action=action, path=path, content=content)


initial = api("commit_files", app=repo, branch="main", expected_head="", message="init",
              changes=[file(".sdv-deploy.yml", manifest), file("Dockerfile", "FROM alpine:3.23\n")])
assert "pipeline_id" not in initial
api("create_branch", app=repo, branch="dev", **{"from": "main"})
denied = api("commit_files", app=repo, branch="dev", expected_head=initial["sha"], message="prod",
             changes=[file(".sdv-deploy.yml", manifest.replace("environment: dev", "environment: prod"), "update")])
assert pipeline(denied["pipeline_id"]) == "error"
change = api("commit_files", app=repo, branch="dev", expected_head=denied["sha"], message="dev",
             changes=[file(".sdv-deploy.yml", manifest, "update"),
                      file(".gitlab-ci.yml", "test:\n  script: echo ok\n")])
job = change["pipeline_id"]
builder = secret("builder_token")
deployer = secret("deployer_dev_token")
runner = secret("runner_token")
build = "/workers/v1/builder/"
deploy = "/workers/v1/deployer-dev/"
post(deploy + "next", builder, status=404)
post(build + "next", deployer, status=404)
post(build + "next", runner, status=404)
post(build + "next", builder, status=204)
assert int(post("/ci/next", runner)) == job
post("/ci/result?id=%d&ok=1" % job, runner)
assert pipeline(job) == "construir"
if os.getenv("TEST_BUILDER"):
    for _ in range(60):
        state = pipeline(job)
        if state not in ("construir", "construyendo"):
            break
        time.sleep(2)
    assert state == "aprobar", state
else:
    claim = json.loads(post(build + "next", builder))
    assert claim["ID"] == job
    result = dict(ID=job, Lease=claim["Lease"], OK=True, Stage="push", Digest="bad")
    post(build + "finish", builder, result, 409)
    result["Digest"] = "sha256:" + "a" * 64
    post(build + "finish", builder, result, 204)
    post(build + "finish", builder, result, 409)
post(deploy + "next", deployer, status=204)
route = "/?p=" + repo + "&tab=pipelines"
page = web.open(base + route).read().decode()
assert "Aprobar despliegue en dev" in page
digest = re.search(r'name="digest" value="([^"]+)"', page)[1]
args = dict(action="approveDeploy", path=repo, id=job, digest=digest, revision=change["sha"])
# Un administrador del proyecto no puede aprobar su propio despliegue.
pw = secrets.token_hex(20)
api("create_user", name="maintainer", password=pw)
api("set_member_role", path=repo, user="maintainer", level=3)
owner = web
web = build_opener(HTTPCookieProcessor(http.cookiejar.CookieJar()))
form("/", action="login", name="maintainer", password=pw)
assert "Aprobar despliegue en dev" not in web.open(base + route).read().decode()
assert "Necesitás administración global" in form(route, **args)
web = owner
form(route, **dict(args, digest="bad"))
post(deploy + "next", deployer, status=204)
form(route, **args)
assert pipeline(job) == "aprobado"
task = json.loads(post(deploy + "next", deployer))
assert task["ID"] == job and task["Digest"] == digest
post(deploy + "next", deployer, status=204)
done = dict(ID=job, Lease=task["Lease"], Stage="verify", OK=True)
post(deploy + "finish", builder, done, 404)
post(deploy + "finish", deployer, done, 204)
assert pipeline(job) == "correcto"
# La política automática solo corresponde a este repositorio de prueba.
if not os.getenv("TEST_BUILDER"):
    auto_repo = "equipo/saas/barberia"
    api("create_project", parent="equipo/saas", name="barberia")
    base_commit = api("commit_files", app=auto_repo, branch="main", expected_head="", message="init",
                      changes=[file(".sdv-deploy.yml", manifest.replace("demo-dev", "barberia").replace("/demo", "/barberia"))])
    api("create_branch", app=auto_repo, branch="dev", **{"from": "main"})
    auto = api("commit_files", app=auto_repo, branch="dev", expected_head=base_commit["sha"],
               message="test", changes=[file(".gitlab-ci.yml", "test:\n  script: echo ok\n")])
    aid = auto["pipeline_id"]
    post(build + "next", builder, status=204)
    assert int(post("/ci/next", runner)) == aid
    post("/ci/result?id=%d&ok=1" % aid, runner)
    current = json.loads(post(build + "next", builder))
    assert current["ID"] == aid
    receipt = dict(result, ID=aid, Lease=current["Lease"])
    post(build + "finish", builder, dict(receipt, Stage="test"), 409)
    post(build + "finish", builder, dict(receipt, Digest="bad"), 409)
    post(deploy + "next", deployer, status=204)
    post(build + "finish", builder, receipt, 204)
    audit = api("get_pipeline_log", app=auto_repo, id=aid)
    assert audit["status"] == "aprobado" and "automática" in audit["log"]
    approved = json.loads(post(deploy + "next", deployer))
    assert approved["ID"] == aid and approved["Digest"] == receipt["Digest"]
    assert approved["Plan"]["Manifest"]["Stack"] == "barberia"
    post(deploy + "finish", deployer, dict(done, ID=aid, Lease=approved["Lease"]), 204)
    failed = api("retry_pipeline", app=auto_repo, id=aid)["id"]
    assert int(post("/ci/next", runner)) == failed
    post("/ci/result?id=%d&ok=1" % failed, runner)
    current = json.loads(post(build + "next", builder))
    post(build + "finish", builder, dict(receipt, ID=failed, Lease=current["Lease"], OK=False), 204)
    assert api("get_pipeline_log", app=auto_repo, id=failed)["status"] == "error"
    post(deploy + "next", deployer, status=204)
    print("OK: aprobación automática dev y rechazo de builds inválidos")
# Una aprobación anterior no autoriza desplegar si la rama avanzó.
old = api("retry_pipeline", app=repo, id=job)["id"]
assert int(post("/ci/next", runner)) == old
post("/ci/result?id=%d&ok=1" % old, runner)
if not os.getenv("TEST_BUILDER"):
    claim = json.loads(post(build + "next", builder))
    post(build + "finish", builder, dict(result, ID=old, Lease=claim["Lease"]), 204)
    form(route, **dict(args, id=old))
    assert pipeline(old) == "aprobado"
    api("commit_files", app=repo, branch="dev", expected_head=change["sha"], message="new",
        changes=[file("new.txt", "change")])
    post(deploy + "next", deployer, status=204)
    assert pipeline(old) == "cancelado"
print("OK: reglas, CI, builder, digest, aprobación y cola de despliegue", digest)
