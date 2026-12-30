import base64
import json
from pathlib import Path

page = Path("console.html").read_text()
qr = Path("../web/console-nsh/lib/vendor/qrcode.js").read_bytes()
page = page.replace("QR_MODULE", base64.b64encode(qr).decode())
page = page.replace("/* CONSOLE_UI */", Path("console_ui.js").read_text())
for name, content in (("page",page), ("worker",Path("console_sw.js").read_text()),
                      ("manifest",Path("console.webmanifest").read_text()), ("icon",Path("console.svg").read_text())):
    print(f"static const char console_{name}[] = {json.dumps(content)};")
