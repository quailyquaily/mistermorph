package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// ServiceSpec declares a managed background JavaScript module run in the embedded moejs runtime:
//
//	"service": { "entry": "service.js" }
//
// The module exports run(host, signal) and is supervised with bounded backoff while the plugin is
// enabled.
type ServiceSpec struct {
	Entry string `json:"entry"`
}

func parseManifestService(root, manifestFile string, raw json.RawMessage, listedFiles []string, hasFiles bool) (*ServiceSpec, []string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, fmt.Errorf("%s: service must be an object", manifestFile)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil {
		return nil, nil, fmt.Errorf("%s: service must be an object: %w", manifestFile, err)
	}
	var in struct {
		Entry *string `json:"entry"`
	}
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return nil, nil, fmt.Errorf("%s: service: %w", manifestFile, err)
	}
	if rawEntry, exists := rawMap["entry"]; !exists || len(bytes.TrimSpace(rawEntry)) == 0 || string(bytes.TrimSpace(rawEntry)) == "null" || in.Entry == nil {
		return nil, nil, fmt.Errorf("%s: service.entry is required", manifestFile)
	}
	entryRel, candidateAbs, err := validateJSModuleEntry(root, manifestFile+": service.entry", *in.Entry, listedFiles, hasFiles)
	var sources []string
	if candidateAbs != "" {
		sources = []string{candidateAbs}
	}
	if err != nil {
		return nil, sources, err
	}
	return &ServiceSpec{Entry: entryRel}, sources, nil
}
