//go:build ignore

// Resolve Go template branches at build time. Only persona and skill data vary per run.
package main

import (
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/agent/prompts"
	"github.com/quailyquaily/mistermorph/internal/prompttmpl"
)

func main() {
	t := prompttmpl.MustParse("standalone", prompts.System, nil)
	data := map[string]any{
		"Standalone": true, "Identity": "@IDENTITY@", "HasPlanCreate": false,
		"LightweightDecided": true, "IncludeResponseRules": true, "Rules": nil,
		"Blocks": []map[string]string{{"Content": strings.TrimSpace(prompts.SelfObservation)}},
		"Skills": []map[string]any{{"Name": "@NAME@", "FilePath": "@PATH@", "Description": "@DESC@", "AuthProfiles": []string{"@AUTH@"}}},
	}
	render := func() string {
		text, err := prompttmpl.Render(t, data)
		if err != nil {
			panic(err)
		}
		return text
	}
	full := render()
	data["Skills"] = nil
	plain := render()
	start := strings.Index(full, "\n## Available Skills")
	if start < 0 || start > len(plain) {
		panic("missing skills section")
	}
	suffix := plain[start:]
	if !strings.HasPrefix(full, plain[:start]) || !strings.HasSuffix(full, suffix) {
		panic("unexpected skills block")
	}
	block := full[start : len(full)-len(suffix)]
	item := strings.Index(block, "\n- name: `@NAME@`")
	auth := strings.Index(block, "\n  auth_profiles:")
	if item < 0 || auth < item {
		panic("missing skill fields")
	}
	// Escape literal percent signs before introducing C format directives.
	escape := func(s string) string { return strings.ReplaceAll(s, "%", "%%") }
	for _, part := range [][2]string{
		{"identity_default", prompts.DefaultIdentity}, {"persona_intro", prompts.PersonaIntro},
		{"persona_format", strings.Replace(escape(plain[:start]), "@IDENTITY@", "%s", 1)},
		{"skills_header", block[:item]},
		{"skill_format", strings.NewReplacer("@NAME@", "%s", "@PATH@", "%s", "@DESC@", "%s").Replace(escape(block[item:auth]))},
		{"auth_format", strings.Replace(escape(block[auth:]), "@AUTH@", "%s", 1)},
		{"prompt_tail", suffix},
	} {
		fmt.Printf("static const char %s[] = %q;\n", part[0], part[1])
	}
}
