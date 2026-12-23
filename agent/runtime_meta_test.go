package agent

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func TestCompactionPreservesMetaAcrossRepeatedCompactions(t *testing.T) {
	metaIndex := 2
	meta := llm.Message{Role: "user", Content: `{"mister_morph_meta":{"run_id":"owned"}}`}
	client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
		if strings.Contains(req.Messages[1].Content, "owned") {
			t.Fatal("runtime metadata entered checkpoint request")
		}
		return contextCompactionResult(), nil
	}}
	e := newContextCompactionEngine(client, contextCompactionTestConfig())
	st := &engineLoopState{
		messages: []llm.Message{{Role: "system", Content: "system"}, {Role: "user", Content: "old"}, meta,
			{Role: "user", Content: "task"}, {Role: "assistant", Content: "recent"}},
		metaMessageIndex: &metaIndex, fixedMessageCount: 1,
		messageBoundaries:       map[int]string{1: "old", 3: "task", 4: "recent"},
		protectedMessageIndexes: map[int]struct{}{4: {}},
		checkpointStore:         newRunLocalCheckpointStore(), agentCtx: NewContext("task", 5),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for i := 0; i < 2; i++ {
		if err := e.compactContext(context.Background(), st, i, contextCompactionDecision{CompactFullPrefix: true, OutputReserve: 4096}); err != nil {
			t.Fatal(err)
		}
		if len(st.messages) != 4 || st.metaMessageIndex == nil || *st.metaMessageIndex != 2 || st.messages[2].Content != meta.Content {
			t.Fatalf("messages/meta = %#v / %v", st.messages, st.metaMessageIndex)
		}
		if st.messageBoundaries[3] != "recent" || !messageIndexProtected(3, st.protectedMessageIndexes) {
			t.Fatalf("tail indexes lost: %#v / %#v", st.messageBoundaries, st.protectedMessageIndexes)
		}
	}
}

func TestMetaIsNotCompactionReleaseOrStandaloneSummary(t *testing.T) {
	index := 1
	messages := []llm.Message{{Role: "system", Content: "system"}, {Role: "user", Content: strings.Repeat("meta", 100)}, {Role: "user", Content: "current"}}
	blocks := buildTranscriptBlocks(messages, transcriptBlockOptions{FixedMessageCount: 1, MetaMessageIndex: &index})
	if blocks[0].EstimatedTokens != 0 {
		t.Fatal("retained meta counted as released tokens")
	}
	if _, ok := selectTranscriptPrefix(blocks, 1); ok {
		t.Fatal("meta alone is not a valid summary")
	}
}

