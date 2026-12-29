CC = ftlc
OUT = build/$(CC)
CHACHA ?= ../../chacha
SDK = $(OUT)/chacha/libchacha.a
MORPH_CFLAGS = -D_GNU_SOURCE -std=gnu23 -O2 -Iinclude -I$(CHACHA)/include -I$(CHACHA)/vendor/yyjson
ifeq ($(CC),gcc)
MORPH_CFLAGS += -Wall -Wextra -pthread
endif
.DEFAULT_GOAL := all
$(OUT):
	mkdir -p $@
SQLITE ?= build/sqlite-amalgamation-3500400
JS ?= build/quickjs-2025-09-13
$(OUT)/sqlite: probes/sqlite.c $(SQLITE)/sqlite3.c | $(OUT)
	$(CC) -std=gnu23 -O0 -DSQLITE_OMIT_LOAD_EXTENSION -I$(SQLITE) $^ -o $@
$(OUT)/js: probes/js.c $(addprefix $(JS)/,quickjs.c dtoa.c libregexp.c libunicode.c cutils.c) | $(OUT)
	$(CC) -std=gnu11 -O1 -D_GNU_SOURCE -DCONFIG_VERSION='"2025-09-13"' -I$(JS) $^ -lm -o $@
.PHONY: sqlite js
sqlite js: %: $(OUT)/%
	$<
SRC = $(wildcard src/*.c)
OBJ = $(patsubst src/%.c,$(OUT)/%.o,$(SRC))
all: $(OUT)/morph
$(OUT)/%.o: src/%.c include/morph.h src/internal.h | $(OUT)
	$(CC) $(MORPH_CFLAGS) -I$(OUT) -c $< -o $@
$(OUT)/libmorph.a: $(OBJ)
	ar rcs $@ $^
$(OUT)/morph: main.c $(OUT)/libmorph.a $(SDK)
	$(CC) $(MORPH_CFLAGS) $^ -o $@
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
	$(MAKE) CC=gcc OUT=build/asan EXTRA="-O0 -g -fsanitize=address,undefined -fno-sanitize-recover=all" MORPH_CFLAGS="-D_GNU_SOURCE -std=gnu23 -Iinclude -I$(CHACHA)/include -I$(CHACHA)/vendor/yyjson -pthread -g -O1 -fsanitize=address,undefined -fno-sanitize-recover=all -fno-omit-frame-pointer -no-pie" test

.PHONY: sdk
sdk:
	$(MAKE) -C $(CHACHA) CC=$(CC) OUT=$(abspath $(OUT))/chacha sdk
$(SDK): sdk

$(OUT)/windows.inc: ../llm/model_context_windows.yaml catalog.py | $(OUT)
	python3 catalog.py $< > $@.tmp && mv $@.tmp $@
$(OUT)/context.o: $(OUT)/windows.inc
$(OUT)/mcp.o $(OUT)/mcp_io.o: src/mcp.h
build/mcp-server: tests/mcp_server.go
	go build -o $@ $<
