package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"strings"
)

// MemorySpec is the memory a native manifest says the plugin keeps: an ES module, run in the
// embedded moejs runtime, that implements the memory operations the runtime calls
// (internal/pluginmemory). The runtime offers the model the memory tools, recalls before a run
// and sends the finished exchange; the module only talks to the service that keeps the memories.
//
//	"memory": { "entry": "memory.js", "audiences": ["owner"] }
type MemorySpec struct {
	// Entry is the module, relative to the plugin's folder.
	Entry string `json:"entry"`
	// Audiences are the kinds of audience the plugin keeps memories for: "owner", "contact" and
	// "conversation" (a group). Empty: all of them. A run for another audience keeps the built-in
	// memories.
	Audiences []string `json:"audiences,omitempty"`
}

// Serves reports whether the plugin keeps memories for audiences of kind.
func (m *MemorySpec) Serves(kind string) bool {
	if m == nil || kind == "" {
		return false
	}
	if len(m.Audiences) == 0 {
		return true
	}
	for _, have := range m.Audiences {
		if have == kind {
			return true
		}
	}
	return false
}

var memoryAudienceKinds = map[string]bool{"owner": true, "contact": true, "conversation": true}

// parseManifestMemory reads a manifest's "memory" object. It returns the files a linked plugin is
// read again for.
func parseManifestMemory(root, manifestFile string, raw json.RawMessage) (*MemorySpec, []string, error) {
	var in MemorySpec
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, nil, fmt.Errorf("%s: memory must be an object: %w", manifestFile, err)
	}
	entryRel, err := validateManifestFilePath(strings.TrimSpace(in.Entry))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: memory.entry: %w", manifestFile, err)
	}
	if ext := strings.ToLower(path.Ext(entryRel)); ext != ".js" && ext != ".mjs" {
		return nil, nil, fmt.Errorf("%s: memory.entry %q must be a .js or .mjs module", manifestFile, entryRel)
	}
	entryAbs, ok := insideRootExact(root, entryRel)
	if !ok {
		return nil, nil, fmt.Errorf("%s: memory.entry %q escapes plugin root", manifestFile, entryRel)
	}
	info, err := os.Stat(entryAbs)
	if err != nil || info.IsDir() {
		return nil, nil, fmt.Errorf("%s: memory.entry %q does not exist", manifestFile, entryRel)
	}
	if info.Size() > maxChannelScriptBytes {
		return nil, nil, fmt.Errorf("%s: memory.entry %q exceeds %d bytes", manifestFile, entryRel, maxChannelScriptBytes)
	}
	spec := &MemorySpec{Entry: entryRel}
	for _, kind := range in.Audiences {
		kind = strings.ToLower(strings.TrimSpace(kind))
		if !memoryAudienceKinds[kind] {
			return nil, nil, fmt.Errorf("%s: memory.audiences: %q is not owner, contact or conversation", manifestFile, kind)
		}
		if !spec.Serves(kind) || len(spec.Audiences) == 0 {
			spec.Audiences = append(spec.Audiences, kind)
		}
	}
	return spec, []string{entryAbs}, nil
}
