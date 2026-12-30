"""Local runtime contract checks. Also acts as a stdio ACP peer."""
import base64
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import time
from contextlib import contextmanager
from http.client import HTTPConnection
from urllib.parse import urlencode


def peer():
    def send(**fields):
        print(json.dumps(dict(jsonrpc="2.0", **fields)), flush=True)

    turns = 0
    for line in sys.stdin:
        msg = json.loads(line)
        method = msg["method"]
        params = msg["params"]
        if method == "initialize":
            assert params["protocolVersion"] == 1 and "OPENAI_API_KEY" not in os.environ
            send(id=msg["id"], result={"protocolVersion": 1})
        elif method == "session/new":
            assert Path(params["cwd"]).is_absolute()
            send(id=msg["id"], result={"sessionId": "session"})
        elif method == "session/cancel":
            Path("cancelled").write_text(params["sessionId"])
            return
        else:
            assert method == "session/prompt" and params["sessionId"] == "session"
            text = params["prompt"][0]["text"]
            if text == "wait":
                Path("waiting").touch()
                continue
            turns += 1
            send(id=78, method="session/request_permission", params={"sessionId": "session"})
            reply = json.loads(sys.stdin.readline())
            assert reply["result"]["outcome"]["outcome"] == "cancelled"
            for chunk in (str(turns), text):
                send(method="session/update", params={"sessionId": "session", "update": {
                    "sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": chunk}}})
            send(id=msg["id"], result={"stopReason": "end_turn"})


