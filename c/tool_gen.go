//go:build ignore

// Emit C literals from the same tool schemas used by the Go Console.
package main

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/quailyquaily/mistermorph/internal/toolschema"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

func main() {
	catalog := toolschema.Build()
	contacts := toolschema.Describe(builtin.NewContactsListTool("", ""))
	catalog.Tools[contacts.Name] = contacts
	for _, t := range catalog.Channels["console"] {
		if t.Name == "skill_install_preview" || t.Name == "skill_install" {
			catalog.Tools[t.Name] = t
		}
	}
	names := make([]string, 0, len(catalog.Tools))
	for name := range catalog.Tools {
		if name != "channel_post" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		t := catalog.Tools[name]
		params, err := json.Marshal(t.Parameters)
		if err != nil {
			panic(err)
		}
		fmt.Printf("{.name=%q,.description=%q,.parameters_json=%q},\n", name, t.Description, string(params))
	}
}
