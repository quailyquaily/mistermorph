"""MCP test server for stdio and Streamable HTTP."""
import json
import os
import sys
import time
from http.server import BaseHTTPRequestHandler
from pathlib import Path


def handle(req):
    method = req["method"]
    params = req.get("params", {})
    if method == "initialize":
        assert params["clientInfo"]["name"] == "morph"
        result = {"capabilities": {"tools": {}}, "protocolVersion": "2025-06-18",
                  "serverInfo": {"name": "fixture", "version": "1"}}
    elif method == "notifications/initialized":
        return None
    elif method == "tools/list":
        schema = {"type": "object", "properties": {"value": {"type": "string"}}}
        if params.get("cursor") == "page2":
            result = {"tools": [{"name": "echo", "inputSchema": schema, "description": "Echo input"}]}
        else:
            result = {"tools": [{"name": "hidden", "inputSchema": schema}], "nextCursor": "page2"}
    else:
        assert method == "tools/call" and params["name"] == "echo"
        value = params["arguments"]["value"]
        with open("calls", "a") as f:
            print(value, file=f)
        if value == "disconnect":
            sys.exit(0)
        if value == "hang":
            time.sleep(20)
        result = {"content": [{"type": "text", "text": value}, {"type": "text", "text": "end"}],
                  "isError": value == "failed"}
        if value == "structured":
            result["structuredContent"] = {"value": 42}
    return {"jsonrpc": "2.0", "id": req["id"], "result": result}


class HTTP(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_DELETE(self):
        assert self.headers["Mcp-Session-Id"] == "session1"
        self.server.closed = True
        self.send_response(204)
        self.end_headers()

    def do_POST(self):
        assert self.headers["Authorization"] == "Bearer local"
        req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if req["method"] != "initialize":
            assert self.headers["Mcp-Session-Id"] == "session1"
            assert self.headers["MCP-Protocol-Version"] == "2025-06-18"
        resp = handle(req)
        self.send_response(200 if resp else 202)
        if req["method"] == "initialize":
            self.send_header("Mcp-Session-Id", "session1")
        sse = req["method"] == "tools/call"
        self.send_header("Content-Type", "text/event-stream" if sse else "application/json")
        self.end_headers()
        if resp:
            body = json.dumps(resp).encode()
            if sse:
                body = b': keepalive\n\ndata: {"jsonrpc":"2.0","method":"notifications/message"}\n\ndata: ' + body + b"\n\n"
            self.wfile.write(body)


def configure(port):
    os.environ["MCP_FIXTURE"] = "local"
    config = {"mcp": {"servers": [
        {"name": "local", "command": sys.executable, "args": [str(Path(__file__).resolve())],
         "env": {"FIXTURE": "1"}, "allowed_tools": ["echo"]},
        {"name": "remote", "type": "http", "url": f"http://127.0.0.1:{port}/mcp",
         "headers": {"Authorization": "Bearer $" + "{MCP_FIXTURE}"}, "allowed_tools": ["echo"]},
        {"name": "skip", "enable": False}, {"name": "unused", "on_demand": True}
    ]}}
    Path("mcp.json").write_text(json.dumps(config))


if __name__ == "__main__":
    assert os.environ["FIXTURE"] == "1" and "OPENAI_API_KEY" not in os.environ
    for line in sys.stdin:
        request = json.loads(line)
        if request["method"] == "initialize":
            print('{"jsonrpc":"2.0","id":"probe","method":"ping"}', flush=True)
            assert json.loads(sys.stdin.readline())["result"] == {}
        response = handle(request)
        if response:
            print(json.dumps(response), flush=True)
