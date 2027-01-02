package plugins

import (
	"bytes"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"
)

// TestFirstPartyPluginLogosAreFullBleed512PNG enforces the Console PluginLogo asset contract across
// every compiled-in built-in plugin (EmbeddedBuiltinFS) and every first-party installable plugin
// under plugins/*:
//
//   - Every manifest declares "logo" and passes Load + Validate with no LogoProblem (including
//     listing the logo in "files" whenever "files" is declared).
//   - Every logo is a 512x512 static PNG whose background is completely opaque (alpha == 255) at
//     all four corners and at ~2% and ~12% diagonal corner insets so Console's squircle and circle
//     clips fill cleanly with no transparent corner cutouts.
//
// Note on runtime validation vs. first-party asset policy:
//   - logo.go intentionally continues accepting 256..2048 square PNG/WebP/JPEG logos so user and
//     third-party plugins are not broken; the stricter 512x512 opaque PNG rule is enforced here.
//   - Legitimate light/white full-bleed plates (achievements, graphiti, showcase, nowledge-mem, and
//     channel-lark — whose official multi-tone teal/#3370FF/#14469F bird mark sits in the central
//     safe zone on an intentional white plate and would lose wing contrast on a blue plate) are
//     allowed by the opacity invariant.
//   - Plugins converted from circular-badge-on-white icons (channel-mixin, channel-wechat), which
//     previously left white corner crescents inside a squircle clip, are explicitly checked against
//     white/near-white corners so they never regress to circular badges on white.
func TestFirstPartyPluginLogosAreFullBleed512PNG(t *testing.T) {
	BuiltinsForTest(t)
	store := NewStore(t.TempDir())

	type target struct {
		label string
		name  string
		dir   string
		emb   []byte
	}

	var targets []target

	builtinNames := embeddedBuiltinNames()
	if len(builtinNames) == 0 {
		t.Fatal("embeddedBuiltinNames() returned no built-in plugins")
	}
	embFS := EmbeddedBuiltinFS()
	for _, name := range builtinNames {
		p, err := store.LoadBuiltin(name)
		if err != nil {
			t.Fatalf("LoadBuiltin(%q): %v", name, err)
		}
		if p.Logo == "" {
			t.Errorf("built-in plugin %q does not declare \"logo\" in %s", name, NativeManifest)
			continue
		}
		if p.LogoProblem != "" {
			t.Errorf("built-in plugin %q has LogoProblem: %s", name, p.LogoProblem)
			continue
		}
		embBytes, err := fs.ReadFile(embFS, path.Join("builtin", name, p.Logo))
		if err != nil {
			t.Fatalf("read embedded logo for %q (%s): %v", name, p.Logo, err)
		}
		targets = append(targets, target{
			label: "builtin/" + name,
			name:  name,
			dir:   filepath.Join("builtin", name),
			emb:   embBytes,
		})
	}

	repoPluginsDir := filepath.Join("..", "..", "plugins")
	entries, err := os.ReadDir(repoPluginsDir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", repoPluginsDir, err)
	}
	repoCount := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(repoPluginsDir, entry.Name())
		if _, statErr := os.Stat(filepath.Join(dir, filepath.FromSlash(NativeManifest))); statErr != nil {
			continue
		}
		repoCount++
		targets = append(targets, target{
			label: "plugins/" + entry.Name(),
			name:  entry.Name(),
			dir:   dir,
		})
	}
	if repoCount == 0 {
		t.Fatalf("found no native plugins under %q", repoPluginsDir)
	}

	convertedFromCircularWhite := map[string]bool{
		"channel-mixin":  true,
		"channel-wechat": true,
	}

	for _, tc := range targets {
		t.Run(tc.label, func(t *testing.T) {
			p, err := Load(tc.dir, LoadOptions{})
			if err != nil {
				t.Fatalf("Load(%q): %v", tc.dir, err)
			}
			if p.Logo == "" {
				t.Fatalf("plugin %q must declare \"logo\" in %s", tc.label, NativeManifest)
			}
			if p.LogoProblem != "" {
				t.Fatalf("plugin %q LogoProblem = %q", tc.label, p.LogoProblem)
			}
			if p.LogoMIME != "image/png" {
				t.Fatalf("plugin %q LogoMIME = %q, want image/png", tc.label, p.LogoMIME)
			}

			report := Validate(tc.dir)
			if !report.OK() {
				t.Fatalf("Validate(%q) problems = %v", tc.dir, report.Problems)
			}

			data, err := os.ReadFile(p.LogoFile)
			if err != nil {
				t.Fatalf("ReadFile(%q): %v", p.LogoFile, err)
			}
			if len(tc.emb) > 0 && !bytes.Equal(data, tc.emb) {
				t.Fatalf("embedded logo bytes for %q differ from on-disk %q", tc.label, p.LogoFile)
			}

			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("png.Decode(%q): %v", p.LogoFile, err)
			}
			bounds := img.Bounds()
			if bounds.Dx() != 512 || bounds.Dy() != 512 {
				t.Fatalf("logo dimensions = %dx%d, want 512x512", bounds.Dx(), bounds.Dy())
			}

			// Sample all 4 corners, ~2% diagonal insets (10 px), and ~12% diagonal insets (61 px).
			x0, y0 := bounds.Min.X, bounds.Min.Y
			x1, y1 := bounds.Max.X-1, bounds.Max.Y-1
			samplePoints := []image.Point{
				{X: x0, Y: y0},
				{X: x1, Y: y0},
				{X: x0, Y: y1},
				{X: x1, Y: y1},
				{X: x0 + 10, Y: y0 + 10},
				{X: x1 - 10, Y: y0 + 10},
				{X: x0 + 10, Y: y1 - 10},
				{X: x1 - 10, Y: y1 - 10},
				{X: x0 + 61, Y: y0 + 61},
				{X: x1 - 61, Y: y0 + 61},
				{X: x0 + 61, Y: y1 - 61},
				{X: x1 - 61, Y: y1 - 61},
			}
			for _, pt := range samplePoints {
				r16, g16, b16, a16 := img.At(pt.X, pt.Y).RGBA()
				a8 := uint8(a16 >> 8)
				if a8 != 255 {
					t.Errorf("pixel (%d,%d) alpha = %d, want 255 (full-bleed opaque)", pt.X, pt.Y, a8)
				}
				if convertedFromCircularWhite[tc.name] {
					r8, g8, b8 := uint8(r16>>8), uint8(g16>>8), uint8(b16>>8)
					if r8 >= 245 && g8 >= 245 && b8 >= 245 {
						t.Errorf("converted circular-badge plugin %q has white/near-white pixel (%d,%d) = rgb(%d,%d,%d)", tc.name, pt.X, pt.Y, r8, g8, b8)
					}
				}
			}
		})
	}
}
