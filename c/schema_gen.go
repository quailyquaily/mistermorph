//go:build ignore

// Compile the same ordered SQL steps used by the Go runtime. Never open a store.
package main

import (
	"fmt"
	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/memories"
	"github.com/quailyquaily/mistermorph/internal/memorytools"
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

func emit(name, path string, steps []sqlitedb.Migration) {
	fmt.Printf("static const char %s_path[] = %q;\nstatic const char *const %s_steps[] = {\n", name, path, name)
	for _, step := range steps {
		if step.Apply != nil {
			if step.SQL != "" || !((name == "journal" && step.Name == "import JSONL segments") || (name == "usage" && step.Name == "import JSONL usage journal")) {
				panic("unsupported migration: " + step.Name)
			}
			fmt.Println("NULL,")
		} else {
			fmt.Printf("%q,\n", step.SQL)
		}
	}
	fmt.Println("};")
}
func main() {
	fmt.Println("#ifdef MORPH_MEMORY_TOOLS")
	for _, tool := range memorytools.Catalog() {
		fmt.Printf("{.definition={.name=%q,.description=%q,.parameters_json=%q},.execute=%s},\n", tool.Name(), tool.Description(), tool.ParameterSchema(), tool.Name())
	}
	fmt.Println("#else")

	emit("agent", statepaths.AgentDBFilename, agentdb.Migrations())
	emit("journal", statepaths.JournalDirName+"/"+domainjournal.DBFilename, domainjournal.Migrations(""))
	emit("memory", statepaths.MemoryDBFilename, memories.Migrations())
	emit("usage", statepaths.UsageDBFilename, llmstats.UsageMigrations("", nil))
	fmt.Printf("static const int busy_ms = %d;\n", sqlitedb.BusyTimeout.Milliseconds())
	fmt.Printf("static const char quota_sql[] = %q, index_sql[] = %q, parts_sql[] = %q;\n", llmstats.CoderQuotaSchemaSQL, llmstats.RunIDIndexSQL, llmstats.PricingPartsColumnSQL)
	fmt.Println("#endif")
}
