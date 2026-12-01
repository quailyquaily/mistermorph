"""The app icon for each platform, drawn to that platform's spec from the per-size circle drawings.

    python3 design/brand/generator/platforms.py            # SVG sources and the PNG job list
    node design/brand/generator/render.mjs design/brand/generator/platform-jobs.json .
    python3 design/brand/generator/platforms.py --pack     # .ico files, and copies

Every bitmap uses the drawing made for its size, never a scaled-down large one:

- macOS (desktop/nsh/packaging/icons/macos): the iconset for iconutil, 16 to 1024 px. Big Sur's
  icon grid: the tile is 824/1024 of the canvas, centred, over a soft shadow.
- Windows (desktop/nsh/packaging/icons/windows/appicon.ico): 16, 20, 24, 32, 40, 48, 64, 96 and
  256 px, the tile filling the canvas with a margin of 1/32.
- Linux (desktop/nsh/packaging/icons/linux/hicolor): the freedesktop icon theme's sizes, 16 to
  512 px, plus scalable/apps/icon.svg; the tile fills the canvas with a margin of 1/32.
- Web (web/console-nsh/assets): favicon.ico (16, 32, 48), and apple-touch-icon.png (the app's
  icon in nsh.json too) as a full-bleed square, masked by the platform, the circle inside the safe
  zone; the "any" icons (android-chrome-*) in assets/images.
- Console SVGs (web/console-nsh/assets): the logos (images/) and favicon.svg, the drawing at 64
  (they show below 64 CSS px on screens that are mostly retina); favicon.svg is Aojashin in light
  mode, Suimen in dark. The worker profile images (worker-profile-images/) are the 64 circle in each of the
  seven colourways the icons come in.
  safari-pinned-tab.svg is the 16 drawing's lines in one colour.
- Android (web/console-nsh/android/res, linked into the phone app by scripts/build-android.sh): the
  adaptive icon's foreground at each density, mipmap-<density>/ic_launcher_foreground.png, which is
  the lines alone on a 108 dp layer, the panel's radius on the mask's 36 dp. The ground is the
  background layer (values/ic_launcher.xml) and the launcher's mask draws the edge, so there is no
  panel and no rim. The foreground is the themed icon's monochrome layer too. The drawing is the one
  for the 48 dp the launcher shows the icon at. Also the notification icon,
  drawable-<density>/ic_stat_morph.png: the lines in white, the panel 22 dp across on 24 dp.
- iOS (web/console-nsh/ios/AppIcon-1024.png, the icon scripts/build-ios.sh gives nsh): the App
  Store's 1024 px icon, a full-bleed square like apple-touch-icon.png, since iOS draws the rounded
  corners. It is opaque: the App Store refuses an icon with an alpha channel (the script checks).
"""
import json, os, re, shutil, struct, sys

sys.dont_write_bytecode = True
HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import circle  # noqa: E402

ROOT = os.path.abspath(os.path.join(HERE, '..', '..', '..'))
BUILD = os.path.join(ROOT, 'design', 'brand', 'platforms', '.build')
PACKAGING = os.path.join(ROOT, 'desktop', 'nsh', 'packaging', 'icons')
WEB = os.path.join(ROOT, 'web', 'console-nsh', 'assets')
WEB_ASSETS = os.path.join(ROOT, 'web', 'console-nsh', 'assets', 'images')
COLOURWAY = 'aojashin'
WORKER_PROFILE_IMAGES = os.path.join(ROOT, 'web', 'console-nsh', 'assets', 'worker-profile-images')
ANDROID_RES = os.path.join(ROOT, 'web', 'console-nsh', 'android', 'res')
IOS = os.path.join(ROOT, 'web', 'console-nsh', 'ios')
# The colourways design/brand/icons is drawn in; the console picks worker profile images among them.
WORKER_PROFILE_IMAGE_COLOURWAYS = ('aojashin', 'night', 'paper', 'suimen', 'rinko', 'bunko', 'denko')

# Big Sur's grid: an 824 px tile centred on 1024, and the shadow under it.
MAC_TILE = 824 / 1024
MAC_SHADOW = dict(dy=10 / 1024, blur=12 / 1024, opacity=0.33)
MAC_ICONSET = [('icon_16x16.png', 16), ('icon_16x16@2x.png', 32), ('icon_32x32.png', 32), ('icon_32x32@2x.png', 64),
               ('icon_128x128.png', 128), ('icon_128x128@2x.png', 256), ('icon_256x256.png', 256),
               ('icon_256x256@2x.png', 512), ('icon_512x512.png', 512), ('icon_512x512@2x.png', 1024)]
WINDOWS_SIZES = [16, 20, 24, 32, 40, 48, 64, 96, 256]
LINUX_SIZES = [16, 22, 24, 32, 48, 64, 96, 128, 256, 512]
FAVICON_SIZES = [16, 32, 48]
# Android's densities, in pixels per dp.
ANDROID_DENSITIES = [('mdpi', 1), ('hdpi', 1.5), ('xhdpi', 2), ('xxhdpi', 3), ('xxxhdpi', 4)]


