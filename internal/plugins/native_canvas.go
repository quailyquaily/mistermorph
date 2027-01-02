package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
)

// Bump when the compiler's output or the client's native modules change.
const nativeCanvasRuntime = "0.10.1"

func nativeCompiler() (string, error) {
	if override := os.Getenv("MISTER_MORPH_PLUGIN_COMPILER"); override != "" {
		if !filepath.IsAbs(override) {
			return "", errors.New("MISTER_MORPH_PLUGIN_COMPILER must be an absolute path")
		}
		return override, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	name := "morph-plugin-compiler"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), name), nil
}

func precompiledBuiltinHeader(source []byte) string {
	return "// precompiled:" + nativeCanvasRuntime + ":" + canvasRevision(source) + "\n"
}

func precompiledBuiltinNativeModule(p *Plugin, source []byte) (string, bool) {
	if p == nil || p.Canvas == nil || p.Canvas.Type != CanvasTypeNative {
		return "", false
	}
	bundlePath := path.Join("builtin", p.Name, p.Canvas.Entry+".js")
	data, err := fs.ReadFile(builtinFS, bundlePath)
	if err != nil {
		return "", false
	}
	header := precompiledBuiltinHeader(source)
	if !bytes.HasPrefix(data, []byte(header)) {
		return "", false
	}
	body := string(data[len(header):])
	if len(body) == 0 || len(body) > 4<<20 {
		return "", false
	}
	return body, true
}

func (s *Store) nativeModuleForPlugin(ctx context.Context, p *Plugin, source []byte, installing bool) (string, error) {
	if p == nil {
		return "", errors.New("no plugin")
	}
	compiler, err := nativeCompiler()
	if err == nil {
		if _, statErr := os.Stat(compiler); errors.Is(statErr, os.ErrNotExist) && os.Getenv("MISTER_MORPH_PLUGIN_COMPILER") == "" {
			if mod, ok := precompiledBuiltinNativeModule(p, source); ok {
				return mod, nil
			}
		}
	}
	return s.nativeModule(ctx, p.Name, source, installing)
}

// Keep the compiler outside plugin directories. It receives one file over
// stdin, no project settings, environment secrets or plugin-controlled paths.
func (s *Store) nativeModule(ctx context.Context, name string, source []byte, installing bool) (string, error) {
	compiler, err := nativeCompiler()
	if err != nil {
		return "", err
	}
	info, err := os.Stat(compiler)
	if errors.Is(err, os.ErrNotExist) && installing && os.Getenv("MISTER_MORPH_PLUGIN_COMPILER") == "" {
		// A plugin can still supply actions on a server without the UI compiler.
		return "", nil
	}
	if err != nil {
		return "", errors.New("native canvas requires morph-plugin-compiler beside the backend")
	}
	key := fmt.Sprintf("%s:%d:%d:%s", nativeCanvasRuntime, info.Size(), info.ModTime().UnixNano(), canvasRevision(source))
	path := filepath.Join(s.dir, ".canvas-cache", name+".js")
	header := "// " + key + "\n"
	if data, err := os.ReadFile(path); err == nil && bytes.HasPrefix(data, []byte(header)) {
		return string(data[len(header):]), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, compiler)
	cmd.Dir = filepath.Dir(compiler)
	cmd.Env = []string{}
	cmd.Stdin = bytes.NewReader(source)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	code, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return "", fmt.Errorf("compile native canvas: %.2048s", detail)
	}
	if len(code) == 0 || len(code) > 4<<20 {
		return "", errors.New("invalid native canvas module size")
	}
	if err := fsstore.WriteTextAtomic(path, header+string(code), fsstore.FileOptions{DirPerm: 0700, FilePerm: 0600}); err != nil {
		return "", err
	}
	return string(code), nil
}