@contextmanager
def listener(binary, *args, secondary=False):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    env = dict(os.environ, FIXTURE_KEY="fixture-key", MISTER_MORPH_SERVER_AUTH_TOKEN="local-fixture", MISTER_MORPH_FILE_STATE_DIR=str(Path.cwd()))
    if "--console-base-path=/app" in args:
        mock_bin=Path("quota-bin").resolve()
        mock_bin.mkdir(exist_ok=True)
        codex=mock_bin/"codex"
        codex.write_text("#!/bin/sh\nread init; read ready; read query\necho '{\"id\":2,\"result\":{\"rateLimits\":{\"primary\":{\"usedPercent\":37,\"windowDurationMins\":300}}}}'\n")
        codex.chmod(0o700)
        env["PATH"]=str(mock_bin)+":"+env["PATH"]
    process = subprocess.Popen([binary, "console", "serve", "--console-listen", f"127.0.0.1:{port}", *args], env=env)

    def request(path, data=None, status=200, auth=True, method=None):
        conn = HTTPConnection("127.0.0.1", port, timeout=3)
        headers = {"Authorization": "Bearer local-fixture"} if auth else {}
        body = None if data is None else json.dumps(data)
        conn.request(method or ("GET" if body is None else "POST"), "/runtime/" + path, body, headers)
        response = conn.getresponse()
        result = json.loads(response.read() or b"null")
        conn.close()
        if status is None:
            return response.status
        assert response.status == status, (path, result, response.status)
        return result

    def wait(task, expected="done"):
        for _ in range(200):
            info = request("tasks/" + task["id"])
            if info["status"] == expected or (expected=="waiting" and info.get("awaiting_answer")):
                return info
            assert info["status"] in ("queued", "running", "pending"), info
            time.sleep(.02)
        raise AssertionError(info)

    try:
        for _ in range(100):
            assert process.poll() is None
            try:
                assert request("health", auth=False)["submit_enabled"]
                break
            except ConnectionRefusedError:
                time.sleep(.02)
        request("tasks/missing", status=401, auth=False)
        if "--console-base-path=/app" in args:
            def web(path, data=None, token="", status=200, method=None):
                conn = HTTPConnection("127.0.0.1", port, timeout=3)
                conn.request(method or ("GET" if data is None else "POST"), "/app/" + path,
                             None if data is None else json.dumps(data),
                             {"Authorization": "Bearer " + token} if token else {})
                response = conn.getresponse()
                body = response.read()
                conn.close()
                assert response.status == status, (path, response.status, body)
                return body

            assert b"Morph Console" in web("")
            web("api/auth/login", {"password": "wrong"}, status=401)
            web("api/auth/login", {"password": "local-fixture"}, status=401)
            assert json.loads(web("api/auth/config"))["password_required"]
            key = json.loads(web("api/auth/login", {"password": "console-fixture"}))["access_token"]
            web("api/auth/me", status=401)
            assert json.loads(web("api/auth/me", token=key))["expires_at"]
            web("api/topics", token=key)
            web("api/auth/renew", {}, key)
            assert json.loads(web("api/pwa/manifest.webmanifest"))["display"] == "standalone"
            assert b"serviceWorker" in web("") and b"fetch" in web("console_sw.js")
            def admin(path, data=None, status=200, method=None):
                return json.loads(web("api/"+path, data, key, status, method))
            local = admin("endpoints")["items"][0]
            assert local["endpoint_ref"] == "ep_console_local" and local["connected"]
            def proxy(uri, data=None, method=None):
                query = urlencode({"endpoint":local["endpoint_ref"], "uri":uri})
                return admin("proxy?"+query,data,method=method)
            request.proxy = proxy
            assert proxy("/topics?limit=1")["items"] == []
            assert proxy("/topics/activity")["topics"] == []
            layout = {"tag_order":["work"],"topic_order":{"work":["chat-test"]}}
            assert proxy("/topics/layout",layout,"PUT") == proxy("/topics/layout") == layout
            assert proxy("/models/library")["models"]
            assert proxy("/llm/profiles")["default"]["model"] == "demo"
            assert proxy("/voice/speech")["available"]
            assert proxy("/voice/speech",{"text":"hello"})["audio"]=="YQBi"
            assert admin("settings/agent/skills/store")["skills"][0]["name"]=="fixture"
            schemas=admin("settings/tools/schemas")
            assert schemas["tools"]["bash"]["parameters"]["required"]==["cmd"]
            assert schemas["tools"]["spawn"]["parameters"]["required"]==["task","tools"]
            assert {t["name"] for t in schemas["channels"]["console"]}=={"skill_install","skill_install_preview","topic_search","topic_read","workspace_use","workspace_list","work_thread","ask_user"}
            for provider in ("codex","xai"):
                assert not admin("auth/"+provider+"/status")["logged_in"]
                admin("auth/"+provider+"/login/poll",{"session_id":"missing"},404)
            assert admin("settings/agent/models",{})["models"][0]["id"]=="test-list-model"
            admin("settings/agent/models",{"endpoint":"https://example.invalid"},400)
            skills = "settings/agent/skills"
            assert admin(skills)["skills"][0]["id"] == "sample"
            assert len(admin(skills+"/dir?id=sample")["entries"]) == 2
            admin(skills+"/file?id=sample&path=link",status=404)
            assert admin(skills+"/file?id=sample&path=SKILL.md")["content"] == "Example"
            detail = admin(skills+"/detail?id=sample")
            change = {"id":"sample","content":"Updated","revision":detail["revision"]}
            assert admin(skills+"/update",change)["content"] == "Updated"
            admin(skills+"/update",change,409)
            assert admin(skills+"/remove",{"id":"sample"})["ok"]
            assert admin(skills)["skills"] == []
            assert "console-fixture" not in str(admin("settings/console"))
            assert admin("settings/console/relay-status")["state"] == "disabled"
            assert admin("settings/console",{"config_changes":{"console.user_name":"Alice"}},method="PUT")["config_values"]["console.user_name"]=="Alice"
            admin("proxy?endpoint=ep_console_local&uri=%2Fshutdown",{},403)
            admin("proxy?endpoint=ep_console_local&uri=%00",status=400)
            if os.getenv("WITH_SQLITE") != "0":
                assert admin("setup/integrity")["items"] == []
                assert "identity" in proxy("/persona/identity")
                assert proxy("/persona/identity",{"name":"Sample","soul":"First"},"PUT")["exists"]
                identity=proxy("/persona/identity",{"name":"Renamed"},"PATCH")["identity"]
                assert identity["name"]=="Renamed" and identity["soul"]=="First"
                assert proxy("/persona/files/soul.md")["content"]=="First"
                assert admin("setup/file?key=soul")["content"]=="First"
                admin("setup/file?key=soul",{"content":"Second"},method="PUT")
                assert proxy("/persona/files/soul.md")["content"]=="Second"
                assert isinstance(proxy("/contacts/list")["items"],list)
                assert isinstance(proxy("/contacts/chat-profile")["items"],list)
                assert isinstance(proxy("/journal/search?q=sample&limit=5")["events"],list)
                quota=proxy("/stats/coder/quota/refresh",{})
                assert quota["quotas"][0]["windows"][0]["used_percent"]==37,quota
                assert proxy("/stats/coder/quota")["quotas"]==quota["quotas"]
                assert isinstance(proxy("/todo/runs")["runs"],list)
                assert isinstance(proxy("/memories")["items"],list)
                tasks = proxy("/todo/tasks")
                assert isinstance(tasks["tasks"],list)
                change = {"tasks":[{"id":"sample","title":"Sample","content":"test","enabled":False}],"revision":tasks["revision"]}
                saved = proxy("/todo/tasks",change,"PUT")
                assert saved["revision"]>tasks["revision"] and saved["tasks"][0]["id"]=="sample"
                admin("proxy?endpoint=ep_console_local&uri=%2Ftodo%2Ftasks",change,409,method="PUT")
                proxy("/todo/tasks",{"tasks":tasks["tasks"],"revision":saved["revision"]},"PUT")
                flows=proxy("/heartbeat/workflows",{"items":[{"title":"Sample","enabled":False,"instructions":"check"}]},"PUT")
                flows["items"][0]["title"]="Renamed"
                assert proxy("/heartbeat/workflows",flows,"PUT")["items"][0]["id"]==flows["items"][0]["id"]
                proxy("/heartbeat/workflows",{"items":[]},"PUT")
                assert proxy("/todo/runs/history?limit=4")["limit"] == 4
                assert len(proxy("/stats/llm/daily?days=7&tz=UTC")["days"]) == 7
                assert proxy("/stats/llm/usage")["summary"]["requests"] >= 0
            admin("settings/config", {"changes":{"max_steps":23,"llm.api_key":"fixture-secret"}})
            assert "fixture-secret" not in str(admin("settings/config"))
            assert admin("secrets/info")["password_required"]
            assert "fixture-secret" not in str(admin("secrets/keys"))
            admin("secrets/reveal",{"path":"llm.api_key","password":"bad"},403)
            assert admin("secrets/reveal",{"path":"llm.api_key","password":"console-fixture"})["value"]=="fixture-secret"
            admin("secrets/reveal",{"path":"console.password","password":"console-fixture"},400)
            admin("setup/secret",{"field_path":"fallback.api_key","value":"repair"},method="PUT")
            admin("setup/secret",{"field_path":"fallback.api_key"},method="DELETE")
            agent=admin("settings/agent",{"llm":{"inference_provider":"openai","model":"demo","abilities":["chat"],"endpoint":""},"tools":{}},method="PUT")
            assert agent["secret_fields"]["llm"]["api_key"]["configured"] and "fixture-secret" not in str(agent)
            assert agent["llm"]["abilities"]==["chat"]
            assert json.loads(Path("console-test.json").read_text())["max_steps"] == 23
            admin("settings/config", {"changes":{"max_steps":-1}}, 400)
            assert proxy("/workspace/directory",{"name":"uploads","parent_path":""})["path"]=="uploads"
            assert any(row["path"]=="uploads" for row in proxy("/workspace/browse")["items"])
            assert proxy("/workspace/known",{"path":"uploads"})["workspaces"][1]["path"]=="uploads"
            assert len(proxy("/workspace/known?path=uploads",method="DELETE")["workspaces"])==1
            assert proxy("/workspace",{"workspace_dir":"uploads","topic_id":"web"},"PUT")["workspace_dir"]=="uploads"
            assert proxy("/workspace?topic_id=web")["workspace_dir"]=="uploads"
            assert proxy("/workspace?topic_id=other")["workspace_dir"]!="uploads"
            assert proxy("/workspace/tree?topic_id=web")["items"]==[]
            Path("uploads/demo.html").write_text("demo")
            preview=admin("artifacts/preview-ticket",{"endpoint_ref":local["endpoint_ref"],"dir_name":"workspace_dir","topic_id":"web","path":"demo.html"})
            assert web(preview["entry_url"].removeprefix("/app/"))==b"demo"
            assert admin("artifacts/preview-ticket/renew",{"ticket":preview["ticket"]})["entry_url"]==preview["entry_url"]
            admin("workspace", {"path":"uploads"})
            file = admin("attachments", {"path":"sample.txt","data":"SGk="})
            assert admin("artifacts/preview", {"path":file["path"]})["data"]=="SGk="
            admin("artifacts/preview", {"path":"../console-test.json"}, 404)
            assert admin("auth/me")["user_name"] == "Alice"
            assert admin("settings/auto-update", {"auto_update":{"enabled":True}},method="PUT")["auto_update"]["enabled"]
            assert not admin("settings/auto-update", {"reset":["auto_update.enabled"]},method="PUT")["auto_update"]["enabled"]
            admin("workspace", {"path":"."})
            form = (b'--fixture\r\nContent-Disposition: form-data; name="files"; filename="sample.bin"\r\n'
                    b'Content-Type: application/octet-stream\r\n\r\na\0b\r\n--fixture--\r\n')
            conn = HTTPConnection("127.0.0.1", port, timeout=3)
            conn.request("POST","/app/api/proxy?endpoint=ep_console_local&uri=%2Ffiles%2Fupload",form,
                         {"Authorization":"Bearer "+key,"Content-Type":"multipart/form-data; boundary=fixture"})
            reply = conn.getresponse()
            assert reply.status == 200, (reply.status, reply.read())
            attachment = json.loads(reply.read())["files"][0]
            conn.close()
            download=urlencode({"endpoint":local["endpoint_ref"],"uri":"/files/download?dir_name=workspace_dir&path="+attachment["path"]})
            assert web("api/proxy/download?"+download,token=key)==b"a\0b"
            assert Path(attachment["path"]).read_bytes() == b"a\0b"
            conn = HTTPConnection("127.0.0.1", port, timeout=3)
            conn.request("POST","/app/api/proxy?endpoint=ep_console_local&uri=%2Fvoice%2Ftranscribe",form.replace(b'"files"',b'"audio"').replace(b".bin",b".wav"),
                         {"Authorization":"Bearer "+key,"Content-Type":"multipart/form-data; boundary=fixture"})
            reply=conn.getresponse()
            assert reply.status==200 and json.loads(reply.read())["text"]=="hello",reply.status
            conn.close()
            request.attachment = {"dir_name":attachment["dir_name"],"path":attachment["path"]}
            ref = {"endpoint_ref":"test","url":"https://example.invalid","code":"A"*43}
            assert ref["code"] not in str(admin("endpoints",ref))
            admin("proxy", {"endpoint_ref":"test","path":"shutdown"}, 400)
            saved = admin("settings/console")
            assert saved["endpoints"] == [{"name":"test","url":ref["url"],"auth_token_configured":True}]
            edit = {"original_name":"test","name":"renamed","url":ref["url"],"auth_token":""}
            result = admin("settings/console",{"endpoints":[edit]},method="PUT")
            assert result["endpoints"][0]["name"] == "renamed" and ref["code"] not in str(result)
            assert admin("endpoints")["items"][1]["endpoint_ref"] == "renamed"
            admin("endpoints", {"endpoint_ref":"renamed","remove":True})
            assert admin("settings/console")["endpoints"] == []
            private = subprocess.check_output(["openssl","genpkey","-algorithm","EC","-pkeyopt","ec_paramgen_curve:P-256"])
            public = subprocess.check_output(["openssl","pkey","-pubout","-outform","DER"],input=private)
            trust = {"name":"test","password":"console-fixture","public_key":base64.b64encode(public).decode()}
            device = admin("auth/devices/trust",trust)
            assert "public_key" not in str(admin("auth/devices"))
            client = device["device_id"]
            challenge = json.loads(web("api/auth/trust/challenge",{"device_id":client}))
            assert challenge["server_id"]==device["server_id"]
            message = "\n".join(["mistermorph-console-device-trust-v1",device["server_id"],client,challenge["challenge"]])
            Path("challenge").write_text(message)
            signature = subprocess.check_output(["openssl","dgst","-sha256","-sign","/dev/stdin","challenge"],input=private)
            proof = {"device":{"id":client},"challenge":challenge["challenge"],"signature":base64.b64encode(signature).decode()}
            second = json.loads(web("api/auth/trust/login",proof))["access_token"]
            web("api/auth/trust/login",proof,status=401)
            ticket = admin("stream/ticket",{})["ticket"]
            with socket.create_connection(("127.0.0.1",port),timeout=3) as sock:
                sock.sendall((f"GET /app/api/notifications/ws?ticket={ticket} HTTP/1.1\r\n"
                              "Host: localhost\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"
                              "Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n").encode())
                with sock.makefile("rb") as stream:
                    assert b"101 Switching" in stream.readline()
                    while stream.readline().strip(): pass
                    header=stream.read(2)
                    assert header[0]==129 and json.loads(stream.read(header[1]))["items"]==[]
                    admin("auth/devices/revoke", {"id":client})
                    assert stream.read(2)==b"\x88\x00"
            web("api/topics",token=second,status=401)
            web("api/auth/trust/login",proof,status=401)
            key = json.loads(web("api/auth/login", {"password": "console-fixture"}))["access_token"]
        request.url = f"http://127.0.0.1:{port}/runtime"
        request.pid=process.pid
        yield request, wait
        if "--console-base-path=/app" in args:
            old = json.loads(web("api/auth/login", {"password":"console-fixture"}))["access_token"]
            admin("settings/console",{"new_password":"x"*73},400,method="PUT")
            changed = admin("settings/console",{"new_password":"second-fixture"},method="PUT")
            assert "second-fixture" not in str(changed) and "$2b$" not in str(changed)
            assert "second-fixture" not in Path("console-test.json").read_text()
            web("api/topics",token=old,status=401)
            web("api/auth/login",{"password":"console-fixture"},status=401)
            web("api/auth/login",{"password":"second-fixture"})
            web("api/auth/logout", {}, key)
            web("api/topics", token=key, status=401)
            key = json.loads(web("api/auth/login",{"password":"second-fixture"}))["access_token"]
            admin("settings/console",{"clear_password":True},method="PUT")
            assert not admin("auth/config")["password_required"]
            web("api/topics")
        if secondary:
            request("shutdown",{})
        else:
            subprocess.run([binary,"console","stop"],env=env,check=True,timeout=6)
        assert process.wait(5)==0 and secondary==Path("console/runtime.json").exists()
    finally:
        process.terminate()
        try:
            assert process.wait(5) == 0
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()