def drawing_for(pixels):
    """The optical size drawn for a tile this many pixels across."""
    for label, least in (('1024', 512), ('256', 192), ('128', 96), ('64', 48), ('32', 24)):
        if pixels >= least:
            return label
    return '16'


def tile(pixels, square=False):
    """The circle icon at the drawing for its size, in the 100-unit box. A square is for a platform that masks the
    icon to its own shape: the ground fills it, and the circle shrinks to 0.9 so the ghost (radius 43 x 0.9 = 38.7)
    stays inside the maskable safe zone (radius 40)."""
    drawing = circle.circle_icon(drawing_for(pixels), COLOURWAY)
    if not square:
        return drawing
    return (f'<rect width="100" height="100" fill="{circle.COLOURS[COLOURWAY]["bg"]}"></rect>'
            f'<g transform="translate(5 5) scale(0.9)">{drawing}</g>')


def svg(size, body, defs=''):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {size} {size}" width="{size}" height="{size}">'
            f'{defs}{body}</svg>\n')


def placed(size, inner_px, square=False, shadow=None):
    """A tile of inner_px, centred on a canvas of size, optionally over a shadow."""
    offset = (size - inner_px) / 2
    group = f'<g transform="translate({offset:g} {offset:g}) scale({inner_px / 100:g})">{tile(inner_px, square)}</g>'
    if not shadow:
        return svg(size, group)
    defs = (f'<defs><filter id="shadow" x="-20%" y="-20%" width="140%" height="140%">'
            f'<feDropShadow dx="0" dy="{shadow["dy"] * size:g}" stdDeviation="{shadow["blur"] * size:g}" '
            f'flood-color="#000" flood-opacity="{shadow["opacity"]:g}"/></filter></defs>')
    return svg(size, f'<g filter="url(#shadow)">{group}</g>', defs)


def filled(size):
    """The tile filling the canvas with a margin of 1/32 (Windows, Linux)."""
    margin = round(size / 32)
    return placed(size, size - 2 * margin)


def lines_only(pixels, colour=None):
    """The circle icon's lines at the drawing for a panel this many pixels across: no panel and no rim, for a
    platform that draws the ground and the edge itself. colour recolours them (a one-colour silhouette)."""
    body = re.sub(r'<circle [^>]*></circle>', '', circle.circle_icon(drawing_for(pixels), COLOURWAY))
    return body.replace(circle.COLOURS[COLOURWAY]['line'], colour) if colour else body


def android(canvas_dp, panel_dp, shown_dp, density, colour=None):
    """Lines on a transparent canvas of canvas_dp, the panel panel_dp across and centred, drawn for shown_dp."""
    size = round(canvas_dp * density)
    scale = panel_dp * density / (2 * circle.PANEL_R)
    offset = size / 2 - 50 * scale
    return svg(size, f'<g transform="translate({offset:g} {offset:g}) scale({scale:g})">'
                     f'{lines_only(shown_dp * density, colour)}</g>')


def plan():
    """Every file to render: (svg text, png path, size)."""
    jobs = []
    for name, size in MAC_ICONSET:
        jobs.append((placed(size, size * MAC_TILE, shadow=MAC_SHADOW), os.path.join(PACKAGING, 'macos', name), size))
    for size in WINDOWS_SIZES:
        jobs.append((filled(size), os.path.join(BUILD, 'windows', f'{size}.png'), size))
    for size in LINUX_SIZES:
        jobs.append((filled(size), os.path.join(PACKAGING, 'linux', 'hicolor', f'{size}x{size}', 'apps', 'icon.png'), size))
    for size in FAVICON_SIZES:
        jobs.append((placed(size, size), os.path.join(BUILD, 'favicon', f'{size}.png'), size))
    for size in (192, 512):
        jobs.append((placed(size, size), os.path.join(WEB_ASSETS, f'android-chrome-{size}x{size}.png'), size))
    jobs.append((placed(180, 180, square=True), os.path.join(WEB, 'apple-touch-icon.png'), 180))
    jobs.append((placed(1024, 1024, square=True), os.path.join(IOS, 'AppIcon-1024.png'), 1024))
    for name, density in ANDROID_DENSITIES:
        launcher = android(108, 72, 48, density)
        jobs.append((launcher, os.path.join(ANDROID_RES, f'mipmap-{name}', 'ic_launcher_foreground.png'), round(108 * density)))
        status = android(24, 22, 22, density, '#FFFFFF')
        jobs.append((status, os.path.join(ANDROID_RES, f'drawable-{name}', 'ic_stat_morph.png'), round(24 * density)))
    return jobs


def android_colours():
    """The adaptive icon's background layer: the panel's ground."""
    path = os.path.join(ANDROID_RES, 'values', 'ic_launcher.xml')
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, 'w') as fh:
        fh.write('<?xml version="1.0" encoding="utf-8"?>\n<!-- Written by design/brand/generator/platforms.py. -->\n'
                 f'<resources>\n  <color name="ic_launcher_background">{circle.COLOURS[COLOURWAY]["bg"]}</color>\n'
                 '</resources>\n')


