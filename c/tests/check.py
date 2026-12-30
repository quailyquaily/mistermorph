"""Loopback-only HTTPS fixtures for the C CLI, embedding API and Go reference."""
import base64
import json
import os
import re
import resource
from pathlib import Path
import ssl
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

sys.path.insert(0, str(Path(sys.argv[1]).resolve() / "m0"))
sys.dont_write_bytecode = True
from check import certificates
import mcp_fixture
import runtime
import tui

out = Path(sys.argv[2]).resolve()
reference = Path(sys.argv[3]).resolve() if len(sys.argv) > 3 else None


def replies(task, turn):
    if task=="question-test" and not turn:
        return [("ask_user",{"question":"Which city?","options":[{"label":"Tokyo"},{"label":"Porto"}]})]
    if task=="workspace-test" and not turn:
        return [("workspace_use",{"path":"uploads"}),("read_file",{"path":"demo.html"})]
    if task=="thread-test" and not turn:
        return [("work_thread",{"topic_id":"thread-child","task":"child run"})]
    if task=="owner-test" and not turn:
        return [("config_get",{"path":"logging.level"}),("workspace_list",{}),("topic_search",{"query":"chat-test"}),("topic_read",{"topic_id":"chat-test"})]
    if task in ("use $LABEL.", "restore $label") and turn == 0:
        return [("read_file", {"path":p}) for p in (
            "file_state_dir/skills/group/pack/SKILL.md", "file_state_dir/skills/unused/SKILL.md",
            "README", "file_state_dir/skills/group/pack/../SKILL.md")]
    if task == "$mcp_local" and turn == 0:
        return [("mcp_local__echo", {"value":"stdio"}), ("mcp_remote__echo", {"value":"http"})]
    if task == "mcp" and turn == 0:
        return [("mcp_local__echo", {"value": "hello"}), ("mcp_remote__echo", {"value": "structured"}),
                ("mcp_local__echo", {"value": "failed"}), ("mcp_local__echo", {"value": "disconnect"}),
                ("mcp_local__echo", {"value": "again"})]
    if task == "mcp-cancel" and turn == 0:
        return [("mcp_local__echo", {"value": "denied"}), ("mcp_local__echo", {"value": "hang"})]
    if task=="script-limit" and turn==0:
        return [("codemode",{"code":"for (;;) {}"}),("codemode",{"code":"return 42"})]
    if task == "planner" and turn == 0:
        return [("plan_create", {"task":"Read", "max_steps":1})]
    if task == "native-agents" and turn == 0:
        return [("spawn", {"task":"child","tools":["read_file"],"model_profile":"other"}),
                ("powershell", {"cmd":"hello world"}), ("coder", {"coder":"codex","task":"check file"})]
    if task == "$image_generate" and turn == 0:
        return [("image_generate", {"prompt":"sample","output_path":"sample.png"}),
                ("image_edit", {"prompt":"sample","output_path":"edit.png","use_active_image":True})]
    if task == "native" and turn == 0:
        return [("codemode", {"code":'text(await tools.read_file({path:"README"})); return JSON.parse(await tools.list_model_profiles()).profiles[0].model'}),
                ("codemode", {"code":'await tools.write_file({path:"denied",content:"x"})'}),
                ("write_file", {"path":"summary","content":"one\n"}),
                ("write_file", {"path":"summary","content":"two","mode":"append"}),
                ("read_file", {"path":"summary","start_line":2,"end_line":2})]
    if task == "job-tools" and turn == 0:
        return [("contacts_list",{}),("job_manage",{"action":"add_recurring","content":"test","cron":"0 9 * * *","bash_env":[{"name":"TOKEN","value":"private-value"}]}),
                ("job_list",{"action":"delete"})]
    if task == "logging" and turn == 0:
        return [("read_file", {"path":"README","nested":[{"API_KEY":"forbidden","other":"forbidden","value":"中文输入"}]})]
    if task in ("files", "multi", "compact", "overflow", "bad-summary"):
        if turn == 0:
            return [("read_file", {"path": "README"})]
        if turn == 1 and task != "multi":
            return [("write_file", {"path": "summary", "content": "sample"})]
    if task == "compact-repeat" and turn in (0, 1, 3):
        return [("tool_search", {"query":"plan"})] * (3 if turn == 3 else 1)
    if task == "repeat" and turn < 5:
        return [("probe", {"value":"same"})]
    if task == "child-approval" and turn == 1:
        return [("tool_search", {"query": "tool"})]
    if turn == 0:
        if task == "plan":
            return [("plan_create", {"steps":["Read"]}), ("plan_create", {"steps":["Write"]}),
                    ("tool_search", {"query":"plan"})]
        if task == "duplicate-id":
            return [("probe", {})] * 2
        if task == "mixed":
            return [("probe",v) for v in ["invalid", {"value":"denied"}, {"value":"good"}]]
        if task in ("checkpoint", "tool-steer"):
            return [("probe", {"value":"sensitive"})]
        if task in ("approval", "reject", "parallel", "cancel", "truncated"):
            values = ["slow", "fast"] if task == "parallel" else ["first", "before", "last", "first", "first", "first"]
            return [("probe", {"value": v}) for v in values]
        if task in ("shell", "stop-shell", "timeout-shell"):
            cmd = "printf hello; exit 7" if task == "shell" else "sleep 15 & echo $! > pid; wait"
            return [("bash", {"command": cmd})]
        if task == "links":
            return [("write_file", {"path": p, "content": "bad"}) for p in ("link","../outside","sub/link")]
        if task in ("worker","child-approval"):
            return [("spawn", {"task": "child"})]
        if task == "steer":
            return "initial"
    return json.dumps({"type":"final","output":"ok"})


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path=="/index.json":
            payload={"repo":"owner/repo","skills":[{"name":"fixture","id":"fixture","path":"skills/fixture","commit":"a"*40,"files":{"SKILL.md":"b"*64}}]}
            self.send_response(200)
            data=json.dumps(payload).encode()
            self.send_header("Content-Length",str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return
        if self.path in ("/file","/private","/SKILL.md") or self.path.startswith("/search?"):
            if self.path=="/private":
                assert self.headers["Authorization"]=="Bearer fixture-key"
            data={"/file":b"a\0b","/private":b"authorized","/SKILL.md":b"---\nname: fresh\ndescription: sample\n---\nhello"}.get(
                self.path,b'<a class="result__a" href="/l/?uddg=https%3A%2F%2Fexample.org">search <b>result</b></a>')
            self.send_response(200)
            self.send_header("Content-Length",str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return
        if self.path == "/v1/models":
            data = b'{"data":[{"id":"test-list-model"}]}'
            self.send_response(200)
            self.send_header("Content-Length",str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return
        assert self.path in ("/page","/search?q=a+b","/search?q=a%20b"), self.path
        self.send_response(200)
        self.send_header("Content-Length",str(len(self.path)))
        self.end_headers()
        self.wfile.write(self.path.encode())

    def entry(self):
        assert self.path == "/entry"
        if self.command in ("POST","PUT","PATCH"):
            assert self.headers["Content-Type"] == "application/json"
            assert self.headers["If-Match"] == "fixture"
            assert json.loads(self.rfile.read(int(self.headers["Content-Length"]))) == {"value":42}
        self.server.entries.append(self.command)
        self.send_response(200)
        self.send_header("Content-Length",str(len(self.command)))
        self.send_header("X-Test","fixture")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(self.command.encode())

    do_HEAD = do_PATCH = do_PUT = do_DELETE = entry

    def do_POST(self):
        if self.path.startswith("/v1/audio/"):
            body=self.rfile.read(int(self.headers["Content-Length"]))
            if self.path.endswith("speech"):
                assert json.loads(body)["input"]=="hello"
                payload=b"a\0b"
            else:
                assert b"a\0b" in body
                payload=b'{"text":"hello","language":"en"}'
            self.send_response(200)
            self.send_header("Content-Length",str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)
            return
        if self.path.startswith("/v1/images/"):
            body=json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            assert body["model"]=="test-image" and self.headers["Authorization"]=="Bearer fixture"
            fixture=base64.b64encode(b"\x89PNG\r\n\x1a\nfixture").decode()
            if self.path.endswith("edits"):
                assert body["images"][0]["image_url"]=="data:image/png;base64,"+fixture
            payload=json.dumps({"data":[{"b64_json":fixture}]}).encode()
            self.send_response(200)
            self.send_header("Content-Length",str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)
            return
        if self.path == "/entry":
            return self.entry()
        assert self.headers.get("Connection","").lower() == "close" or self.server.reference
        req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        task = self.server.task
        log = self.server.log
        turn = len(log)
        log.append(req)
        msg = req["messages"][-1]["content"]
        if task == "isolation":
            time.sleep(.25 if msg == "second" else .45)
        if task == "overflow" and turn == 2:
            self.send_error(413)
            return
        if task == "bad-summary" and not req.get("stream"):
            self.send_error(503)
            return
        if turn == 0 and task == "heal":
            body = json.dumps({"error":{"message":"unsupported temperature"}}).encode()
            self.send_response(400)
            self.send_header("Content-Length",str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        if turn == 0 and task in ("retry", "fallback"):
            self.send_error(429 if task == "retry" else 503)
            return
        answer = replies(task, turn)
        if task=="runtime" and msg in ("question-test","owner-test","workspace-test","thread-test"): answer=replies(msg,0)
        if task=="runtime" and msg=="$mcp_local":answer=[("mcp_local__echo",{"value":"dynamic"})]
        if task=="runtime" and msg=="env-test":answer=[("bash",{"cmd":"printf $EXPLICIT_VAR","run_in_subtask":True})]
        if task=="runtime" and msg=="change-setting":answer=[("config_set",{"path":"max_steps","value":"42"})]
        if task=="job-tools" and turn==1:
            job=json.loads(msg)["tasks"][0]["id"]
            answer=[("job_manage",{"id":job,"action":"update","cron":"0 10 * * *"}),
                    ("job_manage",{"id":job,"action":"get"}),("job_manage",{"id":job,"action":"delete"}),("job_list",{})]
        if task == "runtime" and msg.startswith("web-method "):
            url = f"https://localhost:{self.server.server_port}/entry"
            params = {"url":url,"method":msg.split()[1]}
            if params["method"] in ("POST","PUT","PATCH"):
                params.update(body={"value":42},headers={"If-Match":"fixture"})
            answer = [("url_fetch",params),("url_fetch",{"url":url,"headers":{"Host":"example.invalid"}})]
        if task == "runtime" and msg in ("download","auth-profile","new-skill"):
            site=f"https://localhost:{self.server.server_port}"
            answer={"download":[("url_fetch",{"url":site+"/file","download_path":"download.bin"})],
                    "auth-profile":[("url_fetch",{"url":site+"/private","auth_profile":"fixture"})],
                    "new-skill":[("skill_install_preview",{"link":site+"/SKILL.md"})]}[msg]
        if task=="runtime" and req["messages"][-1]["role"]=="tool" and '"preview_id"' in msg:
            preview=json.loads(msg)["preview"]
            answer=[("skill_install",{"preview_id":preview["preview_id"],"name":preview["name"],"source":preview["source"]["url"]})]
        if task == "runtime" and msg == "edit":
            url = f"https://localhost:{self.server.server_port}"
            answer = [("edit_file", {"path":"edit.txt","old_text":"two","new_text":"three"}),
                      ("search_files", {"query":"edit.txt"}), ("url_fetch", {"url":url+"/page"}),
                      ("web_search", {"q":"a b","max_results":1}), ("url_fetch", {"url":url+"@example.invalid/"})]
        self.send_response(200)
        if not req.get("stream"):
            self.send_header("Content-Type", "application/json")
            text=json.dumps({"plan":{"steps":[{"step":"Read"},{"step":"Write"}]}}) if task=="planner" else "summary marker"
            body = json.dumps({"choices":[{"index":0,"message":{
                "role":"assistant","content":text},"finish_reason":"stop"}]}).encode()
            self.send_header("Content-Length",str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self.send_header("Content-Type","text/event-stream")
        self.end_headers()

        def frame(delta, finish=None):
            chunk = {"id":"fixture","model":"demo","object":"chat.completion.chunk",
                     "choices":[{"index":0,"delta":delta,"finish_reason":finish}]}
            return b"data: " + json.dumps(chunk).encode() + b"\n\n"

        frames = frame({"role":"assistant"})
        if task == "live-chat" and turn == 0:
            self.wfile.write(frames + frame({"content":'{"type":"final","thought":"private-field","output":"partial'}))
            self.wfile.flush()
            self.server.resume.wait(4)
            frames = frame({"content":' answer"}'}) + frame({}, "stop")
        elif isinstance(answer, str):
            frames += frame({"content": answer}) + frame({}, "stop")
        else:
            for i, (name, args) in enumerate(answer):
                arg = json.dumps(args)
                call_id = "duplicate" if task == "duplicate-id" else f"id{turn}_{i}"
                frames += frame({"tool_calls":[{"type":"function","index":i,"id":call_id,
                    "function":{"name":name,"arguments":arg[:4]}}]})
                frames += frame({"tool_calls":[{"index":i,"function":{"arguments":arg[4:]}}]})
            if task == "truncated":
                self.wfile.write(frames)
                return
            frames += frame({}, "tool_calls")
        if task in ("parts","live-chat"):
            frames += b'data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"prompt_tokens_details":{"cached_tokens":3}}}\n\n'
        try:
            self.wfile.write(frames + b"data: [DONE]\n\n")
        except OSError:
            pass


def run(server, app, task, extra=()):
    print(app.name,task,flush=True)
    server.task = task
    server.reference = app == reference
    server.log = []
    Path("summary").unlink(missing_ok=True)
    workspace = [] if "--skills-dir" in extra else ["--workspace","."]
    cmd = [app,task] if app.name == "host" else [app,"run",*workspace,*extra,task]
    if task in ("stop-shell","timeout-shell"):
        Path("pid").unlink(missing_ok=True)

    env = os.environ.copy()
    if task in ("direct","multi","files"):
        env["MORPH_TIMING"] = "1"
    if app != reference:
        env.update(HTTPS_PROXY="http://127.0.0.1:1",NO_PROXY="")
    if task=="native-agents":
        env["PATH"]=str(Path("fake-bin").resolve())+":"+env["PATH"]
    before = resource.getrusage(resource.RUSAGE_CHILDREN)
    start = time.monotonic()
    child = subprocess.run(["/usr/bin/time","-o","rss","-f","%M",*cmd],
                           env=env, capture_output=True, timeout=10)
    stdout, stderr = child.stdout, child.stderr
    elapsed = time.monotonic()-start
    after = resource.getrusage(resource.RUSAGE_CHILDREN)
    cpu = after.ru_utime + after.ru_stime - before.ru_utime - before.ru_stime
    assert bool(child.returncode) == (task == "cancel" and app.name == "reference"), (
        child.returncode, stdout, stderr[:2000], len(server.log))
    if app.name != "host" and task != "cancel":
        assert stdout.strip() == b"ok", stdout
    log = server.log
    messages = log[-1]["messages"]
    obs = [m["content"] for m in messages if m["role"] == "tool"]
    if task=="script-limit":
        assert json.loads(obs[0])["status"]=="timed_out" and json.loads(obs[1])["output"]==["42"],obs
    if task == "planner":
        assert json.loads(obs[0])["plan"]["steps"] == [{"step":"Read","status":"in_progress"}], obs
    if task == "native-agents":
        assert log[1]["model"]=="secondary" and [t["function"]["name"] for t in log[1]["tools"]]==["read_file"]
        assert json.loads(obs[0])["output"]=="ok" and "hello world" in obs[1]
        assert "check file" in json.loads(obs[2])["output"],obs
    if task == "$image_generate":
        assert json.loads(obs[1])["image"]["mime_type"]=="image/png" and Path("edit.png").read_bytes()==Path("sample.png").read_bytes()
    if task == "native":
        assert json.loads(obs[0])["output"] == ["sample","demo"], obs
        assert json.loads(obs[1])["status"] == "failed" and not Path("denied").exists()
        assert json.loads(obs[3])["mode"] == "append" and Path("summary").read_text()=="one\ntwo"
        assert "2\ttwo" in obs[4] and "one" not in obs[4], obs
    if task == "job-tools":
        assert json.loads(obs[0])["contacts"] == [] and "private-value" not in str(obs), obs
        assert json.loads(obs[4])["task"]["triggers"][0]["cron"]=="0 10 * * *"
        assert json.loads(obs[6])["count"]==0 and b"private-value" not in stderr
        job=json.loads(obs[1])["task"]
        assert job["bash_env_names"] == ["TOKEN"] and json.loads(obs[2])["tasks"][0]["id"]==job["id"]
    if task == "logging":
        records = [json.loads(line) for line in stderr.splitlines()]
        params = next(r["params"] for r in records if r["msg"] == "tool_call")
        assert params["nested"][0]["value"] == "中文"
        assert b"forbidden" not in stderr and all("source" in r for r in records)
        assert records[-1]["msg"] == "final"
        log_file = next(Path("test-state/logs").glob("mistermorph-*.jsonl"))
        assert b"forbidden" not in log_file.read_bytes() and not (log_file.stat().st_mode & 0o077)
    if task in ("direct","multi","files"):
        assert len(log) == {"direct":1,"multi":2,"files":3}[task], len(log)
        if task != "direct":
            assert "sample" in obs[0], obs
            assert [m["tool_call_id"] for m in messages if m["role"] == "tool"] == [
                f"id{i}_0" for i in range(len(log)-1)]
        first = re.search(rb"first_ms=([0-9.]+)", stderr)
        assert first, stderr
        rss = Path("rss").read_text().strip()
        print(f"  {float(first[1]):.2f} ms first {elapsed*1000:.2f} ms wall "
              f"{cpu*1000:.2f} ms CPU {rss} KiB")
    if task in ("files","compact"):
        assert Path("summary").read_text() == "sample"
    if task in ("compact","overflow"):
        assert "summary marker" in str(messages)
    if task in ("use $LABEL.", "restore $label"):
        prompt = messages[0]["content"]
        assert "[identity.yaml]\nname: Iris" in prompt and "[soul.md]\nSpeak softly" in prompt
        assert "available label" in prompt and "auth_profiles: first, second" in prompt, prompt
        assert "unused" not in prompt and "private body" not in prompt
        assert "private body" in obs[0] and all("unavailable" in x for x in obs[1:]), obs
        assert "write_file" not in [t["function"]["name"] for t in log[0]["tools"]]
    if task == "explicit":
        prompt = messages[0]["content"]
        assert "unused/SKILL.md" in prompt and "group/pack" not in prompt
    if task == "all":
        prompt = messages[0]["content"]
        assert "group/pack/SKILL.md" in prompt and "unused/SKILL.md" in prompt
    if task == "$mcp_local":
        assert obs == ["stdio", "http"], obs
    if task == "mcp":
        tools = [t["function"] for t in log[0]["tools"] if t["function"]["name"].startswith("mcp_")]
        assert [t["name"] for t in tools] == ["mcp_local__echo", "mcp_remote__echo"], tools
        assert tools[0]["parameters"]["properties"]["value"]["type"] == "string"
        assert obs[:3] == ["hello\nend", '{"value":42}', "MCP error: failed\nend"], obs
        assert "outcome unknown" in obs[3] and obs[4] == "again\nend", obs
        assert Path("calls").read_text().splitlines() == ["hello","structured","failed","disconnect","again"]
    if task == "mcp-cancel":
        assert Path("calls").read_text().splitlines() == ["hang"] and elapsed < 2
    if task == "shell":
        assert "hello\nexit=7" in obs[0]
    if task in ("stop-shell","timeout-shell"):
        assert elapsed < 2
        stat = Path("/proc") / Path("pid").read_text().strip() / "stat"
        assert not stat.exists() or stat.read_text().split()[2] == "Z"
    if task == "links":
        assert len(obs) == 3 and all("invalid" in v for v in obs)
        assert Path("README").read_text() == "sample"
    if task in ("approval","reject"):
        assert "first" in obs[0] and "last" in obs[2]
        assert "first" in obs[4] and "first" in obs[5]
        assert ("updated" if task == "approval" else "denied") in obs[1]
    if task == "steer":
        assert len(log) == 2 and messages[-1]["content"] == "another turn"
    if task == "parallel":
        assert "slow" in obs[0] and "fast" in obs[1]
    if task in ("worker","child-approval"):
        assert len(log) == 3 and obs == (["ok"] if task=="worker" else ["child task incomplete"])
        assert "spawn" not in [t["function"]["name"] for t in log[1]["tools"]]
    if task == "plan":
        assert obs[:2] == ["plan saved","plan saved"]
        assert any(t["name"]=="plan_create" and t["already_visible"] for t in json.loads(obs[2])["tools"])
    if task == "mixed":
        assert "invalid" in obs[0] and "denied" in obs[1] and "good" in obs[2]
    if task == "compact-repeat":
        assert obs == ["repeat limit"] * 3, obs
    if task == "repeat":
        assert len(obs) == 5 and obs[-1] == "repeat limit"
    if task == "checkpoint":
        assert len(log) == 3 and log[1] == log[2] and obs == ["[redacted]"]
    if task == "tool-steer":
        assert messages[-1]["content"] == "from tool" and obs == ["[redacted]"]
    if task == "heal":
        assert len(log) == 2 and "temperature" in log[0] and "temperature" not in log[1]
    if task == "store":
        assert [m["content"] for m in messages[1:]] == ["earlier","ok","later"]
    if task == "parts":
        assert log[0]["prompt_cache_key"] == "fixture-session"
        assert [m["content"][0]["text"] for m in messages[-3:]] == ["first","second","cached"]
        assert "prompt_cache_breakpoint" in messages[-1]["content"][0]
    if task in ("retry","fallback"):
        assert len(log) == 2
        if task == "fallback":
            assert log[-1]["model"] == "second"


with tempfile.TemporaryDirectory() as tmp:
    os.chdir(tmp)
    for key in list(os.environ):
        if key.startswith(("MISTER_MORPH_LLM_", "MISTER_MORPH_SERVER_", "MISTER_MORPH_CONSOLE_")) or key in ("MORPH_GO_BIN", "MISTER_MORPH_CONNECT_CODE"):
            os.environ.pop(key)
    os.environ["MISTER_MORPH_FILE_STATE_DIR"]=str(Path("test-state").resolve())
    certificates()
    Path("README").write_text("sample")
    Path("link").symlink_to("README")
    Path("sub").symlink_to(".")
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain("valid.pem","server.key")
    with ThreadingHTTPServer(("127.0.0.1",0),Handler) as server:
        server.socket = ctx.wrap_socket(server.socket,server_side=True)
        threading.Thread(target=server.serve_forever,daemon=True).start()
        os.environ.pop("MORPH_BASE_URL", None)
        os.environ.pop("MORPH_PROVIDER", None)
        os.environ.update(OPENAI_BASE_URL=f"https://localhost:{server.server_port}/v1",
                          SSL_CERT_FILE=str(Path("ca.pem").resolve()),OPENAI_API_KEY="local",
                          MORPH_API_KEY="local",MORPH_MODEL="demo",NO_PROXY="localhost,127.0.0.1")
        if os.getenv("MORPH_SOAK_SECONDS"):
            runtime.soak(out/"morph", server, int(os.environ["MORPH_SOAK_SECONDS"]))
            sys.exit(0)
        for app in [out/"morph"] + ([reference] if reference else []):
            for task in ("direct","multi","files"):
                run(server,app,task)
        if reference:
            run(server,reference,"cancel")
            sdk = reference.with_name("mcp-server")
            with subprocess.Popen([sdk,"http"], stdin=subprocess.PIPE, stdout=subprocess.PIPE) as peer:
                url = peer.stdout.readline().decode().strip()
                cfg = {"servers":[{"name":"local","command":str(sdk),"on_demand":True},
                                  {"name":"remote","type":"http","url":url}]}
                Path("go.json").write_text(json.dumps(cfg))
                run(server,out/"morph","$mcp_local",["--mcp","go.json"])
        run(server,out/"morph","logging",["--log-level","debug","--log-format=json","--log-add-source",
            "--log-redact-key=other","--log-max-string-value-chars=2"])
        Path("persona").mkdir()
        Path("persona/identity.yaml").write_text("name: Iris\n")
        Path("persona/soul.md").write_text("Speak softly\n")
        Path("skills/group/pack").mkdir(parents=True)
        Path("skills/unused").mkdir()
        Path("skills/unused/SKILL.md").write_text("unselected")
        Path("skills/group/pack/SKILL.md").write_text(
            "---\nname: label\ndescription: >-\n  available\n  label\nauth_profiles:\n  - first\n  - second\n---\nprivate body")
        run(server,out/"morph","use $LABEL.",["--skills-dir","skills","--persona-dir","persona"])
        Path("other/group/pack").mkdir(parents=True)
        Path("other/group/pack/SKILL.md").write_text("shadowed")
        for i in range(40):
            folder = Path("other", f"alias{i}")
            folder.mkdir()
            (folder/"SKILL.md").write_text("---\nname: label\n---\nshadowed")
        run(server,out/"host","restore $label")
        run(server,out/"morph","explicit",["--skills-dir","skills","--skill","unused"])
        run(server,out/"morph","all",["--skills-dir","skills"])
        run(server,out/"morph","compact",["--context","50"])
        run(server,out/"morph","compact-repeat",["--context","50"])
        run(server,out/"morph","overflow")
        run(server,out/"morph","native")
        run(server,out/"morph","planner")
        Path("limits.json").write_text(json.dumps({"tools":{"codemode":{"timeout":"50ms"}}}))
        run(server,out/"morph","script-limit",["--config","limits.json"])
        Path("fake-bin").mkdir()
        for name in ("codex","pwsh"):
            fake=Path("fake-bin")/name
            fake.write_text('#!/bin/sh\nfor arg do echo "$arg"; done\n')
            fake.chmod(0o700)
        profile={"model":"secondary","endpoint":os.environ["OPENAI_BASE_URL"],"api_key":"fixture","inference_provider":"openai"}
        Path("native.json").write_text(json.dumps({"llm":{"profiles":{"other":profile,"painter":dict(profile,model="test-image")},"routes":{"image":"painter"}},"tools":{"powershell":{"enabled":True},"coder":{"enabled":True}}}))
        run(server,out/"morph","native-agents",["--config","native.json","--workers"])
        run(server,out/"morph","$image_generate",["--config","native.json"])
        if not out.name.endswith("-lite"):
            run(server,out/"morph","job-tools",["--state-dir","job-state"])
        run(server,out/"morph","shell",["--bash"])
        for task in ("retry","links","plan"):
            run(server,out/"morph",task)
        for task in ("approval","reject","steer","fallback","worker","parallel",
                     "cancel","stop-shell","timeout-shell","isolation","parts","heal","checkpoint",
                     "child-approval","tool-steer","mixed","repeat","store","duplicate-id","bad-summary","truncated"):
            run(server,out/"host",task)
        for url in ("http://127.0.0.1:1/v1", "https://[::1]:1/v1"):
            check = subprocess.run([out/"morph","run","--endpoint",url,"test"],
                                   capture_output=True,timeout=3)
            assert check.returncode and b"model error 1 " in check.stderr
        with ThreadingHTTPServer(("127.0.0.1", 0), mcp_fixture.HTTP) as mcp:
            threading.Thread(target=mcp.serve_forever,daemon=True).start()
            mcp_fixture.configure(mcp.server_port)
            run(server,out/"morph","mcp",["--mcp","mcp.json"])
            assert mcp.closed
            Path("calls").unlink()
            local = json.loads(Path("mcp.json").read_text())["mcp"]["servers"][0]
            Path("broken.json").write_text(json.dumps({"servers":[local, local]}))
            run(server,out/"host","mcp-cancel")
            mcp.shutdown()
        runtime.check(out/"morph",server)
        tui.check(out/"morph")
        server.resume=threading.Event()
        Path("live-chat.json").write_text(json.dumps({"llm":{"model":"demo","context_window_tokens":100000}}))
        tui.live_chat(out/"morph",server)
        with runtime.listener(out/"morph","--config","live-chat.json") as (api,_):
            tui.live_chat(out/"morph",server,api.url)
        server.shutdown()
