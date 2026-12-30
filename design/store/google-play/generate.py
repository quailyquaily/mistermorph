#!/usr/bin/env python3
"""Generate Google Play Store graphics for Morph in the Aojashin colourway:
  - play-icon-512.png           (512 x 512, 24-bit RGB PNG, full-bleed square, < 1 MB)
  - feature-graphic-1024x500.png (1024 x 500, 24-bit RGB PNG, no alpha)

Uses the exact optical-camouflage geometry from design/brand/generator/ and renders via headless
Chrome with the Console's own IBM Plex Sans / Mono fonts embedded as data URIs.
"""
import base64
import math
import os
import subprocess
import sys
import tempfile
from PIL import Image

sys.dont_write_bytecode = True
HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", "..", ".."))
GEN = os.path.join(ROOT, "design", "brand", "generator")
sys.path.insert(0, GEN)

import marks  # noqa: E402
import platforms  # noqa: E402
from base import f, sq  # noqa: E402
from cyber import PALETTES, curve_pts  # noqa: E402
from meisai import pinch  # noqa: E402
from sizes import pathd  # noqa: E402

FONTS_DIR = os.path.join(ROOT, "web", "console-nsh", "assets", "fonts")


def font_data_uri(filename: str) -> str:
    raw = open(os.path.join(FONTS_DIR, filename), "rb").read()
    return "data:font/woff2;base64," + base64.b64encode(raw).decode("ascii")


def find_chrome() -> str:
    for name in ("google-chrome", "chromium", "chromium-browser"):
        for directory in os.environ.get("PATH", "").split(os.pathsep):
            candidate = os.path.join(directory, name)
            if os.path.isfile(candidate) and os.access(candidate, os.X_OK):
                return candidate
    raise RuntimeError("No headless Chrome/Chromium binary found in PATH")


def render_html_to_rgb_png(chrome: str, html: str, width: int, height: int, out_path: str) -> None:
    with tempfile.TemporaryDirectory() as tmp:
        html_path = os.path.join(tmp, "scene.html")
        raw_png = os.path.join(tmp, "raw.png")
        with open(html_path, "w", encoding="utf-8") as fh:
            fh.write(html)
        subprocess.run(
            [
                chrome,
                "--headless=new",
                "--disable-gpu",
                "--no-sandbox",
                "--hide-scrollbars",
                "--force-device-scale-factor=1",
                f"--window-size={width},{height}",
                f"--screenshot={raw_png}",
                f"file://{html_path}",
            ],
            check=True,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        img = Image.open(raw_png).convert("RGB")
        if img.size != (width, height):
            img = img.crop((0, 0, width, height))
        os.makedirs(os.path.dirname(out_path), exist_ok=True)
        img.save(out_path, format="PNG", optimize=True)


def build_play_icon_html() -> str:
    svg = platforms.placed(512, 512, square=True).replace("<svg ", '<svg style="display:block" ', 1)
    return f"<!doctype html><html><body style='margin:0;padding:0;overflow:hidden;background:#F1F4F8'>{svg}</body></html>"


def build_feature_graphic_svg() -> str:
    """1024 x 500 Aojashin optical-camouflage field:
    Right side holds the invisible ghost disc (cx=760, cy=250, r=182) bending the horizontal
    blueprint ladder; left side clears an architectural quiet zone (ma) for the lockup and tagline.
    """
    pal = PALETTES["aojashin"]
    bg = pal["bg"]          # #F1F4F8
    field_col = pal["field"]  # #B8C9E2
    ghost_col = pal["line"]   # #2463AE
    w, h = 1024, 500
    cx, cy, r = 758.0, 250.0, 184.0
    step = 15.0
    sw = 3.6
    pitch, run = 10.0, 5.2
    margin_x = 28.0
    disp = pinch(0.52, 1.3)

    # Quiet zone on the left for lockup & headline: rows fade/stop cleanly outside the text block
    # while top & bottom bands run full width so the blueprint frame holds the whole 1024x500 sheet.
    quiet_left, quiet_right = 64.0, 540.0
    quiet_top, quiet_bottom = 96.0, 424.0

    ys = [cy]
    k = 0
    while True:
        k += 1
        if cy - k * step < 26.0:
            break
        ys += [cy - k * step, cy + k * step]

    field_rects = []
    ghost_paths = []
    for y in sorted(ys):
        dy = abs(y - cy)
        half = math.sqrt(r * r - dy * dy) if dy < r else 0.0
        a, b = margin_x, w - margin_x
        if half == 0:
            raw_segs = [(a, b)]
        else:
            raw_segs = [(a, cx - half - sw * 0.9), (cx + half + sw * 0.9, b)]

        # Subtract the left typographic quiet box so text sits on clean paper (ma).
        segs = []
        for s0, e0 in raw_segs:
            if quiet_top <= y <= quiet_bottom:
                if s0 < quiet_left:
                    segs.append((s0, min(e0, quiet_left)))
                if e0 > quiet_right:
                    segs.append((max(s0, quiet_right), e0))
            else:
                segs.append((s0, e0))

        for s0, e0 in segs:
            if e0 - s0 <= sw:
                continue
            j = math.floor((s0 - cx) / pitch - 0.5) - 1
            while True:
                xc = cx + (j + 0.5) * pitch
                if xc - run / 2 > e0:
                    break
                if xc - run / 2 >= s0 - 1e-6 and xc + run / 2 <= e0 + 1e-6:
                    field_rects.append(sq(xc - run / 2, y - sw / 2, run, sw, field_col))
                j += 1

        if half > 0:
            xa, xb = max(a, cx - half), min(b, cx + half)
            pts = curve_pts(y, xa, xb, disp, (cx, cy, r), dx=2.5)
            ghost_paths.append(
                f'<path d="{pathd(pts)}" fill="none" stroke="{ghost_col}" '
                f'stroke-width="{f(sw)}" stroke-linecap="round"></path>'
            )

    # Small 5-line Aojashin mark for the lockup (56 x 56 px -> wordmark ~15 px per DESIGN.md 3.75x rule)
    mark_inner = marks.five(ghost_col)
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" style="display:block">'
        f'<rect width="{w}" height="{h}" fill="{bg}"></rect>'
        f'{"".join(field_rects)}'
        f'<g>{"".join(ghost_paths)}</g>'
        f'<g transform="translate(84 126) scale(0.52)">{mark_inner}</g>'
        f'</svg>'
    )