def console_svgs():
    """The console's own SVGs: the logos and the favicon that follows the colour scheme."""
    attrs = 'viewBox="0 0 100 100" fill="none" xmlns="http://www.w3.org/2000/svg" role="img" aria-label="Mister Morph"'
    light, dark = circle.circle_icon('64', 'aojashin'), circle.circle_icon('64', 'suimen')
    files = {
        os.path.join(WEB_ASSETS, 'app_logo.svg'): f'<svg width="512" height="512" {attrs}>{light}</svg>',
        os.path.join(WEB_ASSETS, 'app_logo_current.svg'):
            f'<svg class="sidebar-brand-logo" width="512" height="512" {attrs}>{light}</svg>',
        os.path.join(WEB, 'favicon.svg'):
            f'<svg width="32" height="32" {attrs}><style>.dark{{display:none}}@media (prefers-color-scheme: dark)'
            f'{{.light{{display:none}}.dark{{display:inline}}}}</style><g class="light">{light}</g>'
            f'<g class="dark">{dark}</g></svg>',
    }
    # Safari's pinned tab is a one-colour silhouette: the lines of the 16 drawing, without the panel.
    lines = circle.circle_icon('16', 'aojashin').split('</circle>', 1)[1]
    lines = lines.replace(circle.COLOURS['aojashin']['line'], '#000')
    files[os.path.join(WEB_ASSETS, 'safari-pinned-tab.svg')] = f'<svg width="16" height="16" {attrs}>{lines}</svg>'
    for colourway in WORKER_PROFILE_IMAGE_COLOURWAYS:
        files[os.path.join(WORKER_PROFILE_IMAGES, f'{colourway}.svg')] = (
            f'<svg width="64" height="64" {attrs}>{circle.circle_icon("64", colourway)}</svg>')
    for path, text in files.items():
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, 'w') as fh:
            fh.write(text + '\n')


def write_sources():
    shutil.rmtree(BUILD, ignore_errors=True)
    listed = []
    for i, (text, png, size) in enumerate(plan()):
        source = os.path.join(BUILD, 'svg', f'{i:02d}.svg')
        os.makedirs(os.path.dirname(source), exist_ok=True)
        os.makedirs(os.path.dirname(png), exist_ok=True)
        with open(source, 'w') as fh:
            fh.write(text)
        listed.append({'svg': os.path.relpath(source, ROOT), 'png': os.path.relpath(png, ROOT), 'size': size})
    with open(os.path.join(HERE, 'platform-jobs.json'), 'w') as fh:
        fh.write(json.dumps(listed, indent=1) + '\n')
    # The scalable Linux icon: the largest drawing, at the same margin as the bitmaps.
    scalable = os.path.join(PACKAGING, 'linux', 'hicolor', 'scalable', 'apps', 'icon.svg')
    os.makedirs(os.path.dirname(scalable), exist_ok=True)
    with open(scalable, 'w') as fh:
        fh.write(filled(512).replace('width="512" height="512"', 'width="512" height="512" role="img" aria-label="Mister Morph"'))
    console_svgs()
    android_colours()
    print(f'wrote {len(listed)} jobs to platform-jobs.json, the scalable Linux icon and the console SVGs')


def ico(pngs, path):
    """A .ico of PNG images, one per size (Windows Vista and later, and every browser)."""
    images = [open(p, 'rb').read() for p in pngs]
    sizes = [struct.unpack('>II', data[16:24]) for data in images]
    header = struct.pack('<HHH', 0, 1, len(images))
    offset = 6 + 16 * len(images)
    entries, blobs = b'', b''
    for data, (w, h) in zip(images, sizes):
        entries += struct.pack('<BBBBHHII', w % 256, h % 256, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
        blobs += data
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, 'wb') as fh:
        fh.write(header + entries + blobs)


def pack():
    ico([os.path.join(BUILD, 'windows', f'{s}.png') for s in WINDOWS_SIZES], os.path.join(PACKAGING, 'windows', 'appicon.ico'))
    ico([os.path.join(BUILD, 'favicon', f'{s}.png') for s in FAVICON_SIZES], os.path.join(WEB, 'favicon.ico'))
    # The console also bundles these two, and the desktop app's macOS icon keeps its old path.
    for name in ('favicon.ico', 'apple-touch-icon.png'):
        shutil.copyfile(os.path.join(WEB, name), os.path.join(WEB_ASSETS, name))
    shutil.copyfile(os.path.join(PACKAGING, 'macos', 'icon_512x512@2x.png'), os.path.join(ROOT, 'desktop', 'nsh', 'packaging', 'appicon.png'))
    shutil.rmtree(BUILD, ignore_errors=True)
    print('packed appicon.ico and favicon.ico; copied favicon.ico, apple-touch-icon.png and appicon.png')


if __name__ == '__main__':
    pack() if '--pack' in sys.argv else write_sources()
