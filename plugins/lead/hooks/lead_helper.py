#!/usr/bin/env python3
"""The Lead plugin's helper for what needs a program: git, the objectives' test commands, gh.

Run by hooks/lead.sh. It shares the Lead page's state.json with the plugin's JavaScript modules
(lib/lead.js): every change is read-change-write with an atomic rename, and what takes long (a
test command, gh) runs between two such changes, never inside one.

Nothing here answers a worker, confirms a plan or changes the budget.
"""

import datetime
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time

DATA = os.environ.get("MORPH_PLUGIN_DATA") or os.environ.get("CLAUDE_PLUGIN_DATA") or ""
STATE = os.path.join(DATA, "state.json")
CODERS = ["claude", "codex", "agy", "grok", "copilot", "muse"]
SKIP_DIRS = {"node_modules", "vendor", "dist", "build", "target", "__pycache__", "venv"}
CHURN_DAYS = 30
MAX_AREAS = 12
TAIL_LINES = 50
CI_LOG_LINES = 150
CI_FRESH_SECONDS = 24 * 3600
CI_HOOK_GAP_MS = 60 * 1000
CI_WATCH_SECONDS = 40 * 60
CI_HANDOVER_SECONDS = 5.0
STATE_LIMIT = 1024 * 1024
LANG_EXT = {
    "npm test": (".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs"),
    "pytest": (".py",),
    "cargo test": (".rs",),
}


def now_ms():
    return int(time.time() * 1000)


def fail(message):
    sys.stderr.write("lead: " + message + "\n")
    sys.exit(1)


def config(key, default=""):
    return os.environ.get("MORPH_PLUGIN_CONFIG_" + key.upper(), default)


def config_bool(key, default):
    value = config(key, "").strip().lower()
    if value in ("true", "1"):
        return True
    if value in ("false", "0"):
        return False
    return default


def config_num(key, default):
    try:
        return float(config(key, ""))
    except ValueError:
        return default


# --- the state -------------------------------------------------------------------------------


def read_state():
    try:
        with open(STATE, "r", encoding="utf-8") as f:
            state = json.load(f)
    except FileNotFoundError:
        state = {}
    except ValueError as err:
        fail("state.json does not read: %s" % err)
    if not isinstance(state, dict):
        state = {}
    state.setdefault("version", 1)
    state.setdefault("seq", 0)
    for key, empty in (("leads", {}), ("ops", {}), ("requests", {}), ("replies", {}), ("service", {})):
        if not isinstance(state.get(key), dict):
            state[key] = dict(empty)
    for key in ("order", "pending_settlements", "needs_you"):
        if not isinstance(state.get(key), list):
            state[key] = []
    return state


def write_state(state):
    raw = json.dumps(state, ensure_ascii=False, separators=(",", ":"))
    if len(raw.encode("utf-8")) > STATE_LIMIT:
        fail("state.json would exceed 1 MB")
    os.makedirs(DATA, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix=".state-", suffix=".tmp", dir=DATA)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(raw)
        os.replace(tmp, STATE)
    except BaseException:
        try:
            os.unlink(tmp)
        except OSError:
            pass
        raise


def update(change):
    """One change: read, change, write. `change` gets the state and returns what the caller wants.

    Nothing locks state.json, and a writer that read before this write and writes after it would
    undo it. So the write leaves a mark in `revs` (as lib/lead.js `mutate` does) and is looked at
    again a moment later: when the mark is gone, the change is made again on what is there now.
    """
    result = None
    for _ in range(4):
        state = read_state()
        result = change(state)
        mark = os.urandom(4).hex()
        revs = state.get("revs") if isinstance(state.get("revs"), list) else []
        state["revs"] = (revs + [mark])[-16:]
        write_state(state)
        time.sleep(0.15)
        if mark in (read_state().get("revs") or []):
            break
    return result