func TestResumeStateMetaVersionAndValidation(t *testing.T) {
	index := 2
	st := resumeState{FixedMessageCount: 1, MetaMessageIndex: &index, Messages: []llm.Message{
		{Role: "system", Content: "system"}, {Role: "user", Content: "history"}, {Role: "user", Content: "meta"},
	}}
	raw, err := marshalResumeState(st)
	if err != nil {
		t.Fatal(err)
	}
	got, err := unmarshalResumeState(raw)
	if err != nil || got.Version != 2 || got.MetaMessageIndex == nil || *got.MetaMessageIndex != index {
		t.Fatalf("restore = %#v, %v", got, err)
	}
	st.MetaMessageIndex = new(int)
	// A malformed new snapshot must fail before an approval is consumed.
	st.Version = 2
	raw, _ = json.Marshal(st)
	if _, err := unmarshalResumeState(raw); err == nil {
		t.Fatal("accepted invalid meta index")
	}
	if _, err := unmarshalResumeState([]byte(`{"v":1,"fixed_message_count":2,"messages":[{"role":"system","content":"system"},{"role":"user","content":"meta"}]}`)); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryCacheBreakpointIsRequestOnly(t *testing.T) {
	for _, role := range []string{"user", "assistant"} {
		t.Run(role, func(t *testing.T) {
			index := 2
			history := llm.Message{Role: role, Content: "history", Parts: []llm.Part{
				{Type: llm.PartTypeText, Text: "history"}, {Type: llm.PartTypeImageURL, URL: "https://example.test/image.png"},
			}}
			st := &engineLoopState{metaMessageIndex: &index, messages: []llm.Message{
				{Role: "system", Content: "system"}, history, {Role: "user", Content: "meta"}, {Role: "user", Content: "current"},
			}}
			e := newContextCompactionEngine(newMockClient(), contextCompactionTestConfig())
			e.systemPromptCacheControl = &llm.CacheControl{TTL: "short"}
			req := e.mainRequest(st, nil)
			if req.Messages[1].Parts[0].CacheControl == nil || req.Messages[1].Parts[0].CacheControl.TTL != "short" {
				t.Fatal("history breakpoint missing")
			}
			if !reflect.DeepEqual(st.messages[1], history) || history.Parts[0].CacheControl != nil {
				t.Fatal("mutated source history")
			}
			if len(req.Messages[1].Parts) != 2 || req.Messages[1].Parts[1].URL != history.Parts[1].URL {
				t.Fatal("image lost")
			}
			for _, m := range req.Messages[2:] {
				for _, p := range m.Parts {
					if p.CacheControl != nil {
						t.Fatal("dynamic message marked")
					}
				}
			}
			e.systemPromptCacheControl = nil
			if !reflect.DeepEqual(e.mainRequest(st, nil).Messages, st.messages) {
				t.Fatal("caching disabled but messages changed")
			}
		})
	}
}

func TestHookCannotReplaceRuntimeMetadata(t *testing.T) {
	client := newMockClient(finalResponse("done"))
	e := New(client, tools.NewRegistry(), baseCfg(), DefaultPromptSpec(), WithHook(func(_ context.Context, _ int, _ *Context, messages *[]llm.Message) error {
		*messages = (*messages)[:1]
		return nil
	}))
	if _, _, err := e.Run(context.Background(), "task", RunOptions{}); err == nil {
		t.Fatal("accepted hook removing runtime metadata")
	}
	if len(client.allCalls()) != 0 {
		t.Fatal("sent corrupted context to model")
	}
}

func TestApprovalResumeKeepsNewAndLegacyMetaLayouts(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "legacy"}[legacy], func(t *testing.T) {
			store := newMemoryApprovalStore()
			g := approvalGuard(store, nil)
			calls := 0
			reg := tools.NewRegistry()
			reg.Register(&countingTool{name: "bash", result: "done", count: &calls})
			client := newMockClient(toolCallResponse("bash"), finalResponse("done"))
			e := New(client, reg, baseCfg(), DefaultPromptSpec(), WithGuard(g))
			pending, _, err := e.Run(context.Background(), "task", RunOptions{History: []llm.Message{{Role: "user", Content: "history"}}})
			if err != nil {
				t.Fatal(err)
			}
			id := pendingApprovalID(t, pending)
			rec, _, _ := store.Get(context.Background(), id)
			rs, err := unmarshalResumeState(rec.ResumeState)
			if err != nil {
				t.Fatal(err)
			}
			if rs.Version != 2 || rs.MetaMessageIndex == nil || *rs.MetaMessageIndex != 2 {
				t.Fatalf("new snapshot = %#v", rs)
			}
			meta := rs.Messages[2].Content
			if legacy {
				rs.Messages[1], rs.Messages[2] = rs.Messages[2], rs.Messages[1]
				rs.Version, rs.FixedMessageCount, rs.MetaMessageIndex = 1, 2, nil
				rec.ResumeState, _ = json.Marshal(rs)
				store.records[id] = rec
			}
			if err := store.Resolve(context.Background(), id, guard.ApprovalApproved, "test", ""); err != nil {
				t.Fatal(err)
			}
			if _, _, err := e.Resume(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			requests := client.allCalls()
			wantIndex := 2
			if legacy {
				wantIndex = 1
			}
			if len(requests) != 2 || requests[1].Messages[wantIndex].Content != meta || calls != 1 {
				t.Fatalf("resume changed layout or repeated tool: calls=%d requests=%#v", calls, requests)
			}
		})
	}
}

