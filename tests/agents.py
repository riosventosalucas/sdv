"""Prueba destructiva solo para un Compose descartable con images y sin runner."""
import base64
import http.cookiejar
import json
import os
import re
import secrets
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import HTTPCookieProcessor, Request, build_opener

base = "http://localhost:" + str(int(sys.argv[1]))
web = build_opener(HTTPCookieProcessor(http.cookiejar.CookieJar()))
group = "test-" + secrets.token_hex(4)
user = "user-" + group
project = group + "/demo"
app = project + "/web"


def form(route, **data):
    req = Request(base + route, urlencode(data).encode(), {"Origin": base})
    return web.open(req).read().decode()


def issue(scope, access):
    page = form("/?tab=mcp", action="newMCP", label=group, scope=scope, access=access, days=1)
    token = re.search(r'id="issued-token"[^>]*>([^<]+)', page)
    assert token, "No se pudo emitir el token"
    return token[1]


def request(token, route, data=None, status=200, basic=False):
    auth = "Bearer " + token
    if basic:
        auth = "Basic " + base64.b64encode(("sdv-agent:" + token).encode()).decode()
    headers = {"Authorization": auth, "Content-Type": "application/json",
               "Accept": "application/json, text/event-stream"}
    req = Request(base + route, None if data is None else json.dumps(data).encode(), headers)
    try:
        # Sin cookies de sesión.
        res = build_opener().open(req)
    except HTTPError as err:
        res = err
    body = res.read()
    assert res.status == status, (route, res.status, body[:180])
    if status == 200 and not basic:
        return json.loads(body)


def call(token, tool, status=200, **data):
    return request(token, "/api/v1/tools/" + tool, data, status)