def live_ops(state):
    return [state["ops"][i] for i in state["order"] if i in state["ops"] and state["ops"][i].get("phase") != "ended"]


def find_op(state, op_id, workspace):
    if op_id:
        op = state["ops"].get(op_id)
        return op if op and op.get("phase") != "ended" else None
    ops = live_ops(state)
    if workspace:
        here = [op for op in ops if op.get("workspace_dir") == workspace]
        if here:
            return here[-1]
    return ops[-1] if ops and not workspace else None


def new_op(state, workspace):
    state["seq"] = int(state.get("seq") or 0) + 1
    op_id = "op%d" % state["seq"]
    op = {
        "id": op_id,
        "title": os.path.basename(workspace.rstrip("/")) or "Operation %d" % state["seq"],
        "workspace_dir": workspace,
        "lead_uuid": "",
        "lead_key": "",
        "phase": "briefing",
        "orders": {
            "budget_usd": max(0.0, config_num("budget_usd", 20.0)),
            "worktrees": True,
            "no_push_main": True,
            "confirm_brief": config_bool("confirm_brief", True),
            "fix_ci": config_bool("fix_ci", True),
            "formation": "pincer",
        },
        "plan_confirmed": False,
        "proposal": None,
        "objectives": [],
        "debrief": None,
        "children": [],
        "notes": [],
        "spend_usd": 0,
        "lead_cost_usd": 0,
        "paused": False,
        "budget_decision": None,
        "created_at": now_ms(),
    }
    state["ops"][op_id] = op
    state["order"].append(op_id)
    return op


def child_of(op, ref):
    text = str(ref or "").strip()
    if re.match(r"^#?\d+$", text):
        n = int(text.lstrip("#"))
        return next((c for c in op.get("children", []) if c.get("n") == n), None)
    return next((c for c in op.get("children", []) if text and c.get("session_id") == text), None)


def safe_dir(base, rel):
    """A folder of an objective: relative, without `..`, and still inside `base` once resolved."""
    rel = (rel or ".").replace("\\", "/").strip() or "."
    if rel.startswith("/") or rel.startswith("~") or re.match(r"^[A-Za-z]:", rel) or ".." in rel.split("/"):
        return None
    full = os.path.realpath(os.path.join(base, rel))
    root = os.path.realpath(base)
    if full != root and not full.startswith(root + os.sep):
        return None
    return full


def run(args, cwd, timeout=30):
    try:
        done = subprocess.run(args, cwd=cwd, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)
        return done.returncode, done.stdout.decode("utf-8", "replace"), done.stderr.decode("utf-8", "replace")
    except (OSError, subprocess.TimeoutExpired) as err:
        return -1, "", str(err)


# --- scaffold: areas, test commands, churn ----------------------------------------------------


def list_files(workspace):
    code, out, _ = run(["git", "ls-files", "-z"], workspace)
    tracked = [p for p in out.split("\0") if p] if code == 0 else []
    if tracked:
        return tracked, True
    # No repository here (or an enclosing one that tracks nothing of this folder).
    files = []
    for root, dirs, names in os.walk(workspace):
        dirs[:] = [d for d in dirs if not d.startswith(".") and d not in SKIP_DIRS]
        depth = os.path.relpath(root, workspace).count(os.sep)
        if depth >= 3:
            dirs[:] = []
        for name in names:
            files.append(os.path.relpath(os.path.join(root, name), workspace).replace(os.sep, "/"))
        if len(files) > 20000:
            break
    return files, False


def area_of(path):
    head = path.split("/", 1)[0] if "/" in path else "."
    return head


