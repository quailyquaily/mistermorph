"""Opt-in live check. Uses synthetic data only, with no shell or MCP."""
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile

binary = Path(sys.argv[1]).resolve()
model = os.environ["MORPH_MODEL"]
provider = os.getenv("MORPH_PROVIDER", "openai")
if not os.getenv("MORPH_API_KEY") and not (provider in ("openai", "openai_resp") and os.getenv("OPENAI_API_KEY")):
    raise SystemExit("Set MORPH_API_KEY for the selected provider")

with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    for d in ("persona", "work", "skills/check-label"):
        (root / d).mkdir(parents=True)
    name = "Iris" + secrets.token_hex(3)
    code = secrets.token_hex(4)
    (root / "persona/identity.yaml").write_text(f"name: {name}\n")
    (root / "persona/soul.md").write_text("Give short, precise answers.\n")
    (root / "skills/check-label/SKILL.md").write_text(
        "---\nname: check-label\ndescription: Create the verification label.\n---\n"
        f"Write exactly {code} to label.txt using write_file. "
        "Reply with your persona name only, without punctuation.\n")
    result = subprocess.run(
        [binary, "run", "--model", model, "--provider", provider, "--dir", "work",
         "--persona-dir", "persona", "--skills-dir", "skills", "--steps", "5",
         "--timeout-ms", "120000", "Read $check-label using read_file. Follow its file and reply instructions."],
        cwd=root, capture_output=True, text=True, timeout=125)
    if result.returncode:
        raise SystemExit(result.stderr.strip() or f"CLI exit {result.returncode}")
    label = root / "work/label.txt"
    if not label.is_file() or label.read_text().strip() != code:
        raise SystemExit("Skill-specific file content did not match")
    if result.stdout.strip() != name:
        raise SystemExit("File verified, but the reply did not match the persona")
    print(f"{provider} {model}: skill read, label write and persona verified")
