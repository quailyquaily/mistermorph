CC = ftlc
WITH_SQLITE ?= 1
VARIANT = $(if $(filter 0,$(WITH_SQLITE)),-lite)
OUT = build/$(CC)$(VARIANT)
CHACHA ?= ../../chacha
SDK = $(OUT)/chacha/libchacha.a
MORPH_CFLAGS = -D_GNU_SOURCE -std=gnu23 -O2 -Iinclude -I$(CHACHA)/include -I$(CHACHA)/vendor/yyjson
ifeq ($(CC),gcc)
MORPH_CFLAGS += -Wall -Wextra -pthread
ifeq ($(findstring -fsanitize,$(MORPH_CFLAGS)),)
HARDEN = -fstack-protector-strong -fstack-clash-protection -U_FORTIFY_SOURCE -D_FORTIFY_SOURCE=3 -fPIE
MORPH_CFLAGS += $(HARDEN)
HARDEN_LINK = -pie -Wl,-z,relro,-z,now,-z,noexecstack
endif
endif
.DEFAULT_GOAL := all
$(OUT):
	mkdir -p $@
SQLITE ?= build/sqlite-amalgamation-3500400
build/sqlite-amalgamation-3500400/sqlite3.c:
	sh probes/sources.sh sqlite
JS ?= build/quickjs-2025-09-13
$(OUT)/sqlite: probes/sqlite.c $(OUT)/sqlite-fts.o | $(OUT)
	$(CC) -std=gnu23 -O0 -I$(SQLITE) $^ -lm -o $@
build/quickjs-2025-09-13/quickjs.h:
	sh probes/sources.sh js
JSOBJ = $(addprefix $(OUT)/js-,quickjs.o dtoa.o libregexp.o libunicode.o cutils.o)
# QuickJS 2025-09-13 packs four opcodes into an int for code_match.
# Shift the high byte as uint32_t before converting back for va_arg(int).
$(OUT)/quickjs.c: $(JS)/quickjs.h $(wildcard $(JS)/quickjs.c) Makefile | $(OUT)
	sed '/^#define M4(/s/((op4) << 24)/(int)((uint32_t)(op4) << 24)/' $(JS)/quickjs.c > $@.tmp && mv $@.tmp $@
$(OUT)/js-quickjs.o: $(OUT)/quickjs.c
$(OUT)/js-%.o: $(JS)/quickjs.h Makefile | $(OUT)
	$(CC) $(HARDEN) -std=gnu11 -O1 -D_GNU_SOURCE -DCONFIG_VERSION='"2025-09-13"' -I$(JS) $(EXTRA) -c $(if $(filter quickjs,$*),$(OUT),$(JS))/$*.c -o $@
$(OUT)/js: probes/js.c $(JSOBJ) | $(OUT)
	$(CC) $(HARDEN) -std=gnu11 -O1 -D_GNU_SOURCE -DCONFIG_VERSION='"2025-09-13"' -I$(JS) $(EXTRA) $^ -lm -o $@
.PHONY: sqlite js
sqlite js: %: $(OUT)/%
	$<
SRC = $(wildcard src/*.c)
OBJ = $(patsubst src/%.c,$(OUT)/%.o,$(SRC))
all: $(OUT)/morph
$(OUT)/%.o: src/%.c Makefile $(wildcard include/*.h src/*.h) | $(OUT)
	$(CC) $(MORPH_CFLAGS) -I$(OUT) -c $< -o $@
$(OUT)/fields.inc: tool_gen.go $(wildcard ../internal/configtools/*.go) | $(OUT)
	go run tool_gen.go fields > $@.tmp && mv $@.tmp $@
$(OUT)/tools.inc: tool_gen.go $(wildcard ../internal/ownertools/*.go ../internal/configtools/*.go ../internal/channelruntime/taskruntime/*.go) $(wildcard ../internal/toolschema/*.go ../tools/builtin/*.go ../agent/*.go ../internal/skillinstall/*.go ../internal/memorytools/*.go) | $(OUT)
	go run tool_gen.go > $@.tmp && mv $@.tmp $@
$(OUT)/tools.o: $(OUT)/tools.inc
$(OUT)/libmorph.a: $(OBJ)
	ar rcs $@ $^
$(OUT)/cli.inc: $(wildcard ../assets/skills/*/* ../assets/skills/*/scripts/* ../assets/config/persona/* ../cmd/mistermorph/*.go ../cmd/mistermorph/*/*.go) ../internal/codexauth/oauth.go ../internal/xaiauth/oauth.go ../internal/configdefaults/defaults.go ../agent/limits.go ../assets/credits/data.json ../internal/runtimecommands/suggestions.go ../internal/credits/credits.go ../internal/modelslibrary/library.go ../llm/model_context_windows.yaml ../llm/model_latest.yaml ../go.mod | $(OUT)
	go run -tags=morph_cli_schema ../cmd/mistermorph > $@.tmp && mv $@.tmp $@