def test_command(workspace, rel):
    """The test command of a folder that is a package of its own, by its marker file."""
    base = os.path.join(workspace, rel)
    if os.path.isfile(os.path.join(base, "go.mod")):
        return "go test ./..."
    package = os.path.join(base, "package.json")
    if os.path.isfile(package):
        try:
            with open(package, "r", encoding="utf-8") as f:
                scripts = (json.load(f) or {}).get("scripts") or {}
        except (OSError, ValueError):
            scripts = {}
        if isinstance(scripts, dict) and scripts.get("test"):
            return "npm test"
    if os.path.isfile(os.path.join(base, "Cargo.toml")):
        return "cargo test"
    for marker in ("pyproject.toml", "pytest.ini", "setup.py", "tox.ini"):
        if os.path.isfile(os.path.join(base, marker)):
            return "pytest"
    return ""


def churn(workspace):
    """Per area: the files changed in the last 30 days, and which areas changed together."""
    code, out, _ = run(["git", "log", "--since=%d days ago" % CHURN_DAYS, "--name-only", "--format=%x01%H"], workspace, timeout=60)
    if code != 0:
        return None
    files, touches, commits, together = {}, {}, {}, {}
    total = 0
    for block in out.split("\x01")[1:]:
        lines = [line for line in block.split("\n")[1:] if line.strip()]
        if not lines:
            continue
        total += 1
        areas = set()
        for path in lines:
            area = area_of(path)
            areas.add(area)
            files.setdefault(area, {})
            files[area][path] = files[area].get(path, 0) + 1
            touches[area] = touches.get(area, 0) + 1
        for area in areas:
            commits[area] = commits.get(area, 0) + 1
            for other in areas:
                if other != area:
                    together.setdefault(area, {})
                    together[area][other] = together[area].get(other, 0) + 1
    return {"files": files, "touches": touches, "commits": commits, "together": together, "total": total}


def pairing(backends):
    """The same rule as lib/lead.js pickBackend, for the page: a reviewer on another backend."""
    engineer = {"coder": config("engineer_coder").strip(), "model_profile": ""}

    def ident(b):
        return "coder:" + b["coder"] if b["coder"] else ("profile:" + b["model_profile"] if b["model_profile"] else "engine")

    candidates = []
    if config("reviewer_coder").strip():
        candidates.append({"coder": config("reviewer_coder").strip(), "model_profile": ""})
    if config("reviewer_model_profile").strip():
        candidates.append({"coder": "", "model_profile": config("reviewer_model_profile").strip()})
    candidates += [{"coder": c, "model_profile": ""} for c in CODERS if c in backends]
    candidates.append({"coder": "", "model_profile": ""})
    for cand in candidates:
        if ident(cand) != ident(engineer):
            return {"engineer": engineer, "reviewer": cand, "heterogeneous": True}
    return {"engineer": engineer, "reviewer": dict(engineer), "heterogeneous": False}