func TestRunContextGoesAfterMetaAndBeforeCurrent(t *testing.T) {
	client := newMockClient(llm.Result{Text: `{"type":"final","output":"ok"}`})
	runs := 0
	e := New(client, tools.NewRegistry(), Config{}, DefaultPromptSpec(), WithRunContext(func(_ context.Context, in RunInput) []string {
		if in.Task != "task" || len(in.History) != 1 {
			t.Errorf("run input = %+v", in)
		}
		runs++
		return []string{"[[ Saved Memories ]]\nnote", " ", "second"}
	}))
	if _, _, err := e.Run(context.Background(), "task", RunOptions{History: []llm.Message{{Role: "user", Content: "old"}}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	messages := client.allCalls()[0].Messages
	var got []string
	for _, m := range messages[1:] {
		got = append(got, m.Content)
	}
	if runs != 1 || len(got) != 5 || got[0] != "old" || !strings.Contains(got[1], "mister_morph_meta") ||
		got[2] != "[[ Saved Memories ]]\nnote" || got[3] != "second" || got[4] != "task" {
		t.Fatalf("messages after the system prompt = %q (run context called %d times)", got, runs)
	}
}

func TestAfterHistoryNotesGoAfterMetaExcludeFromCacheMarkerAndSurviveCompaction(t *testing.T) {
	client := newMockClient(llm.Result{Text: `{"type":"final","output":"ok"}`})
	e := New(
		client,
		tools.NewRegistry(),
		Config{},
		DefaultPromptSpec(),
		WithSystemPromptCacheControl(&llm.CacheControl{TTL: "short"}),
		WithRunContext(func(_ context.Context, _ RunInput) []string {
			return []string{"[[ Saved Memories ]]\nmem"}
		}),
	)
	if _, _, err := e.Run(context.Background(), "task", RunOptions{
		History:           []llm.Message{{Role: "user", Content: "old"}},
		AfterHistoryNotes: []string{"## Workspace\n/repo", "  ", "## Your role: Builder\nBuild"},
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	msgs := client.allCalls()[0].Messages
	// [0]=system, [1]=old (cache marked), [2]=meta, [3]=memories, [4]=workspace, [5]=role, [6]=task
	if len(msgs) != 7 {
		t.Fatalf("messages = %d, want 7: %#v", len(msgs), msgs)
	}
	if msgs[1].Content != "old" || len(msgs[1].Parts) != 1 || msgs[1].Parts[0].CacheControl == nil {
		t.Fatalf("history tail should hold cache marker: %#v", msgs[1])
	}
	if !strings.Contains(msgs[2].Content, "mister_morph_meta") {
		t.Fatalf("msgs[2] = %q, want meta", msgs[2].Content)
	}
	if msgs[3].Content != "[[ Saved Memories ]]\nmem" || msgs[4].Content != "## Workspace\n/repo" || msgs[5].Content != "## Your role: Builder\nBuild" || msgs[6].Content != "task" {
		t.Fatalf("unexpected post-meta ordering: %#v", msgs[3:])
	}
	for i := 2; i < len(msgs); i++ {
		for _, part := range msgs[i].Parts {
			if part.CacheControl != nil {
				t.Fatalf("post-meta message %d unexpectedly carries cache marker", i)
			}
		}
	}

	// Compaction keeps AfterHistoryNotes out of the summary and preserves them after meta.
	compactClient := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
		if strings.Contains(req.Messages[1].Content, "## Workspace") || strings.Contains(req.Messages[1].Content, "Your role: Builder") {
			t.Fatal("AfterHistoryNotes entered compaction checkpoint request")
		}
		return contextCompactionResult(), nil
	}}
	ce := newContextCompactionEngine(compactClient, contextCompactionTestConfig())
	if _, _, err := ce.Run(context.Background(), "/ctx compact", RunOptions{
		History:               []llm.Message{{Role: "user", Content: "old-1"}, {Role: "assistant", Content: "old-2"}},
		HistoryBoundaries:     []string{"b1", "b2"},
		AfterHistoryNotes:     []string{"## Workspace\n/repo", "## Your role: Builder\nBuild"},
		ContextCompactionOnly: true,
	}); err != nil {
		t.Fatalf("ContextCompactionOnly Run() error = %v", err)
	}
}

func TestRequestLayoutMarksContextMessages(t *testing.T) {
	meta := 2
	st := &engineLoopState{fixedMessageCount: 1, metaMessageIndex: &meta, contextMessageCount: 2, messages: []llm.Message{
		{Role: "system", Content: "system"}, {Role: "user", Content: "old"}, {Role: "user", Content: "meta"},
		{Role: "user", Content: "memories"}, {Role: "user", Content: "notes"}, {Role: "user", Content: "task"}, {Role: "assistant", Content: "step"},
	}}
	got := mainRequestLayout(st, llm.Request{Messages: st.messages}).MessageKinds
	want := []string{llm.MessageKindSystem, llm.MessageKindHistory, llm.MessageKindMeta, llm.MessageKindContext,
		llm.MessageKindContext, llm.MessageKindCurrent, llm.MessageKindStep}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kinds = %q, want %q", got, want)
	}
}

func TestCompactionKeepsContextMessagesWithMeta(t *testing.T) {
	metaIndex := 2
	meta := llm.Message{Role: "user", Content: `{"mister_morph_meta":{"run_id":"owned"}}`}
	note := llm.Message{Role: "user", Content: "[[ Saved Memories ]]\nprivate note"}
	client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
		if strings.Contains(req.Messages[1].Content, "private note") {
			t.Fatal("run context entered checkpoint request")
		}
		return contextCompactionResult(), nil
	}}
	e := newContextCompactionEngine(client, contextCompactionTestConfig())
	st := &engineLoopState{
		messages: []llm.Message{{Role: "system", Content: "system"}, {Role: "user", Content: "old"}, meta, note,
			{Role: "user", Content: "task"}, {Role: "assistant", Content: "recent"}},
		metaMessageIndex: &metaIndex, contextMessageCount: 1, fixedMessageCount: 1,
		messageBoundaries:       map[int]string{1: "old", 4: "task", 5: "recent"},
		protectedMessageIndexes: map[int]struct{}{5: {}},
		checkpointStore:         newRunLocalCheckpointStore(), agentCtx: NewContext("task", 5),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for i := 0; i < 2; i++ {
		if err := e.compactContext(context.Background(), st, i, contextCompactionDecision{CompactFullPrefix: true, OutputReserve: 4096}); err != nil {
			t.Fatal(err)
		}
		if len(st.messages) != 5 || *st.metaMessageIndex != 2 || st.messages[2].Content != meta.Content || st.messages[3].Content != note.Content {
			t.Fatalf("messages/meta = %#v / %v", st.messages, *st.metaMessageIndex)
		}
		if st.messageBoundaries[4] != "recent" || !messageIndexProtected(4, st.protectedMessageIndexes) {
			t.Fatalf("tail indexes lost: %#v / %#v", st.messageBoundaries, st.protectedMessageIndexes)
		}
	}
}

func TestResumeStateValidatesContextMessages(t *testing.T) {
	index := 1
	messages := []llm.Message{{Role: "system", Content: "system"}, {Role: "user", Content: "meta"}, {Role: "user", Content: "note"}, {Role: "user", Content: "task"}}
	for _, tc := range []struct {
		name  string
		count int
		meta  *int
		ok    bool
	}{
		{"none", 0, &index, true},
		{"one", 1, &index, true},
		{"past the end", 3, &index, false},
		{"without meta", 1, nil, false},
		{"negative", -1, &index, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := marshalResumeState(resumeState{FixedMessageCount: 1, MetaMessageIndex: tc.meta, ContextMessageCount: tc.count, Messages: messages})
			if err != nil {
				t.Fatal(err)
			}
			got, err := unmarshalResumeState(raw)
			if (err == nil) != tc.ok {
				t.Fatalf("unmarshalResumeState() error = %v, want ok %v", err, tc.ok)
			}
			if tc.ok && got.ContextMessageCount != tc.count {
				t.Fatalf("count = %d, want %d", got.ContextMessageCount, tc.count)
			}
		})
	}
}