def build_feature_graphic_html() -> str:
    plex_sans_400 = font_data_uri("ibm-plex-sans-latin-400-normal.woff2")
    plex_sans_600 = font_data_uri("ibm-plex-sans-latin-600-normal.woff2")
    plex_mono_400 = font_data_uri("ibm-plex-mono-latin-400-normal.woff2")
    plex_mono_500 = font_data_uri("ibm-plex-mono-latin-500-normal.woff2")
    bg_svg = build_feature_graphic_svg()
    return f"""<!doctype html>
<html>
<head>
<meta charset="utf-8">
<style>
  @font-face {{ font-family: 'PlexSans'; font-weight: 400; src: url('{plex_sans_400}') format('woff2'); }}
  @font-face {{ font-family: 'PlexSans'; font-weight: 600; src: url('{plex_sans_600}') format('woff2'); }}
  @font-face {{ font-family: 'PlexMono'; font-weight: 400; src: url('{plex_mono_400}') format('woff2'); }}
  @font-face {{ font-family: 'PlexMono'; font-weight: 500; src: url('{plex_mono_500}') format('woff2'); }}
  * {{ box-sizing: border-box; margin: 0; padding: 0; }}
  html, body {{
    width: 1024px;
    height: 500px;
    overflow: hidden;
    background: #F1F4F8;
    font-family: 'PlexSans', system-ui, sans-serif;
    color: #0E2C57;
    -webkit-font-smoothing: antialiased;
  }}
  .stage {{ position: relative; width: 1024px; height: 500px; }}
  .bg {{ position: absolute; inset: 0; }}
  .copy {{
    position: absolute;
    left: 84px;
    top: 126px;
    width: 444px;
  }}
  .lockup {{
    display: flex;
    align-items: center;
    height: 52px;
    padding-left: 70px;
  }}
  .wordmark {{
    font-family: 'PlexMono', monospace;
    font-weight: 500;
    font-size: 14.5px;
    letter-spacing: 0.40em;
    color: #0E2C57;
    line-height: 1.2;
  }}
  .katakana {{
    margin-top: 5px;
    font-family: 'PlexMono', 'Noto Sans CJK JP', monospace;
    font-size: 11px;
    letter-spacing: 0.30em;
    color: #566A8A;
    line-height: 1.2;
  }}
  .title {{
    margin-top: 26px;
    font-family: 'PlexSans', sans-serif;
    font-weight: 600;
    font-size: 38px;
    line-height: 1.14;
    letter-spacing: -0.025em;
    color: #0E2C57;
  }}
  .sub {{
    margin-top: 14px;
    font-family: 'PlexSans', sans-serif;
    font-weight: 400;
    font-size: 16px;
    line-height: 1.48;
    color: #34507A;
    max-width: 416px;
  }}
  .chips {{
    margin-top: 24px;
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }}
  .chip {{
    font-family: 'PlexMono', monospace;
    font-weight: 500;
    font-size: 10.5px;
    letter-spacing: 0.12em;
    text-transform: uppercase;
    color: #2463AE;
    background: #F9FBFD;
    border: 1px solid #C8D4E4;
    padding: 5px 9px;
    border-radius: 4px;
  }}
</style>
</head>
<body>
  <div class="stage">
    <div class="bg">{bg_svg}</div>
    <div class="copy">
      <div class="lockup">
        <div>
          <div class="wordmark">MISTER MORPH</div>
          <div class="katakana">ミスターモーフ</div>
        </div>
      </div>
      <h1 class="title">Your self-hosted<br>AI agent.</h1>
      <p class="sub">Chat in topics, run tasks and review schedules — connected directly to a server you control.</p>
      <div class="chips">
        <span class="chip">Topics &amp; Solo</span>
        <span class="chip">Jobs &amp; Cron</span>
        <span class="chip">Your Server</span>
      </div>
    </div>
  </div>
</body>
</html>
"""


def main() -> None:
    chrome = find_chrome()
    icon_out = os.path.join(HERE, "play-icon-512.png")
    feat_out = os.path.join(HERE, "feature-graphic-1024x500.png")
    render_html_to_rgb_png(chrome, build_play_icon_html(), 512, 512, icon_out)
    render_html_to_rgb_png(chrome, build_feature_graphic_html(), 1024, 500, feat_out)
    for path, expected in ((icon_out, (512, 512)), (feat_out, (1024, 500))):
        im = Image.open(path)
        size_kb = os.path.getsize(path) / 1024
        print(f"{os.path.basename(path)}: {im.size} mode={im.mode} {size_kb:.1f} KB")
        assert im.size == expected and im.mode == "RGB"


if __name__ == "__main__":
    main()