def scaffold(payload):
    args = payload.get("args") or {}
    workspace = ((payload.get("workspace") or {}).get("dir") or args.get("workspace_dir") or "").strip()
    if not workspace or not os.path.isdir(workspace):
        fail("no workspace to scan: open the Lead page beside a conversation that has a workspace")
    workspace = os.path.abspath(workspace)
    files, tracked = list_files(workspace)
    by_area = {}
    for path in files:
        area = area_of(path)
        if area != "." and (area.startswith(".") or area in SKIP_DIRS):
            continue
        by_area.setdefault(area, []).append(path)
    history = churn(workspace) if tracked else None
    root_cmd = test_command(workspace, ".")
    root_go = os.path.isfile(os.path.join(workspace, "go.mod"))
    notes = []
    if history is None:
        notes.append("Not a Git repository (or git is missing): areas are listed without churn.")

    areas = []
    for name, paths in by_area.items():
        objective = None
        if name == ".":
            if root_cmd:
                objective = {"cmd": root_cmd, "dir": "."}
        else:
            own = test_command(workspace, name)
            if own:
                objective = {"cmd": own, "dir": name}
            elif root_go and any(p.endswith(".go") for p in paths):
                objective = {"cmd": "go test ./%s/..." % name, "dir": "."}
            elif root_cmd in LANG_EXT and any(p.endswith(LANG_EXT[root_cmd]) for p in paths):
                objective = {"cmd": root_cmd, "dir": "."}
        if objective and safe_dir(workspace, objective["dir"]) is None:
            objective = None
        changed = (history or {}).get("files", {}).get(name, {})
        shared = (history or {}).get("together", {}).get(name, {})
        overlaps = sorted([other for other, count in shared.items() if count >= 2 and other in by_area])
        areas.append({
            "name": "(root files)" if name == "." else name,
            "brief": "",
            "objective": objective,
            "files": len(paths),
            "churn_files": len(changed),
            "churn_changes": (history or {}).get("touches", {}).get(name, 0),
            "churn_commits": (history or {}).get("commits", {}).get(name, 0),
            "hot_files": [p for p, _ in sorted(changed.items(), key=lambda kv: (-kv[1], kv[0]))[:5]],
            "overlaps": ["(root files)" if o == "." else o for o in overlaps],
            "conflict_risk": bool(overlaps),
            "formation": "relay" if overlaps else "pincer",
        })
    # The areas that moved most come first; an area that neither moved nor has a test is noise.
    areas.sort(key=lambda a: (-a["churn_files"], -a["churn_changes"], a["name"]))
    useful = [a for a in areas if a["churn_files"] > 0 or (a["objective"] and a["name"] != "(root files)")]
    areas = (useful or areas)[:MAX_AREAS]
    if not areas:
        fail("nothing to plan in %s: no file found" % workspace)
    moved = [a for a in areas if a["churn_files"] > 0]
    risky = [a for a in moved if a["conflict_risk"]]
    formation = "relay" if len(moved) >= 2 and len(risky) * 2 > len(moved) else "pincer"
    backends = [c for c in CODERS if shutil.which(c)]
    proposal = {
        "source": "scan",
        "areas": areas,
        "formation": formation,
        "backends": backends,
        "pairing": pairing(backends),
        "window_days": CHURN_DAYS,
        "commits": (history or {}).get("total", 0),
        "notes": notes,
        "at": now_ms(),
    }

    def change(state):
        op = find_op(state, str(args.get("op") or ""), workspace) or new_op(state, workspace)
        op["proposal"] = proposal
        op["plan_confirmed"] = False
        op["objectives_confirmed"] = False
        op["phase"] = "briefing"
        return op["id"]

    update(change)


# --- debrief: the objectives' exit codes decide ------------------------------------------------


def objectives_of(op):
    found = [o for o in op.get("objectives") or [] if isinstance(o, dict) and o.get("cmd")]
    if not found:
        for area in (op.get("proposal") or {}).get("areas") or []:
            o = area.get("objective") if isinstance(area, dict) else None
            if o and o.get("cmd") and not any(x["cmd"] == o["cmd"] and x.get("dir") == o.get("dir") for x in found):
                found.append({"cmd": o["cmd"], "dir": o.get("dir") or "."})
    return found


def run_objective(base, objective, timeout):
    cmd = str(objective.get("cmd") or "")
    rel = str(objective.get("dir") or ".")
    result = {"cmd": cmd, "dir": rel, "ok": False, "exit": -1, "tail": ""}
    where = safe_dir(base, rel)
    if where is None:
        result["tail"] = "rejected: the directory must be relative and stay inside the workspace (no `..`)"
        return result
    if not os.path.isdir(where):
        result["tail"] = "rejected: no such directory in the workspace"
        return result
    started = time.time()
    try:
        proc = subprocess.Popen(["bash", "-c", cmd], cwd=where, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True)
    except OSError as err:
        result["tail"] = "could not start: %s" % err
        return result
    try:
        out, _ = proc.communicate(timeout=timeout)
        result["exit"] = proc.returncode
    except subprocess.TimeoutExpired:
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except OSError:
            pass
        out, _ = proc.communicate()
        out += ("\n[timed out after %d s]" % timeout).encode()
        result["exit"] = 124
    text = out.decode("utf-8", "replace")
    result["tail"] = "\n".join(text.rstrip().split("\n")[-TAIL_LINES:])[-4000:]
    result["ok"] = result["exit"] == 0
    result["seconds"] = round(time.time() - started, 1)
    return result