$(OUT)/cli.o: cli.c cli.h $(OUT)/cli.inc Makefile $(wildcard include/*.h src/*.h)
	$(CC) $(MORPH_CFLAGS) -I$(OUT) -c $< -o $@
YAML ?= build/yaml-0.2.5
build/yaml-0.2.5/include/yaml.h:
	sh probes/sources.sh yaml
YOBJ = $(addprefix $(OUT)/yaml-,api.o loader.o parser.o reader.o scanner.o emitter.o dumper.o writer.o)
$(OUT)/yaml-%.o: $(YAML)/include/yaml.h Makefile | $(OUT)
	$(CC) $(HARDEN) -std=gnu23 -O2 -I$(YAML)/include -DYAML_VERSION_STRING='"0.2.5"' -DYAML_VERSION_MAJOR=0 -DYAML_VERSION_MINOR=2 -DYAML_VERSION_PATCH=5 -c $(YAML)/src/$*.c -o $@
$(OUT)/document.o: document.c cli.h $(YAML)/include/yaml.h Makefile $(wildcard include/*.h src/*.h) | $(OUT)
	$(CC) $(MORPH_CFLAGS) -I$(YAML)/include -c $< -o $@
$(OUT)/console.inc: console.html console_ui.js console_embed.py console_sw.js console.svg console.webmanifest ../web/console-nsh/lib/vendor/qrcode.js | $(OUT)
	python3 console_embed.py > $@.tmp && mv $@.tmp $@
CLI_FLAGS = -I$(JS) -I$(OUT) -I$(CHACHA)/vendor/mbedtls/include -I$(CHACHA)/m0 -DMBEDTLS_CONFIG_FILE='"tls_config.h"'
CLI = owner_tools.c $(OUT)/fields.inc image_tools.c codemode.c $(JSOBJ) vendor/musl/crypt_blowfish.c $(OUT)/document.o $(YOBJ) $(OUT)/console.inc admin.c log.c tui.c tui.h console.c console_oauth.c console_settings.c console_admin.c relay.c pair.c e2e.c websocket.c files.c benchmark.c skills.c main.c config.c server.c remote.c cli.h $(OUT)/cli.o
ifeq ($(WITH_SQLITE),1)
ZLIB ?= build/zlib-1.3.1
build/zlib-1.3.1/zlib.h:
	sh probes/sources.sh zlib
ZOBJ = $(addprefix $(OUT)/z-,adler32.o crc32.o deflate.o inflate.o inffast.o inftrees.o trees.o zutil.o)
$(OUT)/z-%.o: $(ZLIB)/zlib.h Makefile | $(OUT)
	$(CC) $(HARDEN) -std=gnu23 -O2 -DZ_SOLO -I$(ZLIB) -c $(ZLIB)/$*.c -o $@
$(OUT)/schema.inc: schema_gen.go $(foreach pkg,agentdb domainjournal memories llmstats sqlitedb statepaths stateimport,$(wildcard ../internal/$(pkg)/*.go)) | $(OUT)
	go run schema_gen.go > $@.tmp && mv $@.tmp $@
STORAGE = $(patsubst storage/%.c,$(OUT)/store-%.o,$(wildcard storage/*.c))
$(OUT)/store-%.o: storage/%.c storage/state.h $(OUT)/schema.inc $(ZLIB)/zlib.h $(SQLITE)/sqlite3.c Makefile $(wildcard include/*.h src/*.h)
	$(CC) $(MORPH_CFLAGS) -Isrc -I$(OUT) -I$(SQLITE) -I$(ZLIB) -DZ_SOLO -c $< -o $@
CLI += scheduler.c compact.c state_files.c snapshot.c settings.c sqlite.c $(STORAGE) $(ZOBJ) $(OUT)/sqlite-fts.o
CLI_FLAGS += -DMORPH_SQLITE -Isrc -I$(SQLITE)

$(OUT)/parity: tests/parity.c config.c files.c $(OUT)/document.o $(YOBJ) $(OUT)/cli.o $(STORAGE) $(ZOBJ) $(OUT)/sqlite-fts.o $(OUT)/libmorph.a $(SDK)
	$(CC) $(MORPH_CFLAGS) -Istorage -Isrc -I$(SQLITE) $^ -lm -o $@
.PHONY: parity
compare: parity
parity: $(OUT)/parity sqlite $(OUT)/morph
	MORPH_C_BIN=$(abspath $(OUT)/morph) MORPH_C_CHECK=$(abspath $<) go test -count=1 -tags=morph_c -run '^TestCParity|^TestRelayE2E|^TestToolLoopGuard|^Test(ConfigSetWalksListsByIndex|RootDefaultChatDispatch|RunPositionalTask|RunFlagDefaultsMatchConfigDefaults|ChatFlagDefaultsMatchConfigDefaults)$$' ./parity ../internal/domainjournal ../internal/memories ../agent ../cmd/mistermorph ../cmd/mistermorph/runcmd ../cmd/mistermorph/chatcmd ../cmd/mistermorph/configcmd ../internal/relaytunnel
else ifneq ($(WITH_SQLITE),0)
$(error WITH_SQLITE must be 0 or 1)
endif
CLI_LIBS = -lm $(HARDEN_LINK)
# Relink when CLI flags change.
.PHONY: $(OUT)/morph
$(OUT)/morph: pair.h websocket.h $(CLI) $(OUT)/libmorph.a $(SDK)
	$(CC) $(MORPH_CFLAGS) $(CLI_FLAGS) $(filter-out %.h %.inc,$^) $(CLI_LIBS) -o $@
# Optional Linux bundle. Keep the standalone CLI and libmorph independent of the service process.
.PHONY: full $(OUT)/full/morph $(OUT)/full/morph-services
full: $(OUT)/full/morph $(OUT)/full/morph-services
.PHONY: check-services
check-services: full
	python3 tests/services.py $(OUT)/full
$(OUT)/full/morph-services: | $(OUT)
	go build -tags=morph_services -o $@ ../cmd/mistermorph
$(OUT)/full/morph: pair.h websocket.h $(filter-out $(OUT)/cli.o,$(CLI)) cli.c $(OUT)/cli.inc $(OUT)/libmorph.a $(SDK)
	mkdir -p $(@D)
	$(CC) $(MORPH_CFLAGS) $(CLI_FLAGS) -DMORPH_SERVICES -I$(OUT) $(filter-out %.h %.inc,$^) $(CLI_LIBS) -o $@
$(OUT)/host: tests/host.c $(OUT)/libmorph.a $(SDK)
	$(CC) $(MORPH_CFLAGS) -Wno-unused-parameter $^ -o $@
build/reference: tests/reference.go
	go build -o $@ $<
.PHONY: test compare
test: all $(OUT)/host
	python3 tests/check.py $(CHACHA) $(OUT)
compare: build/reference build/mcp-server all $(OUT)/host
	python3 tests/check.py $(CHACHA) $(OUT) build/reference
sanitize:
	$(MAKE) CC=gcc OUT=build/asan$(VARIANT) EXTRA="-O0 -g -fsanitize=address,undefined -fno-sanitize-recover=all" MORPH_CFLAGS="-D_GNU_SOURCE -std=gnu23 -Iinclude -I$(CHACHA)/include -I$(CHACHA)/vendor/yyjson -pthread -g -O1 -fsanitize=address,undefined -fno-sanitize-recover=all -fno-omit-frame-pointer -no-pie" test fuzz $(if $(filter 1,$(WITH_SQLITE)),parity)

.PHONY: sdk
sdk:
	$(MAKE) -C $(CHACHA) CC=$(CC) OUT=$(abspath $(OUT))/chacha EXTRA="$(EXTRA) $(HARDEN)" sdk
$(SDK): sdk

$(OUT)/windows.inc: ../llm/model_context_windows.yaml catalog.py | $(OUT)
	python3 catalog.py $< > $@.tmp && mv $@.tmp $@
$(OUT)/context.o: $(OUT)/windows.inc
build/mcp-server: tests/mcp_server.go
	go build -o $@ $<

$(OUT)/prompt.inc: prompt_gen.go $(wildcard ../agent/prompts/* ../internal/prompttmpl/*.go) | $(OUT)
	go run prompt_gen.go > $@.tmp && mv $@.tmp $@
$(OUT)/prompt.o: $(OUT)/prompt.inc

.PHONY: live
live: all
	python3 tests/live.py $(OUT)/morph

# Optional SQLite adapter. No SQLite symbols in libmorph.a.
$(OUT)/sqlite-fts.o: $(SQLITE)/sqlite3.c Makefile | $(OUT)
	$(CC) $(HARDEN) -std=gnu23 -O1 -DSQLITE_ENABLE_FTS5 -DSQLITE_OMIT_LOAD_EXTENSION -c $< -o $@

.PHONY: fuzz soak
$(OUT)/fuzz: tests/fuzz.c $(OUT)/libmorph.a $(SDK)
	$(CC) $(MORPH_CFLAGS) -Isrc $^ -lm -o $@
fuzz: $(OUT)/fuzz
	$< $(FUZZ_ARGS)
SOAK_SECONDS ?= 300
soak: all
	MORPH_SOAK_SECONDS=$(SOAK_SECONDS) python3 tests/check.py $(CHACHA) $(OUT)