def check_recovery(binary):
    import sqlite3
    import tempfile

    with tempfile.TemporaryDirectory() as root:
        env = {"PATH": os.environ["PATH"], "HOME": root, "MISTER_MORPH_FILE_STATE_DIR": root}
        config = [binary, "--state-dir", root, "config"]
        subprocess.run([*config, "set", "llm.model", "first"], check=True, env=env, timeout=10)
        def missing_password():
            result = subprocess.run([*config, "get", "console.password"], env=env,
                                    capture_output=True, text=True, timeout=10)
            assert result.returncode == 1 and not result.stdout
            assert "console.password is not set" in result.stderr
            return result.stderr
        assert "password_hash" not in missing_password()
        subprocess.run([*config, "set", "console.password_hash", "test-marker"], env=env, check=True)
        message = missing_password()
        assert "password_hash" in message and "test-marker" not in message
        db = Path(root, "agent.db")
        # Leave committed WAL frames and a second, unfinished write behind.
        writer = """
import sqlite3, sys
db = sqlite3.connect(sys.argv[1], isolation_level=None)
assert db.execute("PRAGMA journal_mode").fetchone()[0] == "wal"
db.execute("PRAGMA wal_autocheckpoint=0")
db.execute("UPDATE llm_profiles SET model='committed'")
db.execute("BEGIN IMMEDIATE")
db.execute("UPDATE llm_profiles SET model='unfinished'")
print("locked", flush=True)
sys.stdin.read()
"""
        with subprocess.Popen([sys.executable, "-c", writer, db], env=env, stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE) as holder:
            try:
                assert holder.stdout.readline() == b"locked\n"
                with subprocess.Popen([*config, "set", "llm.request_timeout", "31s"], env=env) as cli:
                    try:
                        cli.wait(timeout=0.15)
                        raise AssertionError("config set exited while the write lock was held")
                    except subprocess.TimeoutExpired:
                        holder.kill()
                        holder.wait(timeout=5)
                    assert cli.wait(timeout=10) == 0
            finally:
                if holder.poll() is None:
                    holder.kill()
        for key, value in [("llm.model", "committed"), ("llm.request_timeout", "31s")]:
            assert subprocess.check_output([*config, "get", key], env=env, text=True, timeout=10).strip() == value
        conn = sqlite3.connect(db)
        try:
            assert conn.execute("PRAGMA quick_check").fetchone() == ("ok",)
            conn.execute("PRAGMA user_version=9999")
            p = subprocess.run([*config, "set", "llm.model", "bad"], env=env, capture_output=True, timeout=10)
            assert p.returncode > 0
            assert conn.execute("PRAGMA user_version").fetchone() == (9999,)
            assert conn.execute("SELECT model FROM llm_profiles").fetchone() == ("committed",)
        finally:
            conn.close()