def debrief_run(op_id, target):
    state = read_state()
    op = state["ops"].get(op_id)
    if not op:
        return
    base = op.get("workspace_dir") or ""
    if target:
        child = child_of(op, target)
        base = (child or {}).get("workspace_dir") or ""
    timeout = int(config_num("objective_timeout_s", 600))
    results = []
    if not base or not os.path.isdir(base):
        results.append({"cmd": "", "dir": ".", "ok": False, "exit": -1, "tail": "rejected: no workspace folder to run in"})
    else:
        for objective in objectives_of(op):
            results.append(run_objective(base, objective, timeout))
    ok = bool(results) and all(r["ok"] for r in results)

    def change(fresh):
        cur = fresh["ops"].get(op_id)
        if not cur:
            return
        cur["debrief"] = {"at": now_ms(), "ok": ok, "target": int(target or 0), "workspace_dir": base, "results": results, "running": False}
        if target:
            child = child_of(cur, target)
            if child is not None:
                child["debrief"] = {"at": cur["debrief"]["at"], "ok": ok}
        elif cur.get("phase") != "ended":
            cur["phase"] = "won" if ok else "debrief_failed"

    update(change)


def debrief(payload, wait):
    args = payload.get("args") or {}
    workspace = ((payload.get("workspace") or {}).get("dir") or "").strip()
    found = {}

    def change(state):
        op = find_op(state, str(args.get("op") or ""), workspace) or find_op(state, "", "")
        if not op:
            fail("there is no operation to debrief")
        if not objectives_of(op):
            fail("the operation has no objective: scan the project or have the Lead propose a plan with test commands")
        target = args.get("child")
        if target in (None, "") and op.get("debrief_requested"):
            target = op.get("debrief_target") or 0
        child = child_of(op, target) if target not in (None, "", 0) else None
        if target not in (None, "", 0) and child is None:
            fail("no worker %s in the operation" % target)
        n = child["n"] if child else 0
        op["debrief"] = dict(op.get("debrief") or {}, running=True, started_at=now_ms(), target=n)
        op.pop("debrief_requested", None)
        op.pop("debrief_target", None)
        found["op"], found["n"] = op["id"], n

    update(change)
    if wait:
        debrief_run(found["op"], found["n"])
        return
    # A test suite outlives the action that starts it: it runs on its own and writes its result.
    log = open(os.path.join(DATA, "debrief.log"), "ab")
    subprocess.Popen(
        [sys.executable, os.path.abspath(__file__), "debrief-run", found["op"], str(found["n"])],
        stdin=subprocess.DEVNULL, stdout=log, stderr=log, start_new_session=True, cwd=DATA,
    )


# --- CI: gh pr checks, read only ---------------------------------------------------------------


def head_sha(workspace):
    if not workspace or not os.path.isdir(workspace):
        return ""
    code, out, _ = run(["git", "rev-parse", "HEAD"], workspace, timeout=10)
    return out.strip() if code == 0 else ""


def parse_time(text):
    try:
        return datetime.datetime.strptime(str(text)[:19], "%Y-%m-%dT%H:%M:%S").replace(tzinfo=datetime.timezone.utc).timestamp()
    except ValueError:
        return 0.0


