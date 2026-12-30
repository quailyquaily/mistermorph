//go:build morph_cli_schema

// Build the C CLI from the same command tree, without executing root preflight.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/quailyquaily/mistermorph/assets"
	"github.com/quailyquaily/mistermorph/internal/codexauth"
	"github.com/quailyquaily/mistermorph/internal/credits"
	"github.com/quailyquaily/mistermorph/internal/modelslibrary"
	"github.com/quailyquaily/mistermorph/internal/pricingutil"
	"github.com/quailyquaily/mistermorph/internal/runtimecommands"
	"github.com/quailyquaily/mistermorph/internal/updatecheck"
	"github.com/quailyquaily/mistermorph/internal/xaiauth"
	"io/fs"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func emitFlags(path string, flags *pflag.FlagSet) {
	flags.VisitAll(func(f *pflag.Flag) {
		def := f.DefValue
		if f.Value.Type() == "duration" {
			d, err := time.ParseDuration(def)
			if err != nil {
				panic(err)
			}
			def = fmt.Sprint(d.Milliseconds())
		}
		fmt.Printf("{%q,%q,%q,%q},\n", path, f.Name, f.Value.Type(), def)
	})
}

func main() {
	rt := newRootRuntime()
	defer rt.Close()
	root := rt.command
	fmt.Printf("const char update_platform[]=%q, update_channel[]=%q, update_base[]=%q;\n", updatecheck.PlatformKey(runtime.GOOS, runtime.GOARCH), updatecheck.BuildChannel(), updatecheck.DefaultBaseURL)
	data, err := credits.Load()
	if err != nil {
		panic(err)
	}
	catalog, _, err := pricingutil.LoadCatalog("", "")
	if err != nil {
		panic(err)
	}
	for _, item := range []struct {
		name  string
		value any
	}{{"commands", map[string]any{"items": runtimecommands.Suggestions()}}, {"credits", data}, {"models", modelslibrary.Build(catalog)}} {
		raw, err := json.Marshal(item.value)
		if err != nil {
			panic(err)
		}
		fmt.Printf("const char console_%s_json[]=%q;\n", item.name, string(raw))
	}
	fmt.Printf("const char *const oauth_models[]={%q,%q};\n", codexauth.DefaultModel, xaiauth.DefaultModel)
	fmt.Println("const skill_file skill_files[]={")
	err = fs.WalkDir(assets.SkillsFS, "skills", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(assets.SkillsFS, path)
		if err != nil {
			return err
		}
		fmt.Printf("{%q,%q},\n", strings.TrimPrefix(path, "skills/"), string(data))
		return nil
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("{NULL,NULL}};")
	soul, err := assets.ConfigFS.ReadFile("config/persona/soul.md")
	if err != nil {
		panic(err)
	}
	fmt.Printf("const char default_soul[]=%q;\n", string(soul))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	fmt.Println("static const flag go_flags[] = {")
	emitFlags("", root.PersistentFlags())
	var list []*cobra.Command
	var collect func(*cobra.Command)
	collect = func(cmd *cobra.Command) {
		if cmd.Hidden {
			return
		}
		list = append(list, cmd)
		if cmd != root {
			path := strings.TrimSpace(strings.TrimPrefix(cmd.CommandPath(), "morph"))
			emitFlags(path, cmd.LocalNonPersistentFlags())
		}
		for _, child := range cmd.Commands() {
			collect(child)
		}
	}
	collect(root)
	fmt.Println("};")
	fmt.Println("static const struct {const char *path,*script[2];} completions[] = {")
	for _, cmd := range list {
		if cmd.Parent() == nil || cmd.Parent().Name() != "completion" {
			continue
		}
		fmt.Printf("{%q,{", "completion "+cmd.Name())
		for _, noDesc := range []string{"false", "true"} {
			out.Reset()
			if err := cmd.Flags().Set("no-descriptions", noDesc); err != nil {
				panic(err)
			}
			if err := cmd.RunE(cmd, nil); err != nil {
				panic(err)
			}
			fmt.Printf("%q,", out.String())
		}
		fmt.Println("}},")
	}
	fmt.Println("};")
	fmt.Println("static const struct {const char *path,*help;} commands[] = {")
	for _, cmd := range list {
		cmd.InitDefaultHelpFlag()
		out.Reset()
		if err := cmd.Help(); err != nil {
			panic(err)
		}
		path := strings.TrimPrefix(cmd.CommandPath(), "morph")
		fmt.Printf("{%q,%q},\n", strings.TrimSpace(path), out.String())
	}
	fmt.Println("};")
	for _, cmd := range []*cobra.Command{newCreditsCmd(), newVersionCmd()} {
		out.Reset()
		cmd.SetOut(&out)
		if err := cmd.RunE(cmd, nil); err != nil {
			panic(err)
		}
		fmt.Printf("static const char %s_text[]=%q;\n", cmd.Name(), out.String())
	}
}