def check(binary, mock):
    print("runtime chat, tools, approvals, queue and ACP", flush=True)
    mock.task, mock.log = "runtime", []
    url = f"https://localhost:{mock.server_port}"
    Path("config.json").write_text(json.dumps({"llm": {"routes":{"main_loop":"fixture"},
        "profiles":{"fixture":{"model":"configured","endpoint":url+"/v1","api_key":"${OPENAI_API_KEY}"}}}}))
    env = os.environ.copy()
    for key in ("MORPH_MODEL", "MORPH_API_KEY", "OPENAI_BASE_URL"):
        env.pop(key, None)
    p = subprocess.run([binary, "--config", "config.json", "--topic=notes"], env=env, input="one\ntwo\n/exit\n",
                       text=True, stdout=subprocess.PIPE, timeout=6, check=True)
    assert p.stdout == "ok\nok\n" and mock.log[-1]["model"] == "configured"
    assert [m["content"] for m in mock.log[-1]["messages"][1:]] == ["one", "ok", "two"]
    p = subprocess.run([binary, "run", "--model=cli-test", "--endpoint", url+"/v1",
                        "--api-key", "local", "--timeout=1m0.5s", "--llm-request-timeout=3s",
                        "--max-steps", "1", "--inspect-request", "--inspect-prompt", "--no-workspace", "--skills-enabled=false"],
                       env=env, input="  from stdin\nsecond line  \n", text=True, capture_output=True, timeout=6)
    assert p.returncode == 0 and p.stdout == "ok\n", p
    assert mock.log[-1]["model"] == "cli-test"
    assert mock.log[-1]["messages"][-1]["content"] == "from stdin\nsecond line"
    request = next(Path("dump").glob("request_*.md"))
    assert "from stdin" in request.read_text() and not request.stat().st_mode & 0o077
    assert "### system" in next(Path("dump").glob("prompt_*.md")).read_text()
    # The optional executable receives the original argument vector, without shell parsing.
    helper = Path("print-args").resolve()
    helper.write_text('#!/bin/sh\nprintf "%s\\n" "$@"\nexit 17\n')
    helper.chmod(0o700)
    args = ["--config=custom.yaml", "telegram", "--invalid-test-option"]
    p = subprocess.run([binary, *args], env=dict(env, MORPH_GO_BIN=str(helper)),
                       text=True, capture_output=True, timeout=5)
    assert p.returncode == 17 and p.stdout.splitlines() == args, p
    # Use a fresh state root for each file-only command. No agent.db is needed.
    admin = [binary, "--state-dir", "local-state"]
    def output(*args):
        return subprocess.check_output([*admin, *args], env=env, text=True, timeout=5)
    assert "not logged in" in output("auth", "codex", "status")
    assert "not logged in" in output("auth", "xai", "status")
    assert "Would install" in output("skills", "install", "--dry-run")
    assert not Path("local-state").exists()
    output("skills", "install", "-y")
    assert "google-maps-parse" in output("skills", "list")
    assert not Path("local-state/agent.db").exists()
    assert "--max-steps" in subprocess.check_output(
        [binary, "__complete", "run", "--max-st"], env=env, text=True, timeout=5)
    Path("test.yaml").write_text("llm:\n  model: test\nmax_steps: 1\ntimeout: 1m\n")
    assert output("--config", "test.yaml", "config", "get", "llm.model").strip() == "test"
    output("--config", "test.yaml", "config", "export", "export.json")
    assert json.loads(Path("export.json").read_text())["timeout"] == "1m"
    if os.getenv("WITH_SQLITE") != "0":
        check_recovery(binary)
        assert "compacted local-state" in output("state", "compact", "--cold-snapshot-days=0")
        assert not Path("local-state/agent.db").exists()
        for value in ("-0.1", "NaN", "1.5"):
            assert subprocess.run([*admin, "state", "compact", "--vacuum-min-free-ratio", value],
                                  env=env, capture_output=True, timeout=5).returncode != 0
        # Snapshot the file tree only. Placeholder DBs and sidecars must never be read.
        state = Path("snapshot-source")
        (state/"journal").mkdir(parents=True)
        for name in ("journal/journal.db", "usage.db", "memory.db", "agent.db", "agent.db-wal", "memory.db-shm", "usage.db-journal"):
            (state/name).write_bytes(b"placeholder")
        (state/"data").write_bytes(b"file\0data")
        (state/"link").symlink_to("data")
        dest = state/"snapshot"
        args = [binary, "--state-dir", state, "state", "snapshot", dest,
                "--skip=journal,usage", "--skip", "memory,agent"]
        subprocess.run(args, env=env, check=True, timeout=5)
        assert sorted(p.name for p in dest.iterdir()) == ["data", "journal", "link"]
        assert not list((dest/"journal").iterdir())
        assert (dest/"link").is_symlink() and (dest/"link").read_bytes() == b"file\0data"
        assert subprocess.run(args, env=env, capture_output=True, timeout=5).returncode != 0
    Path("edit.txt").write_text("one two")
    # Go persists an empty logging.level for its default info level.
    # No saved password. Login does not depend on the proxy Host or browser Origin.
    with listener(binary,"--config","config.json") as (api,_):
        port=int(api.url.split(":")[-1].split("/")[0])
        def auth(path,headers=None):
            conn=HTTPConnection("127.0.0.1",port,timeout=3)
            post=path=="login"
            conn.request("POST" if post else "GET","/api/auth/"+path,"{}" if post else None,headers or {})
            response=conn.getresponse()
            body=response.read()
            conn.close()
            return response.status,body
        assert json.loads(auth("config")[1])["password_required"] is False
        assert json.loads(auth("me")[1])["authenticated"]
        forwarded = {"Host":"example.invalid","Origin":"http://localhost:9082"}
        assert json.loads(auth("login",forwarded)[1])["access_token"]
        assert json.loads(auth("login")[1])["access_token"]
    # bcrypt.GenerateFromPassword("console-fixture", bcrypt.MinCost)
    profile={"model":"audio-test","endpoint":url+"/v1","api_key":"local","inference_provider":"openai"}
    dormant=json.loads(Path("mcp.json").read_text())["mcp"]["servers"][0]
    Path("console-test.json").write_text(json.dumps({"llm":{"model":"demo","profiles":{"audio":profile},"routes":{"speech":"audio","transcription":"audio"}},
        "skills":{"store":{"index_url":url+"/index.json"}},
        "mcp":{"servers":[dict(dormant,on_demand=True)]},
        "tools":{"bash":{"enabled":True,"injected_env_vars":[{"name":"EXPLICIT_VAR","value":"fixture-env"}]}},"logging":{"level":"","format":"text"},
        "secrets":{"allow_profiles":["fixture"]},
        "auth_profiles":{"fixture":{"credential":{"kind":"api_key","secret":"${FIXTURE_KEY}"},
            "allow":{"url_prefixes":[url+"/private"],"methods":["GET"],"deny_private_ips":False},
            "bindings":{"url_fetch":{"inject":{"location":"header","name":"Authorization","format":"bearer"}}}}},
        "console":{"password":"local-fixture","password_hash":"$2a$04$F524l32w8WX/i0hgGJm2HOO8vlkbR6OAmkc6.jVf8Y.ls4CITJ5lm"}}))
    Path("test-skills/sample").mkdir(parents=True)
    Path("test-skills/sample/SKILL.md").write_text("Example")
    Path("test-skills/sample/link").symlink_to("../../console-test.json")
    with listener(binary, "--config","console-test.json","--skills-dir","test-skills","--console-base-path=/app", "--console-session-ttl=1h", "--bash", "--dir", ".", "--fetch-origin", url, "--search-url", url+"/search") as (api, wait):
        job = api("tasks", {"task": "edit", "timeout": "5s"})
        pending = wait(job, "pending")
        approval = pending["approval_request_id"]
        unrelated = api("tasks", {"task": "other"})
        queued = api("tasks", {"task": "second", "topic_id": job["topic_id"]})
        extra = api("tasks", {"task": "cancel", "topic_id": job["topic_id"]})
        assert api("tasks/"+extra["id"]+"/stop", {})["found"]
        wait(extra, "canceled")
        assert wait(unrelated)["result"]["final"]["output"] == "ok"
        assert api("tasks/"+queued["id"])["status"] == "queued"
        assert api("approvals")["items"][0]["tool_name"] == "edit_file"
        assert api("approvals/"+approval)["tool_params"]["path"] == "edit.txt"
        assert api("approvals/"+approval+"/approve", {})["resumed"]
        api("approvals/"+approval+"/approve", {}, status=404)
        wait(job)
        wait(queued)
        page = api("tasks?limit=1&topic_id="+job["topic_id"])
        assert page["items"][0]["id"] == extra["id"] and page["has_next"]
        page = api("tasks?topic_id="+job["topic_id"]+"&cursor="+page["next_cursor"])
        assert [t["id"] for t in page["items"]] == [queued["id"], job["id"]]
        assert api("topics/"+job["topic_id"])["id"] == job["topic_id"]
        assert len(api("topics")["items"]) == 2
        assert Path("edit.txt").read_text() == "one three"
        messages = mock.log[-1]["messages"]
        assert [m["content"] for m in messages if m["role"] == "user"] == ["edit", "second"]
        observations = [m["content"] for m in messages if m["role"] == "tool"]
        assert observations[:2] == ["written", '["edit.txt"]'], observations
        assert "page" in observations[2] and "search" in observations[3] and "not allowed" in observations[4], observations
        assert json.loads(observations[3])["results"]==[{"title":"search result","url":"https://example.org"}]
        replacement = api("tasks/"+job["id"]+"/replace", {"topic_id":job["topic_id"],"task":"revised"})
        assert replacement["removed_task_ids"] == [extra["id"],queued["id"],job["id"]]
        wait(replacement)
        assert [m["content"] for m in mock.log[-1]["messages"][1:]] == ["revised"]
        api("tasks/"+queued["id"],status=404)
        assert api("tasks/"+unrelated["id"])["status"]=="done"
        denied = api("tasks", {"task": "edit"})
        approval = wait(denied, "pending")["approval_request_id"]
        api("approvals/"+approval+"/deny", {})
        wait(denied)
        assert "permission denied" in str(mock.log[-1])
        for action in ("download","auth-profile","new-skill"):
            request=api("tasks",{"task":action})
            approval=wait(request,"pending")["approval_request_id"]
            if action=="new-skill":
                assert not Path("test-skills/fresh").exists()
            api("approvals/"+approval+"/approve",{})
            wait(request)
            if action=="auth-profile":
                assert "fixture-key" not in str(mock.log[-1]) and "authorized" in str(mock.log[-1]["messages"])
        assert Path("download.bin").read_bytes()==b"a\0b"
        assert Path("test-skills/fresh/SKILL.md").read_text().endswith("hello")
        for method in ("HEAD","POST","PUT","PATCH","DELETE"):
            mock.entries = []
            request = api("tasks", {"task":"web-method "+method})
            if method != "HEAD":
                approval = wait(request, "pending")["approval_request_id"]
                assert not mock.entries and api("approvals/"+approval)["tool_params"]["method"] == method
                api("approvals/"+approval+"/approve", {})
            wait(request)
            observations = [m["content"] for m in mock.log[-1]["messages"] if m["role"] == "tool"]
            expected = "X-Test: fixture" if method == "HEAD" else method
            assert mock.entries == [method] and expected in observations[0] and "not allowed" in observations[1], (mock.entries, observations)
        remote = subprocess.run([binary, "chat", "--runtime-url", api.url, "--topic", "chat-test"],
            env=dict(env, MISTERMORPH_RUNTIME_TOKEN="local-fixture"), input="first\nnext\n/exit\n",
            text=True, capture_output=True, timeout=8)
        assert remote.returncode == 0 and remote.stdout == "ok\nok\n", remote
        assert [m["content"] for m in mock.log[-1]["messages"][1:]] == ["first", "ok", "next"]
        submitted = api.proxy("/tasks", {"task":"web","topic_id":"web-proxy","trigger":"console_chat",
                                        "workspace_dir":".","file_references":[api.attachment]})
        wait(submitted)
        assert api.proxy("/tasks?topic_id=web-proxy")["items"][0]["id"] == submitted["id"]
        for action,expected in (("$mcp_local","dynamic"),("env-test","fixture-env"),("change-setting","changed")):
            request=api("tasks",{"task":action})
            approval=wait(request,"pending")["approval_request_id"]
            api("approvals/"+approval+"/approve",{})
            wait(request)
            assert expected in str(mock.log[-1]["messages"][-1]),mock.log[-1]["messages"][-1]
        assert json.loads(Path("console-test.json").read_text())["max_steps"]==42
        assert not any(t["function"]["name"].startswith("mcp_local") for t in mock.log[-1]["tools"])
        question=api("tasks",{"task":"question-test"})
        q=wait(question,"waiting")["result"]["questions"][0]
        assert q["text"]=="Which city?" and q["status"]=="open"
        assert any(t["status"]=="waiting" for t in api("topics/activity")["topics"])
        answer="tasks/"+question["id"]+"/answer"
        api(answer,{"question_id":"wrong","option":1},409)
        assert api(answer,{"question_id":q["id"],"option":1})["answered"]
        wait(question)
        assert [m["content"] for m in mock.log[-1]["messages"] if m["role"]=="tool"]==["Porto"]
        wait(api("tasks",{"task":"owner-test"}))
        values=[json.loads(m["content"]) for m in mock.log[-1]["messages"] if m["role"]=="tool"]
        assert values[0]["key"]["path"]=="logging.level" and values[1]["workspaces"]
        assert values[2]["topics"] and values[3]["turns"]
        for name in ("workspace-test","thread-test"):
            request=api("tasks",{"topic_id":name,"task":name})
            approval=wait(request,"pending")["approval_request_id"]
            api("approvals/"+approval+"/approve",{})
            wait(request)
            if name=="workspace-test":
                assert any("demo" in m["content"] for m in mock.log[-1]["messages"] if m["role"]=="tool")
                assert api("workspace?topic_id="+name)["relative_dir"]=="."
            else:
                wait(api("tasks?topic_id=thread-child")["items"][0])
        if os.getenv("WITH_SQLITE")!="0":
            previous=api.proxy("/todo/tasks")
            jobs=[{"id":"a","enabled":True,"content":"hello","triggers":[{"id":"p","kind":"poke"}]},
                  {"id":"b","enabled":True,"content":"follow","uses":[{"job_id":"a"}]},
                  {"id":"once","enabled":True,"content":"scheduled","triggers":[{"id":"s","kind":"schedule","at":"2000-05-12 09:00","tz":"Asia/Tokyo"}]}]
            saved=api.proxy("/todo/tasks",{"tasks":jobs,"revision":previous["revision"]},"PUT")
            run=api("todo/tasks/a/run",{},202)
            api("todo/tasks/a/stop",{"run_id":"wrong"},404)
            for _ in range(150):
                history=api.proxy("/todo/runs/history?limit=10")["items"]
                if {"b","once"} <= {item["job_id"] for item in history if item["status"]=="done"}: break
                time.sleep(.03)
            else: raise AssertionError(history)
            assert any(item["run_id"]==run["run_id"] and item["status"]=="done" for item in history)
            api.proxy("/heartbeat/workflows",{"items":[{"title":"Ping","enabled":True,"instructions":"check"}]},"PUT")
            wait({"id":api("poke",{},202)["task_id"]})
            api.proxy("/heartbeat/workflows",{"items":[]},"PUT")
            api("poke/a",{},401,auth=False)
            poked=api("poke/a",{},202)
            api("todo/tasks/a/stop",{"run_id":poked["run_id"]},202)
            api.proxy("/todo/tasks",{"tasks":previous["tasks"],"revision":saved["revision"]},"PUT")
    if os.getenv("WITH_SQLITE") != "0":
        with listener(binary, "--config","config.json","--dir",".") as (api,wait):
            assert api("workspace?topic_id=web")["workspace_dir"]=="uploads"
            first_page = api("tasks?topic_id=chat-test&limit=1")
            assert first_page["has_next"] and first_page["items"][0]["task"]=="next",first_page
            first_id = first_page["items"][0]["id"]
            page = api("tasks?topic_id=chat-test&limit=1&cursor="+first_page["next_cursor"])
            assert not page["has_next"] and page["items"][0]["task"]=="first",page
            original = page["items"][0]["id"]
            change = api("tasks/"+original+"/replace",{"topic_id":"chat-test","task":"revised"})
            assert change["removed_task_ids"]==[first_id,original]
            wait(change)
            api("topics/chat-test/title",{"title":" "},status=400,method="PUT")
            api("topics/chat-test/title",{"title":"wrong method"},status=405)
            renamed=api("topics/chat-test/title",{"title":"  My   topic "},method="PUT")
            assert renamed["title"]=="My topic" and renamed["title_revision"]==1
        with listener(binary,"--config","config.json") as (api,wait):
            assert [x["task"] for x in api("tasks?topic_id=chat-test")["items"]]==["revised"]
            assert api("topics/chat-test")["title"]=="My topic"
            assert any(x["title"]=="My topic" for x in api("topics")["items"])
            live = api("tasks",{"topic_id":"chat-test","task":"latest"})
            wait(live)
            page = api("tasks?topic_id=chat-test&limit=1")
            assert page["has_next"] and page["items"][0]["id"]==live["id"]
            assert api("tasks?topic_id=chat-test&cursor="+page["next_cursor"])["items"][0]["id"]==change["id"]
            api("topics/chat-test",method="DELETE",status=204)
            api("topics/chat-test",status=404)
        with listener(binary,"--config","config.json") as (api,_):
            assert not api("tasks?topic_id=chat-test")["items"]
            assert not any(t["id"]=="chat-test" for t in api("topics")["items"])
        # Both restored servers see the same approval. SQLite must allow
        # only one of them to consume it, even after a clean restart.
        args = ("--config","config.json","--dir",".")
        Path("edit.txt").write_text("one two")
        with listener(binary,*args) as (api,wait):
            job=api("tasks",{"task":"edit","timeout":"10s"})
            approval=wait(job,"pending")["approval_request_id"]
            assert Path("edit.txt").read_text()=="one two"
        with listener(binary,*args) as (api,wait):
            assert api("approvals/"+approval)["task_id"]==job["id"]
            with listener(binary,*args,secondary=True) as (other,other_wait):
                from concurrent.futures import ThreadPoolExecutor
                assert other("approvals/"+approval)["task_id"]==job["id"]
                with ThreadPoolExecutor(max_workers=2) as pool:
                    decisions=[pool.submit(call,"approvals/"+approval+"/approve",{},None) for call in (api,other)]
                    statuses=[decision.result() for decision in decisions]
                assert sorted(statuses)==[200,404],statuses
                (wait,other_wait)[statuses.index(200)](job)
                assert not api("approvals")["items"] and not other("approvals")["items"]
                assert Path("edit.txt").read_text()=="one three"
        with listener(binary,*args) as (api,_):
            assert not api("approvals")["items"]
            api("approvals/"+approval+"/approve",{},status=404)
    Path("acp.json").write_text(json.dumps({"command": sys.executable, "args": [str(Path(__file__).resolve())]}))
    with listener(binary, "--acp", "acp.json", "--concurrency", "2") as (api, wait):
        first = api("tasks", {"task": "wait"})
        for _ in range(200):
            if Path("waiting").exists():
                break
            time.sleep(.01)
        assert Path("waiting").exists()
        second = api("tasks", {"task": "A"})
        assert wait(second)["result"]["final"]["output"] == "1A"
        more = api("tasks", {"task": "B", "topic_id": second["topic_id"]})
        assert wait(more)["result"]["final"]["output"] == "2B"
        api("tasks/"+first["id"]+"/stop", {})
        wait(first, "canceled")
        assert Path("cancelled").read_text() == "session"


if __name__ == "__main__":
    peer()


def soak(binary, mock, seconds):
    """Exercise queue eviction and worker shutdown against the loopback fixture."""
    mock.task, mock.reference, mock.log = "runtime", False, []
    with listener(binary, "--model", "demo", "--log-level", "error") as (api, wait):
        proc = Path("/proc", str(api.pid))
        start = time.monotonic()
        completed = 0
        samples = []
        while time.monotonic() < start + seconds:
            batch = [api("tasks", {"task": "soak"}) for _ in range(8)]
            for job in batch:
                wait(job)
            completed += len(batch)
            mock.log.clear()
            if completed % 256 == 0:
                rss = int((proc/"statm").read_text().split()[1])*os.sysconf("SC_PAGE_SIZE")//1024
                sample = (completed, len(list((proc/"fd").iterdir())), rss)
                samples.append(sample)
                print("tasks=%d fd=%d rss_kib=%d" % sample, flush=True)
        if len(samples)>2:
            assert samples[-1][1] <= samples[1][1]+2, samples
        print(f"completed {completed} tasks in {time.monotonic()-start:.1f}s", flush=True)