def read_checks(workspace, sha, sent_key=""):
    """What `gh pr checks` says of the pull request of the branch checked out in `workspace`."""
    if not shutil.which("gh"):
        return {"status": "no_gh", "failure": None}
    code, out, err = run(["gh", "pr", "checks", "--json", "name,state,bucket,completedAt,link,workflow"], workspace, timeout=40)
    try:
        checks = json.loads(out) if out.strip() else None
    except ValueError:
        checks = None
    if not isinstance(checks, list):
        low = err.lower()
        if "no pull requests found" in low or "no open pull requests" in low or "no remotes" in low or "no git remotes" in low:
            return {"status": "no_pr", "failure": None}
        if "no checks reported" in low:
            return {"status": "none", "failure": None}
        return {"status": "error", "failure": None, "error": (err.strip() or "gh pr checks failed")[-300:]}
    if not checks:
        return {"status": "none", "failure": None}
    bad_states = ("FAILURE", "ERROR", "TIMED_OUT", "STARTUP_FAILURE", "ACTION_REQUIRED")
    failed = [c for c in checks if str(c.get("bucket") or "").lower() == "fail" or str(c.get("state") or "").upper() in bad_states]
    # Right after a push the pull request still shows the checks of the commit before it: a
    # check that ended before this commit was made says nothing about it.
    code, out, _ = run(["git", "log", "-1", "--format=%ct"], workspace, timeout=10)
    committed = float(out.strip()) if code == 0 and out.strip().isdigit() else 0.0
    current = [c for c in failed if parse_time(c.get("completedAt")) > committed]
    if failed and not current:
        return {"status": "pending", "failure": None}
    fresh = [c for c in current if time.time() - parse_time(c.get("completedAt")) < CI_FRESH_SECONDS]
    if not fresh:
        if current:
            return {"status": "stale_failure", "failure": None}
        pending = any(str(c.get("bucket") or "").lower() == "pending" for c in checks)
        # The same holds for checks that passed: when every one of them ended before this commit
        # was made, they are the commit before's and this one's are still to come.
        ended = [parse_time(c.get("completedAt")) for c in checks]
        before = bool(ended) and all(0 < t <= committed for t in ended)
        return {"status": "pending" if pending or before else "passed", "failure": None}
    summary = "\n".join(
        "FAILED %s%s: %s %s" % (c.get("name") or "?", " (%s)" % c["workflow"] if c.get("workflow") else "", c.get("state") or "", c.get("link") or "")
        for c in fresh[:20]
    )
    runs = []
    for c in fresh:
        m = re.search(r"/actions/runs/(\d+)", str(c.get("link") or ""))
        if m and m.group(1) not in runs:
            runs.append(m.group(1))
    newest = max(str(c.get("completedAt") or "") for c in fresh)
    key = "%s|%s" % (sha, newest)
    log = ""
    # A failure the worker was already sent needs no log again.
    for run_id in ([] if key == sent_key else runs[:2]):
        rc, text, _ = run(["gh", "run", "view", run_id, "--log-failed"], workspace, timeout=40)
        if rc == 0 and text.strip():
            log += text.rstrip() + "\n"
    tail = "\n".join(log.rstrip().split("\n")[-CI_LOG_LINES:])[-9000:] if log.strip() else "(no failed-step log could be read; see the links above)"
    if key == sent_key:
        tail = ""
    return {
        "status": "failed",
        "failure": {"key": key, "sha": sha, "summary": summary[:1500], "log_tail": tail, "at": now_ms()},
    }


def check_child(op_id, n, with_checks):
    state = read_state()
    op = state["ops"].get(op_id) or {}
    child = child_of(op, n)
    if not child:
        return
    workspace = child.get("workspace_dir") or ""
    sha = head_sha(workspace)
    sent_key = str((child.get("ci") or {}).get("sent_key") or "")
    seen = read_checks(workspace, sha, sent_key) if with_checks and os.path.isdir(workspace) else None

    def change(fresh):
        cur = child_of(fresh["ops"].get(op_id) or {}, n)
        if cur is None:
            return
        ci = cur.get("ci") if isinstance(cur.get("ci"), dict) else {}
        cur["ci"] = ci
        ci["head_sha"] = sha
        ci["head_at"] = now_ms()
        if seen is not None:
            ci["checked_at"] = now_ms()
            ci["checked_sha"] = sha
            ci.pop("check_requested", None)
            ci["failure"] = seen["failure"]
            ci["error"] = seen.get("error", "")
            ci["checks"] = seen["status"]
            if not ci.get("escalated") and not (ci.get("awaiting") and seen["status"] in ("failed", "pending")):
                ci["status"] = seen["status"]

    update(change)