def mcp(token, tool, **data):
    reply = request(token, "/mcp", {"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                                   "params": {"name": tool, "arguments": data}})
    assert "result" in reply and not reply["result"].get("isError"), reply
    return json.loads(reply["result"]["content"][0]["text"])


form("/", action="login", name="admin", password=Path(".secrets/admin_password").read_text().strip())
root = issue("*", 3)
assert "create_user" in request(root, "/api/v1/tools")
mcp(root, "create_group", parent="", name=group)
admin = issue(group, 3)
call(admin, "create_group", 400, parent="", name="outside")
call(admin, "create_user", 404, name=user)
created = mcp(admin, "create_project", parent=group, name="demo")
assert created["app"] == project and created["clone_url"] == base + "/" + project + ".git"
assert call(admin, "list_applications")["applications"] == [project]
assert "Repositorio vacío" in web.open(base + "/?p=" + project).read().decode()
call(admin, "create_application", parent=project, name="web")
call(admin, "create_application", parent=project, name="other")
pw = secrets.token_hex(16)
call(root, "create_user", name=user, password=pw)
call(admin, "set_member_role", path=project, user=user, level=2)
admin_web = web
web = build_opener(HTTPCookieProcessor(http.cookiejar.CookieJar()))
form("/", action="login", name=user, password=pw)
limited = issue(project, 2)
assert "commit_files" in request(limited, "/api/v1/tools")
for scope, level in [("*", 0), (project, 3), (group, 0)]:
    page = form("/?tab=mcp", action="newMCP", label=group, scope=scope, access=level, days=1)
    assert 'id="issued-token"' not in page
user_web = web
web = admin_web
call(admin, "set_member_role", path=project, user=user, level=1)
assert "commit_files" not in request(limited, "/api/v1/tools")
assert call(admin, "list_members", path=project)["members"][0]["user"] == user
call(admin, "set_member_role", path=project, user=user, level=0)
assert not call(admin, "list_members", path=project)["members"]
request(limited, "/api/v1/tools", status=401)
# Un administrador de proyecto no puede otorgar acceso global.
call(admin, "set_member_role", path=project, user=user, level=3)
web = user_web
assert "Necesitás ser administrador global" in form("/", action="promote", name="other")
assert 'href="/?tab=users"' not in web.open(base + "/").read().decode()
web = admin_web
page = form("/?tab=users", action="promote", name=user)
assert f'data-account="{user}" data-action="demote"' in page
web = user_web
page = web.open(base + "/?tab=users").read().decode()
assert 'data-account="admin"' not in page and "Cuenta protegida" in page
assert "No podés cambiar" in form("/?tab=users", action="demote", name="admin")
assert "No podés cambiar" in form("/?tab=users", action="demote", name=user)
global_token = issue("*", 3)
assert user in call(global_token, "list_users")["users"]
call(global_token, "create_user", name="new-" + group, password=secrets.token_hex(16))
call(global_token, "create_group", parent="", name="root-" + group)
assert group in web.open(base + "/?p=" + group).read().decode()
web = admin_web
page = form("/?tab=users", action="demote", name=user)
assert f'data-account="{user}" data-action="promote"' in page
request(global_token, "/api/v1/tools", status=401)
assert 'href="/?tab=users"' not in user_web.open(base + "/").read().decode()
assert project in user_web.open(base + "/?p=" + project).read().decode()
form("/?tab=users", action="promote", name=user)
request(global_token, "/api/v1/tools", status=401)
form("/?tab=users", action="demote", name=user)
assert len(call(admin, "list_nodes")["nodes"]) == 4
if "--project" in sys.argv:
    # Simular un proyecto creado con la estructura anterior, sin alterar su aplicación.
    parent = group + "/saas"
    app = parent + "/barberia"
    legacy = app + "/principal"
    call(admin, "create_group", parent=group, name="saas")
    old = call(admin, "create_project", parent=parent, name="barberia", mode="container")
    assert not old["has_repository"]
    call(admin, "create_application", parent=app, name="principal")
    mcp(admin, "commit_files", app=legacy, branch="main", expected_head="", message="original",
        changes=[{"action": "create", "path": "original.txt", "content": "original"}])
    assert "Activar repositorio Git" in web.open(base + "/?p=" + app).read().decode()
    call(admin, "enable_project_repository", 400, path=group)
    result = mcp(admin, "enable_project_repository", path=app)
    assert result["clone_url"] == base + "/" + app + ".git"
    call(admin, "enable_project_repository", 400, path=app)
    assert call(admin, "read_file", app=legacy, path="original.txt")["content"] == "original"
    assert not call(admin, "list_branches", app=app)["branches"]
    assert legacy in web.open(base + "/?p=" + app + "&tab=applications").read().decode()
    page = web.open(base + "/?p=" + app).read().decode()
    assert "git clone " + result["clone_url"] in page and "Repositorio vacío" in page
dev = issue(app, 2)
reader = issue(app, 0)
proposal = issue(app, 1)
expected = [app, legacy] if "--project" in sys.argv else [app]
assert call(dev, "list_applications")["applications"] == expected
call(dev, "list_branches", 400, app=project + "/other")
call(reader, "create_merge_request", 404)
call(proposal, "commit_files", 404)
call(dev, "set_member_role", 404)
call(dev, "commit_files", 400, app=app)
initial = mcp(dev, "commit_files", app=app, branch="main", expected_head="", message="init",
              changes=[{"action": "create", "path": "README.md", "content": "hola"},
                       {"action": "create", "path": ".sdv.sh", "content": "echo test"}])
sha = initial["sha"]
job = initial["pipeline_id"]
call(dev, "cancel_pipeline", app=app, id=job)
assert call(dev, "retry_pipeline", app=app, id=job)["id"] > job
assert call(dev, "run_pipeline", app=app, branch="main")["id"] > job
call(dev, "create_branch", app=app, branch="feature/test", **{"from": "main"})
changes = [{"action": "update", "path": "README.md", "content": "cambio"},
           {"action": "create", "path": "src/index.html", "content": "hola"},
           {"action": "delete", "path": ".sdv.sh"}]
commit = dict(app=app, branch="feature/test", expected_head=sha, message="cambio")
call(dev, "commit_files", 400, **commit, changes=[{"action": "create", "path": "../bad"}])
call(dev, "commit_files", 400, **commit, changes=[{"action": "update", "path": "README.md"}])
head = call(dev, "commit_files", **commit, changes=changes)["sha"]
call(dev, "commit_files", 400, **commit, changes=changes)
call(dev, "delete_branch", 400, app=app, branch="feature/test", expected_head=head)
mr = dict(app=app, source="feature/test", target="main", title="cambios")
first = call(proposal, "create_merge_request", **mr)["id"]
call(dev, "close_merge_request", app=app, id=first)
second = call(proposal, "create_merge_request", **mr)["id"]
call(dev, "merge_merge_request", 400, app=app, id=second, base=head, head=head)
mcp(dev, "merge_merge_request", app=app, id=second, base=sha, head=head)
call(dev, "delete_branch", app=app, branch="feature/test", expected_head=head)
assert mcp(reader, "read_file", app=app, path="README.md")["content"] == "cambio"
assert "cambio" in web.open(base + "/?p=" + app).read().decode()
if "--project" in sys.argv:
    assert call(admin, "read_file", app=legacy, path="original.txt")["content"] == "original"
    assert not call(admin, "list_pipelines", app=legacy)["pipelines"]
request(dev, "/v2/" + app + "/tags/list", basic=True, status=404)
request(dev, "/" + app + ".git/info/refs?service=git-upload-pack", basic=True)
request(dev, "/" + project + "/other.git/info/refs?service=git-upload-pack", basic=True, status=404)
request(reader, "/v2/", basic=True, status=401)
request(dev, "/v2/", basic=True)
with tempfile.TemporaryDirectory() as work:
    env = dict(os.environ, DOCKER_CONFIG=work, GIT_TERMINAL_PROMPT="0", GIT_CONFIG_COUNT="1",
               GIT_CONFIG_KEY_0="http.extraHeader", GIT_CONFIG_VALUE_0="Authorization: Basic " +
               base64.b64encode(("sdv-agent:" + dev).encode()).decode())

    def run(*args, data=None):
        subprocess.run(args, input=data, cwd=work, env=env, check=True, stdout=subprocess.DEVNULL)

    run("git", "clone", "-q", base + "/" + app + ".git", "repo")
    if "--project" in sys.argv:
        run("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", "key")
        form("/?tab=keys", action="addKey", label=group, key=Path(work, "key.pub").read_text())
        ssh_port = int(os.environ.get("SDV_SSH_PORT", "2223"))
        env["GIT_SSH_COMMAND"] = (f"ssh -F /dev/null -i {work}/key -o IdentitiesOnly=yes "
                                  f"-o UserKnownHostsFile={work}/hosts -o StrictHostKeyChecking=accept-new")
        run("git", "clone", "-q", f"ssh://git@localhost:{ssh_port}/{app}.git", "ssh-repo")
        assert Path(work, "ssh-repo/README.md").read_text() == "cambio"
    run("git", "-C", "repo", "push", "-q", "origin", "main:agent-push")
    assert "agent-push" in call(dev, "list_branches", app=app)["branches"]
    host = base.removeprefix("http://")
    image = host + "/" + app + ":demo"
    run("docker", "login", "-u", "sdv-agent", "--password-stdin", host, data=dev.encode())
    run("docker", "tag", "alpine:3.23", image)
    try:
        run("docker", "push", image)
        run("docker", "pull", image)
        assert "demo" in call(dev, "list_image_tags", app=app)["tags"]
    finally:
        run("docker", "image", "rm", image)

page = web.open(base + "/?tab=mcp").read().decode()
ids = re.findall(r'<b>' + group + r'</b>.*?name="id" value="(\d+)"', page, re.S)
assert len(ids) == 5
for token_id in ids:
    form("/?tab=mcp", action="revokeMCP", id=token_id)
request(dev, "/api/v1/tools", status=401)
print("OK: MCP, API, Git, MR, CI, permisos, Docker y revocación")
