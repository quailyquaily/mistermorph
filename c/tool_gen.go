//go:build ignore

// Emit C literals from the same tool schemas used by the Go Console.
package main

import (
	"encoding/json"
	"fmt"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/configtools"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"os"
	"sort"

	"github.com/quailyquaily/mistermorph/internal/toolschema"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

func main() {
	catalog := toolschema.Build()
	opts := configtools.Options{}
	for _, tool := range append(ownertools.Catalog(), configtools.NewGetTool(opts), configtools.NewSetTool(opts), taskruntime.AskUserTool()) {
		t := toolschema.Describe(tool)
		catalog.Tools[t.Name] = t
	}
	contacts := toolschema.Describe(builtin.NewContactsListTool("", ""))
	catalog.Tools[contacts.Name] = contacts
	for _, t := range catalog.Channels["console"] {
		if t.Name == "skill_install_preview" || t.Name == "skill_install" {
			catalog.Tools[t.Name] = t
		}
	}
	if len(os.Args) > 1 {
		dir, err := os.MkdirTemp("", "morph-fields-")
		if err != nil {
			panic(err)
		}
		defer os.Remove(dir)
		opts.ConfigPath = dir + "/empty.yaml"
		fields := map[string]any{}
		for _, f := range configtools.Fields() {
			v, err := configtools.Get(opts, f.Path)
			if err != nil {
				panic(err)
			}
			if info, ok := v["key"].(configtools.KeyInfo); ok {
				info.Value = nil
				info.Default = nil
				info.EnvOverride = ""
				info.Comment = ""
				fields[f.Path] = info
			}
		}
		b, err := json.Marshal(fields)
		if err != nil {
			panic(err)
		}
		fmt.Printf("%q\n", string(b))
		return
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