def check_ci(payload):
    args = payload.get("args") or {}
    workspace = ((payload.get("workspace") or {}).get("dir") or "").strip()
    state = read_state()
    op = find_op(state, str(args.get("op") or ""), workspace) or find_op(state, "", "")
    if not op:
        fail("there is no operation")
    if args.get("child") not in (None, ""):
        child = child_of(op, args.get("child"))
        if not child:
            fail("no worker %s in the operation" % args.get("child"))
        targets = [child]
    else:
        targets = [c for c in op.get("children", []) if c.get("session_id")]
    for child in targets:
        check_child(op["id"], child["n"], True)


def pid_alive(pid):
    try:
        os.kill(pid, 0)
        return True
    except (OSError, ValueError):
        return False


def read_pid(path):
    try:
        with open(path, "r", encoding="utf-8") as f:
            return int(f.read().strip() or "0")
    except (OSError, ValueError):
        return 0


def take_watch(lock):
    """Makes this process the one watcher of a worker; False when another stays.

    A watcher that is about to leave is waited for a moment, so that the turn that ended just
    then is not left without one; a watcher that stays sees `ci.watch_wanted` and looks again.
    """
    end = time.time() + CI_HANDOVER_SECONDS
    while True:
        try:
            fd = os.open(lock, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        except FileExistsError:
            holder = read_pid(lock)
            try:
                age = time.time() - os.stat(lock).st_mtime
            except OSError:
                continue  # it left this moment
            # A mark without a living process: its watcher died (or never wrote its number).
            if (holder and not pid_alive(holder)) or (not holder and age > 10):
                try:
                    if read_pid(lock) == holder:
                        os.unlink(lock)
                except OSError:
                    pass
                continue
            if time.time() >= end:
                return False
            time.sleep(0.2)
            continue
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(str(os.getpid()))
        return True


def watch_ci(op_id, n):
    """Follows one worker's pull request checks until they have an outcome for its commit.

    Checks take minutes and nothing calls the plugin when they end, so after a worker's turn one
    watcher per worker looks again every `LEAD_CI_POLL_S` seconds (45), for forty minutes at most.

    The watcher goes by what `gh` and `git` say, never by the worker's recorded state: that is
    written by the service's next round and is still the turn before's when the turn has just
    ended. A worker that works on is followed all the same (its new commit is read with every
    look), and a turn that ends while the watcher looks asks for one more look (`watch_wanted`).
    Right after a push the checks of the new commit may not be listed yet: "no checks" counts as
    an outcome only after `LEAD_CI_SETTLE_S` seconds (300).
    """
    lock = os.path.join(DATA, "ci-watch-%s-%s.pid" % (op_id, n))
    if not take_watch(lock):
        return
    try:
        poll = max(0.2, float(os.environ.get("LEAD_CI_POLL_S") or 45))
        settle = max(0.0, float(os.environ.get("LEAD_CI_SETTLE_S") or 300))
        started = time.time()
        deadline = started + CI_WATCH_SECONDS
        while time.time() < deadline:
            state = read_state()
            op = state["ops"].get(op_id) or {}
            child = child_of(op, n)
            ci = (child or {}).get("ci") or {}
            if not child or op.get("phase") == "ended" or not (op.get("orders") or {}).get("fix_ci") or ci.get("escalated"):
                return
            began = now_ms()
            check_child(op_id, n, True)
            ci = (child_of(read_state()["ops"].get(op_id) or {}, n) or {}).get("ci") or {}
            seen = ci.get("checks")
            wanted = int(ci.get("watch_wanted") or 0)
            if wanted >= began:
                pass  # a turn ended during this look: look once more
            elif seen == "pending":
                pass
            elif seen == "none" and time.time() - max(started, wanted / 1000.0) < settle:
                pass
            else:
                return
            time.sleep(poll)
    finally:
        try:
            if read_pid(lock) == os.getpid():
                os.unlink(lock)
        except OSError:
            pass


def start_watch(op_id, n):
    def change(fresh):
        cur = child_of(fresh["ops"].get(op_id) or {}, n)
        if cur is not None:
            ci = cur.get("ci") if isinstance(cur.get("ci"), dict) else {}
            cur["ci"] = ci
            ci["watch_wanted"] = now_ms()

    update(change)
    log = open(os.path.join(DATA, "ci-watch.log"), "ab")
    subprocess.Popen(
        [sys.executable, os.path.abspath(__file__), "watch-ci", op_id, str(n)],
        stdin=subprocess.DEVNULL, stdout=log, stderr=log, start_new_session=True, cwd=DATA,
    )


def checks_due(ci, sha):
    """Whether a worker's turn end reads its pull request's checks.

    At most once a minute for the same commit. A commit the checks were not read for is always
    read: after a failure was sent, the fix is a new commit, and waiting out the minute would
    leave its checks to nobody.
    """
    if ci.get("check_requested"):
        return True
    if sha and sha != str(ci.get("checked_sha") or ""):
        return True
    return now_ms() - int(ci.get("checked_at") or 0) > CI_HOOK_GAP_MS


def turn_end():
    """After any turn of a conversation of an operation. Never fails the hook."""
    sid = os.environ.get("MISTERMORPH_SESSION_ID", "")
    state = read_state()
    for op in live_ops(state):
        fix_ci = bool((op.get("orders") or {}).get("fix_ci"))
        for child in op.get("children", []):
            if child.get("session_id") != sid:
                continue
            ci = child.get("ci") or {}
            due = fix_ci and checks_due(ci, head_sha(child.get("workspace_dir") or ""))
            # The commit it stopped at is always noted.
            check_child(op["id"], child["n"], due)
            if fix_ci and shutil.which("gh"):
                now = (child_of(read_state()["ops"].get(op["id"]) or {}, child["n"]) or {}).get("ci") or {}
                # Checks without an outcome for this commit are followed until they have one.
                if not now.get("escalated") and now.get("checks") in ("pending", "none"):
                    start_watch(op["id"], child["n"])
        if op.get("lead_key") == sid:
            for child in op.get("children", []):
                if (child.get("ci") or {}).get("check_requested"):
                    check_child(op["id"], child["n"], True)
            if op.get("debrief_requested") and op.get("objectives_confirmed"):
                debrief({"args": {"op": op["id"]}}, False)


def main():
    command = sys.argv[1] if len(sys.argv) > 1 else ""
    if not DATA:
        fail("MORPH_PLUGIN_DATA is not set")
    if command == "debrief-run":
        debrief_run(sys.argv[2], int(sys.argv[3]))
        return
    if command == "watch-ci":
        watch_ci(sys.argv[2], int(sys.argv[3]))
        return
    if command == "turn-end":
        try:
            turn_end()
        except SystemExit:
            pass
        except Exception as err:  # the hook never breaks a turn
            sys.stderr.write("lead: turn-end: %s\n" % err)
        return
    try:
        raw = sys.stdin.read()
        payload = json.loads(raw) if raw.strip() else {}
    except ValueError:
        payload = {}
    if not isinstance(payload, dict):
        payload = {}
    if command == "scaffold":
        scaffold(payload)
    elif command == "debrief":
        debrief(payload, "--wait" in sys.argv[2:])
    elif command == "check-ci":
        check_ci(payload)
    else:
        fail("usage: lead.sh scaffold | debrief [--wait] | check-ci | turn-end")


if __name__ == "__main__":
    main()
