package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// ReaderSpec declares an embedded moejs JavaScript web-reader module run by url_fetch:
//
//	"reader": { "entry": "reader.js" }
//
// The module may export prepareFetch(host, req) and/or extractHTML(host, req). All HTTP requests
// remain executed by url_fetch under the runtime's network guard, required proxy, and redactor.
type ReaderSpec struct {
	Entry string `json:"entry"`
}

func parseManifestReader(root, manifestFile string, raw json.RawMessage, listedFiles []string, hasFiles bool) (*ReaderSpec, []string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, fmt.Errorf("%s: reader must be an object", manifestFile)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil {
		return nil, nil, fmt.Errorf("%s: reader must be an object: %w", manifestFile, err)
	}
	var in struct {
		Entry *string `json:"entry"`
	}
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return nil, nil, fmt.Errorf("%s: reader: %w", manifestFile, err)
	}
	if rawEntry, exists := rawMap["entry"]; !exists || len(bytes.TrimSpace(rawEntry)) == 0 || string(bytes.TrimSpace(rawEntry)) == "null" || in.Entry == nil {
		return nil, nil, fmt.Errorf("%s: reader.entry is required", manifestFile)
	}
	entryRel, candidateAbs, err := validateJSModuleEntry(root, manifestFile+": reader.entry", *in.Entry, listedFiles, hasFiles)
	var sources []string
	if candidateAbs != "" {
		sources = []string{candidateAbs}
	}
	if err != nil {
		return nil, sources, err
	}
	return &ReaderSpec{Entry: entryRel}, sources, nil
}
