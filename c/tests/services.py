"""Check service dispatch before preflight, without connecting to a channel or a database."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(sys.argv[1]).resolve()
with tempfile.TemporaryDirectory() as tmp:
    env = dict(os.environ, HOME=tmp, MISTER_MORPH_FILE_STATE_DIR=tmp)
    for command in ("telegram", "bluesky", "lark", "line", "mixin", "slack", "wechat login",
                    "wechat logout", "whatsapp"):
        args = [*command.split(), "--invalid-test-option"]
        def invoke(name):
            return subprocess.run([root/name, *args], cwd=tmp, env=env, capture_output=True, timeout=5)
        actual, expected = invoke("morph"), invoke("morph-services")
        assert actual.returncode == expected.returncode != 0, command
        assert (actual.stdout, actual.stderr) == (expected.stdout, expected.stderr), command
    assert not list(Path(tmp).iterdir())
    print("Service argument and exit code checks passed")
