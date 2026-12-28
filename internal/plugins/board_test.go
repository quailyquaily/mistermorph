package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pluginjs/jsvm"
)

func boardRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "board"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// installBoard installs plugins/board, linked in place, into a store of its own.
func installBoard(t *testing.T) (*Store, *Plugin) {
	t.Helper()
	store := NewStore(t.TempDir())
	rec, err := store.Install(context.Background(), InstallOptions{Source: boardRoot(t)})
	if err != nil {
		t.Fatalf("Install(plugins/board): %v", err)
	}
	p, err := store.Load(rec)
	if err != nil {
		t.Fatalf("Load(board): %v", err)
	}
	return store, p
}

// boardState is the part of the board's state.json the tests read.
type boardState struct {
	Boards []struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		WorkspaceDir string `json:"workspace_dir"`
		Parallel     int    `json:"parallel"`
		Worktree     bool   `json:"worktree"`
		Sync         struct {
			Hash  string `json:"hash"`
			Seen  string `json:"seen"`
			Error string `json:"error"`
		} `json:"sync"`
		Issues struct {
			Error string `json:"error"`
		} `json:"issues"`
		Cards []boardCard `json:"cards"`
	} `json:"boards"`
	Outbox struct {
		Order string                     `json:"order"`
		Jobs  map[string]json.RawMessage `json:"jobs"`
	} `json:"outbox"`
	Service struct {
		Error string `json:"error"`
	} `json:"service"`
}

type boardCard struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Column      string `json:"column"`
	SessionID   string `json:"session_id"`
	TopicID     string `json:"topic_id"`
	WorktreeDir string `json:"worktree_dir"`
	NeedsYou    bool   `json:"needs_you"`
	AskSummary  string `json:"ask_summary"`
	LastReply   string `json:"last_reply"`
	Error       string `json:"error"`
	Followup    string `json:"followup"`
	Issue       *struct {
		Provider   string `json:"provider"`
		Repo       string `json:"repo"`
		Number     int    `json:"number"`
		Closed     bool   `json:"closed"`
		Failed     bool   `json:"close_failed"`
		CloseError string `json:"close_error"`
	} `json:"issue"`
}

func (s boardState) card(title string) *boardCard {
	for _, b := range s.Boards {
		for i := range b.Cards {
			if b.Cards[i].Title == title {
				return &b.Cards[i]
			}
		}
	}
	return nil
}

func readBoardState(t *testing.T, p *Plugin) boardState {
	t.Helper()
	var st boardState
	raw, err := os.ReadFile(p.canvasStatePath())
	if err != nil {
		if os.IsNotExist(err) {
			return st
		}
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("state.json does not read: %v\n%s", err, raw)
	}
	return st
}

func waitBoard(t *testing.T, p *Plugin, what string, within time.Duration, ok func(boardState) bool) boardState {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		st := readBoardState(t, p)
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			raw, _ := os.ReadFile(p.canvasStatePath())
			t.Fatalf("timed out waiting for %s; state: %s", what, raw)
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func TestBoardPluginValidatesAndLoads(t *testing.T) {
	root := boardRoot(t)
	report := Validate(root)
	if !report.OK() || len(report.Notes) != 0 {
		t.Fatalf("Validate(plugins/board) problems=%v notes=%v", report.Problems, report.Notes)
	}
	_, p := installBoard(t)
	if !p.HasCapability(CapabilityWorkspace) || !p.HasCapability(CapabilityOrchestration) {
		t.Fatalf("capabilities = %v", p.Capabilities)
	}
	if p.Service == nil || p.Service.Entry != "service.js" {
		t.Fatalf("service = %+v", p.Service)
	}
	if p.Tools == nil || p.Tools.Entry != "tools.js" || !p.Tools.OnDemand {
		t.Fatalf("tools = %+v (problem %q)", p.Tools, p.ToolsProblem)
	}
	if p.Canvas == nil || p.Canvas.Surface != "both" || !p.Canvas.StartExpanded {
		t.Fatalf("canvas = %+v (problem %q)", p.Canvas, p.CanvasProblem)
	}
	// What needs a program is one command; every other action of the page is the JS module.
	kinds := map[string]string{}
	for _, action := range p.Canvas.Actions {
		switch {
		case action.Command != "":
			kinds[action.Name] = "command"
		case action.Entry != "":
			kinds[action.Name] = "js"
		default:
			kinds[action.Name] = "task"
		}
		if confirm := action.Name == "board_delete" || action.Name == "card_delete" || action.Name == "worktree_cleanup"; action.Confirm != confirm {
			t.Errorf("action %s confirm = %v", action.Name, action.Confirm)
		}
	}
	want := map[string]string{
		"board_save": "js", "board_delete": "js", "card_save": "js", "card_move": "js", "card_delete": "js",
		"card_followup": "js", "issue_sync": "js", "project_sync": "js", "worktree_cleanup": "js", "ingest": "js",
		"flush": "command",
	}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("canvas actions = %v", kinds)
	}
	// Every file the plugin is made of is in `files`, so an install from a manifest URL gets it.
	var manifest struct {
		Files []string `json:"files"`
	}
	raw, err := os.ReadFile(filepath.Join(root, NativeManifest))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	var onDisk []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".morph-plugin" || rel == "tests" {
				return filepath.SkipDir
			}
			return nil
		}
		onDisk = append(onDisk, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(onDisk)
	listed := append([]string(nil), manifest.Files...)
	sort.Strings(listed)
	if !reflect.DeepEqual(onDisk, listed) {
		t.Fatalf("files on disk %v\nfiles listed %v", onDisk, listed)
	}
	// The page is one file with nothing to fetch: the Canvas sandbox loads no sibling file.
	page, err := os.ReadFile(filepath.Join(root, "canvas", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"<script src", "<link", "fetch(", "http://", "https://"} {
		if bytes.Contains(page, []byte(banned)) {
			t.Errorf("canvas/index.html contains %q", banned)
		}
	}
}

// The rules of the board are tested in JavaScript, in the runtime the plugin runs in:
// plugins/board/tests/board_test.js imports lib/board.js and answers what failed.
func TestBoardModelUnitTests(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	host, err := jsvm.Start(ctx, jsvm.Options{
		PluginName:      "board",
		PluginRoot:      boardRoot(t),
		DataDir:         t.TempDir(),
		Entry:           "tests/board_test.js",
		RequiredHook:    "runTests",
		StateFile:       "unit_state.json",
		CanvasStatePath: filepath.Join(t.TempDir(), CanvasStateFile),
	})
	if err != nil {
		t.Fatalf("load tests/board_test.js: %v", err)
	}
	defer host.Close()
	var result struct {
		Count    int      `json:"count"`
		Failures []string `json:"failures"`
	}
	if err := host.CallHook(ctx, "runTests", map[string]any{}, &result); err != nil {
		t.Fatalf("runTests: %v", err)
	}
	if result.Count < 150 {
		t.Fatalf("only %d checks ran", result.Count)
	}
	for _, failure := range result.Failures {
		t.Error(failure)
	}
}

// fakeTopics stands in for the Console runtime behind host.topics.
type fakeTopics struct {
	mu       sync.Mutex
	created  []map[string]any
	sent     []map[string]any
	sessions map[string]map[string]any
}

func (f *fakeTopics) handle(_ context.Context, op string, raw json.RawMessage) (any, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var req map[string]any
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, 400, err
	}
	switch op {
	case "create":
		f.created = append(f.created, req)
		id := fmt.Sprintf("t%d", len(f.created))
		f.sessions["console:"+id] = map[string]any{"exists": true, "state": "running"}
		return map[string]any{"topic_id": id, "session_id": "console:" + id}, 0, nil
	case "status":
		out := map[string]any{}
		for _, key := range req["sessions"].([]any) {
			if st, ok := f.sessions[key.(string)]; ok {
				out[key.(string)] = st
			} else {
				out[key.(string)] = map[string]any{"exists": false}
			}
		}
		return map[string]any{"sessions": out}, 0, nil
	case "send":
		f.sent = append(f.sent, req)
		f.sessions[req["session_id"].(string)] = map[string]any{"exists": true, "state": "running"}
		return map[string]any{"delivered": true, "session_id": req["session_id"]}, 0, nil
	}
	return nil, 400, fmt.Errorf("unexpected topics operation %q", op)
}

func (f *fakeTopics) set(session string, st map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[session] = st
}

// The three modules as the runtime runs them, on one state: the model's tools add a card, the
// service starts and settles it, and the page's actions move it on.
func TestBoardServiceToolsAndPageShareOneState(t *testing.T) {
	store, p := installBoard(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workspace := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	start := func(entry, required, stateFile string, topics func(context.Context, string, json.RawMessage) (any, int, error)) *jsvm.Host {
		t.Helper()
		host, err := jsvm.Start(ctx, jsvm.Options{
			PluginName:        p.Name,
			PluginRoot:        p.Root,
			DataDir:           p.DataDir,
			Entry:             entry,
			RequiredHook:      required,
			StateFile:         stateFile,
			CanvasStatePath:   p.canvasStatePath(),
			CanvasSeedPath:    p.canvasSeedPath(),
			OrchestrationFunc: topics,
		})
		if err != nil {
			t.Fatalf("start %s: %v", entry, err)
		}
		t.Cleanup(host.Close)
		return host
	}

	tools := start("tools.js", "execute", "tools_state.json", nil)
	var declared []struct {
		Name string `json:"name"`
	}
	if err := tools.ReadExport(ctx, "tools", &declared); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range declared {
		names = append(names, d.Name)
	}
	if want := []string{"board_list", "board_show", "board_add_card", "board_move_card", "board_send_followup"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("tools = %v", names)
	}
	tool := func(name string, args map[string]any) (string, error) {
		raw, err := tools.CallHookRaw(ctx, "execute", map[string]any{"name": name, "args": args, "session_id": "s", "cwd": workspace})
		return string(raw), err
	}
	if out, err := tool("board_list", map[string]any{}); err != nil || !strings.Contains(out, `"boards":[]`) {
		t.Fatalf("board_list on nothing = %s, %v", out, err)
	}
	if _, err := tool("board_move_card", map[string]any{"card_id": "c_none", "column": "done"}); err == nil || !strings.Contains(err.Error(), "no card") {
		t.Fatalf("moving a card that is not there: %v", err)
	}

	// The model adds a card: with no board yet, one is made for the workspace the call runs in.
	out, err := tool("board_add_card", map[string]any{"title": "Fix the login page", "body": "The button does nothing."})
	if err != nil || !strings.Contains(out, `"column":"todo"`) {
		t.Fatalf("board_add_card = %s, %v", out, err)
	}
	st := readBoardState(t, p)
	if len(st.Boards) != 1 || st.Boards[0].Name != "alpha" || st.Boards[0].WorkspaceDir != workspace || st.Boards[0].Parallel != 3 {
		t.Fatalf("board made by the tool = %+v", st.Boards)
	}

	// The service starts it within its slots: no model, no tool call.
	topics := &fakeTopics{sessions: map[string]map[string]any{}}
	service := start("service.js", "run", "service_state.json", topics.handle)
	served := make(chan error, 1)
	go func() { served <- service.RunService(ctx, nil) }()

	st = waitBoard(t, p, "the card's conversation", 5*time.Second, func(s boardState) bool {
		c := s.card("Fix the login page")
		return c != nil && c.SessionID != ""
	})
	card := st.card("Fix the login page")
	if card.Column != "doing" || card.SessionID != "console:t1" || card.TopicID != "t1" {
		t.Fatalf("started card = %+v", card)
	}
	topics.mu.Lock()
	created := topics.created[0]
	topics.mu.Unlock()
	task, _ := created["task"].(string)
	if created["workspace"] != workspace || created["title"] != "Fix the login page" || created["worktree"] != nil {
		t.Fatalf("create request = %v", created)
	}
	for _, part := range []string{"Fix the login page\n\nThe button does nothing.\n\n---\n[Board context]\n", "Board: alpha (", "Card: " + card.ID, "$plugin_board__board_move_card", "$plugin_board__board_send_followup"} {
		if !strings.Contains(task, part) {
			t.Fatalf("task lacks %q:\n%s", part, task)
		}
	}

	// A conversation that waits for its owner keeps the card in doing, flagged.
	topics.set("console:t1", map[string]any{"exists": true, "state": "waiting", "waiting_kind": "approval", "ask_summary": "Run the migration?"})
	st = waitBoard(t, p, "needs_you", 5*time.Second, func(s boardState) bool { return s.card("Fix the login page").NeedsYou })
	if c := st.card("Fix the login page"); c.Column != "doing" || c.AskSummary != "Run the migration?" {
		t.Fatalf("waiting card = %+v", c)
	}
	if out, err := tool("board_show", map[string]any{"card_id": card.ID}); err != nil || !strings.Contains(out, `"needs_you":true`) || !strings.Contains(out, "Run the migration?") {
		t.Fatalf("board_show = %s, %v", out, err)
	}

	// Done, and settled for four seconds: review, with the last reply. Not sooner.
	settled := time.Now()
	topics.set("console:t1", map[string]any{"exists": true, "state": "done", "settled_at": settled.UTC().Format(time.RFC3339Nano), "last_reply": "Fixed: the handler was never bound."})
	time.Sleep(2 * time.Second)
	if c := readBoardState(t, p).card("Fix the login page"); c.Column != "doing" || c.NeedsYou {
		t.Fatalf("two seconds after it finished the card = %+v", c)
	}
	st = waitBoard(t, p, "review", 8*time.Second, func(s boardState) bool { return s.card("Fix the login page").Column == "review" })
	if since := time.Since(settled); since < 4*time.Second {
		t.Fatalf("moved to review %v after the session settled", since)
	}
	if c := st.card("Fix the login page"); c.LastReply != "Fixed: the handler was never bound." {
		t.Fatalf("review card = %+v", c)
	}

	// A follow-up, by the model's tool: back to doing, and sent by the service.
	if out, err := tool("board_send_followup", map[string]any{"card_id": card.ID, "text": "Add a test for it."}); err != nil || !strings.Contains(out, `"queued":true`) {
		t.Fatalf("board_send_followup = %s, %v", out, err)
	}
	waitBoard(t, p, "the follow-up to be sent", 5*time.Second, func(s boardState) bool {
		c := s.card("Fix the login page")
		topics.mu.Lock()
		defer topics.mu.Unlock()
		return c.Column == "doing" && c.Followup == "" && len(topics.sent) == 1
	})
	topics.mu.Lock()
	sent := topics.sent[0]
	topics.mu.Unlock()
	if sent["session_id"] != "console:t1" || sent["text"] != "Add a test for it." {
		t.Fatalf("sent = %v", sent)
	}

	// The page's actions change the same state: done is the owner's to set.
	action := func(name string, args map[string]any) error {
		raw, _ := json.Marshal(args)
		_, err := store.CanvasAction(ctx, CanvasActionRequest{Name: "board", Action: name, Args: raw}, nil)
		return err
	}
	if err := action("card_move", map[string]any{"card_id": card.ID, "column": "done"}); err != nil {
		t.Fatal(err)
	}
	if err := action("card_save", map[string]any{"board_id": st.Boards[0].ID, "title": "Write the changelog"}); err != nil {
		t.Fatal(err)
	}
	st = waitBoard(t, p, "the next card to start", 5*time.Second, func(s boardState) bool {
		c := s.card("Write the changelog")
		return c != nil && c.SessionID == "console:t2"
	})
	if c := st.card("Fix the login page"); c.Column != "done" {
		t.Fatalf("the done card = %+v", c)
	}
	if err := action("card_move", map[string]any{"card_id": "c_none", "column": "done"}); err == nil || !strings.Contains(err.Error(), "no card") {
		t.Fatalf("a failing action = %v", err)
	}
	if err := action("card_move", map[string]any{"card_id": card.ID, "column": "later"}); err == nil {
		t.Fatal("an action outside its schema was accepted")
	}

	cancel()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("the service did not stop")
	}
}

// boardScript is the page's side of the script: its JS actions, and the `flush` command action
// that runs scripts/board.sh.
type boardScript struct {
	t     *testing.T
	store *Store
	p     *Plugin
}

func (b boardScript) act(name string, args map[string]any) error {
	raw, _ := json.Marshal(args)
	_, err := b.store.CanvasAction(context.Background(), CanvasActionRequest{Name: "board", Action: name, Args: raw}, nil)
	return err
}

func (b boardScript) must(name string, args map[string]any) {
	b.t.Helper()
	if err := b.act(name, args); err != nil {
		b.t.Fatalf("%s %v: %v", name, args, err)
	}
}

// sync is what the page does when the outbox is not empty: flush, then read the answers.
func (b boardScript) sync() boardState {
	b.t.Helper()
	b.must("flush", map[string]any{})
	b.must("ingest", map[string]any{})
	return readBoardState(b.t, b.p)
}

func newBoardScript(t *testing.T) boardScript {
	t.Helper()
	if !hasBash() {
		t.Skip("bash is not installed")
	}
	withShowcaseHelperBin(t)
	store, p := installBoard(t)
	return boardScript{t: t, store: store, p: p}
}

func TestBoardSharesItsCardsInTheProject(t *testing.T) {
	b := newBoardScript(t)
	workspace := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(workspace, ".mistermorph", "boards.json")

	b.must("board_save", map[string]any{"name": "Alpha", "workspace_dir": workspace, "parallel": 0, "pause_hours": "01:00-02:00", "coder": "codex"})
	st := readBoardState(t, b.p)
	boardID := st.Boards[0].ID
	b.must("card_save", map[string]any{"board_id": boardID, "title": "Fix the login page", "body": "The button does nothing."})
	b.sync()
	if _, err := os.Stat(shared); !os.IsNotExist(err) {
		t.Fatalf("a board that is not shared wrote %s (%v)", shared, err)
	}

	b.must("board_save", map[string]any{"id": boardID, "project_sync": true})
	st = b.sync()
	raw, err := os.ReadFile(shared)
	if err != nil {
		t.Fatalf("the shared file was not written: %v", err)
	}
	if st.Outbox.Order != "" || st.Boards[0].Sync.Hash == "" || st.Boards[0].Sync.Error != "" {
		t.Fatalf("after the write: outbox %q, sync %+v", st.Outbox.Order, st.Boards[0].Sync)
	}
	// Only what the team shares is in it, with sorted keys and a final newline.
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("the shared file is not JSON: %v\n%s", err, raw)
	}
	boards := doc["boards"].([]any)
	first := boards[0].(map[string]any)
	card := first["cards"].([]any)[0].(map[string]any)
	var boardKeys, cardKeys []string
	for k := range first {
		boardKeys = append(boardKeys, k)
	}
	for k := range card {
		cardKeys = append(cardKeys, k)
	}
	sort.Strings(boardKeys)
	sort.Strings(cardKeys)
	if !reflect.DeepEqual(boardKeys, []string{"cards", "id", "name"}) {
		t.Fatalf("board fields in the shared file = %v", boardKeys)
	}
	if want := []string{"body", "coder", "column", "created_at", "id", "model_profile", "order", "title", "updated_at"}; !reflect.DeepEqual(cardKeys, want) {
		t.Fatalf("card fields in the shared file = %v", cardKeys)
	}
	for _, local := range []string{workspace, "parallel", "pause", "01:00", "codex\",\n      \"id\": \"b_", "history", "topic_id"} {
		if bytes.Contains(raw, []byte(local)) {
			t.Fatalf("the shared file holds %q:\n%s", local, raw)
		}
	}
	if !bytes.HasPrefix(raw, []byte("{\n  \"boards\": [\n")) || !bytes.HasSuffix(raw, []byte("\n}\n")) {
		t.Fatalf("the shared file's layout:\n%s", raw)
	}
	entries, _ := os.ReadDir(filepath.Dir(shared))
	if len(entries) != 1 {
		t.Fatalf("files left beside the shared file: %v", entries)
	}

	// Nothing to write: the file is not touched.
	stamp := time.Now().Add(-time.Hour)
	if err := os.Chtimes(shared, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	b.must("board_save", map[string]any{"id": boardID, "parallel": 5}) // a machine-local change
	b.sync()
	if info, _ := os.Stat(shared); !info.ModTime().Equal(stamp) {
		t.Fatal("the shared file was written again for a change that is not shared")
	}

	// A teammate's change (a git pull) is read in before the file is written.
	theirs := append([]any{}, first["cards"].([]any)...)
	theirs = append(theirs, map[string]any{
		"id": "c_team", "title": "Review the copy", "body": "", "column": "todo", "order": 50, "coder": "", "model_profile": "",
		"created_at": "2026-01-01T00:00:00.000Z", "updated_at": "2026-01-01T00:00:00.000Z",
	})
	first["cards"] = theirs
	pulled, _ := json.MarshalIndent(doc, "", "    ")
	if err := os.WriteFile(shared, pulled, 0o644); err != nil {
		t.Fatal(err)
	}
	b.must("card_save", map[string]any{"board_id": boardID, "title": "Write the changelog"})
	st = b.sync()
	if after, _ := os.ReadFile(shared); !bytes.Equal(after, pulled) {
		t.Fatalf("a file changed by someone else was written over before it was read:\n%s", after)
	}
	if st.card("Review the copy") == nil || st.card("Write the changelog") == nil {
		t.Fatalf("after reading the teammate's file the cards are %+v", st.Boards[0].Cards)
	}
	st = b.sync()
	merged, _ := os.ReadFile(shared)
	for _, title := range []string{"Review the copy", "Write the changelog", "Fix the login page"} {
		if !bytes.Contains(merged, []byte(title)) {
			t.Fatalf("the merged file lacks %q:\n%s", title, merged)
		}
	}
	if st.Outbox.Order != "" {
		t.Fatalf("outbox after the merge = %q", st.Outbox.Order)
	}

	// A file with a merge conflict in it, or one that is not JSON, is left untouched.
	for name, broken := range map[string]string{
		"conflict": "<<<<<<< HEAD\n" + string(merged) + "=======\n{}\n>>>>>>> theirs\n",
		"not JSON": "{ \"boards\": [ \n",
		"trailing": string(merged) + "}\n",
	} {
		if err := os.WriteFile(shared, []byte(broken), 0o644); err != nil {
			t.Fatal(err)
		}
		b.must("card_save", map[string]any{"board_id": boardID, "title": "Card after " + name})
		st = b.sync()
		if after, _ := os.ReadFile(shared); string(after) != broken {
			t.Fatalf("%s: the malformed file was changed:\n%s", name, after)
		}
		if !strings.Contains(st.Boards[0].Sync.Error, "left untouched") {
			t.Fatalf("%s: sync error = %q", name, st.Boards[0].Sync.Error)
		}
		if st.Outbox.Order != "" {
			t.Fatalf("%s: the write is still asked for: %q", name, st.Outbox.Order)
		}
		st = b.sync()
		if after, _ := os.ReadFile(shared); string(after) != broken {
			t.Fatalf("%s: the malformed file was changed by a later flush", name)
		}
	}
	// A file that is JSON and still no boards file is never read in and never written over: the
	// script refuses what it can see, the board the rest, and state.json stays whole.
	alphaCards := func(st boardState) []string {
		var titles []string
		for _, board := range st.Boards {
			if board.ID == boardID {
				for _, c := range board.Cards {
					titles = append(titles, c.Title+"/"+c.Column)
				}
			}
		}
		sort.Strings(titles)
		return titles
	}
	for _, tc := range []struct{ name, broken, wantError string }{
		{"a text", `"{\"boards\":[]}"`, "left untouched"},
		{"a text that opens like an object", `"{boards"`, "left untouched"},
		{"a list", `[{"id":"` + boardID + `","cards":[]}]`, "left untouched"},
		{"more members behind the object", `{"boards":[]},"v":"{\"job\":1"`, "left untouched"},
		{"boards null", `{"version":1,"boards":null}`, "no boards list"},
		{"boards an object", `{"version":1,"boards":{}}`, "no boards list"},
		{"boards a text", `{"version":1,"boards":"[]"}`, "no boards list"},
		{"cards null", `{"version":1,"boards":[{"id":"` + boardID + `","name":"Alpha","cards":null}]}`, "board 1 has no cards list"},
		{"no cards", "{\n  \"boards\": [\n    {\"id\": \"" + boardID + "\", \"name\": \"Alpha\"}\n  ]\n}\n", "board 1 has no cards list"},
		{"cards an object", `{"boards":[{"id":"` + boardID + `","cards":{}}]}`, "board 1 has no cards list"},
		{"a board that is no object", `{"boards":["` + boardID + `"]}`, "board 1 is not an object"},
		{"a card that is no object", `{"boards":[{"id":"` + boardID + `","cards":["c_team"]}]}`, "card 1 of board 1 is not an object"},
		{"a card with no valid id", `{"boards":[{"id":"` + boardID + `","cards":[{"id":"../x","title":"t"}]}]}`, "card 1 of board 1 has no valid id"},
		{"a broken board behind a good one", `{"boards":[{"id":"` + boardID + `","cards":[]},{"id":"b_other","cards":null}]}`, "board 2 has no cards list"},
		// An id is one thing in the whole file: the second card of that id would be left out, and
		// gone with the next write.
		{"a card in two boards", `{"version":1,"boards":[{"id":"` + boardID + `","name":"Alpha","cards":[{"id":"c_dup","title":"Dup of Alpha"}]},{"id":"b_other","name":"Other","cards":[{"id":"c_dup","title":"Dup of Other"}]}]}`, "has the card c_dup twice"},
		{"an id for a board and a card", `{"boards":[{"id":"` + boardID + `","cards":[{"id":"b_other","title":"t"}]},{"id":"b_other","cards":[]}]}`, "for a board and for a card"},
	} {
		beforeState := readBoardState(t, b.p)
		seenBefore := beforeState.Boards[0].Sync.Seen
		before := alphaCards(beforeState)
		if len(before) < 4 {
			t.Fatalf("%s: the board has only %v", tc.name, before)
		}
		if err := os.WriteFile(shared, []byte(tc.broken), 0o644); err != nil {
			t.Fatal(err)
		}
		b.must("card_save", map[string]any{"board_id": boardID, "title": "Card after " + tc.name})
		for round := 1; round <= 2; round++ {
			b.must("flush", map[string]any{})
			if raw, _ := os.ReadFile(b.p.canvasStatePath()); !json.Valid(raw) {
				t.Fatalf("%s: the script left a state that is not JSON:\n%s", tc.name, raw)
			}
			b.must("ingest", map[string]any{})
			st = readBoardState(t, b.p)
			if after, _ := os.ReadFile(shared); string(after) != tc.broken {
				t.Fatalf("%s, flush %d: the file was changed:\n%s", tc.name, round, after)
			}
			if got, want := alphaCards(st), append(append([]string{}, before...), "Card after "+tc.name+"/todo"); !reflect.DeepEqual(got, sortedCopy(want)) {
				t.Fatalf("%s, flush %d: the cards are %v, want %v", tc.name, round, got, sortedCopy(want))
			}
			if len(st.Boards) != 1 {
				t.Fatalf("%s: boards arrived from a refused file: %+v", tc.name, st.Boards)
			}
			if st.Boards[0].Sync.Seen != seenBefore || seenBefore == "" {
				t.Fatalf("%s, flush %d: the refused file counts as seen: %q, before %q", tc.name, round, st.Boards[0].Sync.Seen, seenBefore)
			}
			if !strings.Contains(st.Boards[0].Sync.Error, tc.wantError) || !strings.Contains(st.Boards[0].Sync.Error, "left ") {
				t.Fatalf("%s: sync error = %q", tc.name, st.Boards[0].Sync.Error)
			}
			if st.Outbox.Order != "" {
				t.Fatalf("%s: the write is still asked for: %q", tc.name, st.Outbox.Order)
			}
		}
	}
	// Fixed by its owner, and asked for again: written.
	if err := os.WriteFile(shared, merged, 0o644); err != nil {
		t.Fatal(err)
	}
	b.must("project_sync", map[string]any{"board_id": boardID})
	b.sync() // reads the fixed file in
	st = b.sync()
	fixed, _ := os.ReadFile(shared)
	if !json.Valid(fixed) || !bytes.Contains(fixed, []byte("Card after conflict")) || !bytes.Contains(fixed, []byte("Card after cards null")) || !bytes.Contains(fixed, []byte("Review the copy")) || st.Boards[0].Sync.Error != "" || st.Outbox.Order != "" {
		t.Fatalf("after the fix: error %q, outbox %q, file:\n%s", st.Boards[0].Sync.Error, st.Outbox.Order, fixed)
	}

	// A workspace that is gone is an error on the board, not a failure of the action.
	b.must("board_save", map[string]any{"id": boardID, "workspace_dir": filepath.Join(workspace, "nowhere")})
	st = b.sync()
	if !strings.Contains(st.Boards[0].Sync.Error, "is not there") {
		t.Fatalf("sync error for a missing workspace = %q", st.Boards[0].Sync.Error)
	}
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

// fakeCLI puts a stand-in for gh or tea first on PATH: it writes down how it was called, and
// answers `list` with the file <name>.list.json beside it, `repo view` with the file <name>.repo
// (failing without one) and anything else with success. A file named `fail` beside it makes it
// fail with that file's text.
func fakeCLI(t *testing.T, dir, name string) {
	t.Helper()
	script := `#!/usr/bin/env bash
here="$(cd "$(dirname "$0")" && pwd)"
printf '%s|%s\n' "$PWD" "$*" >>"$here/` + name + `.log"
if [ -f "$here/fail" ]; then cat "$here/fail" >&2; exit 1; fi
case " $* " in
  *" repo view "*)
    if [ ! -f "$here/` + name + `.repo" ]; then echo "no git remotes found" >&2; exit 1; fi
    cat "$here/` + name + `.repo" ;;
  *" list "*) cat "$here/` + name + `.list.json" ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestBoardImportsAndClosesIssues(t *testing.T) {
	b := newBoardScript(t)
	workspace := filepath.Join(t.TempDir(), "alpha")
	bin := t.TempDir()
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeCLI(t, bin, "gh")
	fakeCLI(t, bin, "tea")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	calls := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(bin, name+".log"))
		return string(raw)
	}

	b.must("board_save", map[string]any{"name": "Alpha", "workspace_dir": workspace, "parallel": 0, "issues_provider": "gh", "issues_label": "agent ready"})
	boardID := readBoardState(t, b.p).Boards[0].ID
	write("gh.list.json", `[{"number":7,"title":"Crash on \"start\"","body":"Steps:\n1. open — 起動","url":"https://github.com/me/alpha/issues/7"},
 {"number":9,"title":"Typo","body":"","url":"https://github.com/me/alpha/issues/9"}]`)

	// The board names no repository: the script asks gh which one the folder is of before it
	// lists anything. Without an answer nothing is listed and no card is made.
	for name, answer := range map[string]string{"no answer": "", "an answer that is no repository": "Welcome to gh!\n", "an answer that is no name": "https://github.com/\n"} {
		if answer == "" {
			os.Remove(filepath.Join(bin, "gh.repo"))
		} else {
			write("gh.repo", answer)
		}
		b.must("issue_sync", map[string]any{"board_id": boardID})
		st := b.sync()
		if len(st.Boards[0].Cards) != 0 || !strings.Contains(st.Boards[0].Issues.Error, "Could not tell which repository") || st.Outbox.Order != "" {
			t.Fatalf("%s: cards %+v, error %q, outbox %q", name, st.Boards[0].Cards, st.Boards[0].Issues.Error, st.Outbox.Order)
		}
		if got := calls("gh"); strings.Contains(got, "issue list") || !strings.Contains(got, workspace+"|repo view --json url --jq .url") {
			t.Fatalf("%s: gh was called as:\n%s", name, got)
		}
	}

	write("gh.repo", "https://github.com/me/alpha\n")
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st := b.sync()
	seven := st.card(`#7 Crash on "start"`)
	if seven == nil || st.card("#9 Typo") == nil || seven.Column != "todo" || seven.Issue == nil || seven.Issue.Number != 7 || seven.Issue.Provider != "gh" {
		t.Fatalf("imported cards = %+v", st.Boards[0].Cards)
	}
	if seven.Issue.Repo != "me/alpha" || st.Boards[0].Issues.Error != "" {
		t.Fatalf("the card's repository = %q, want the one gh named; error %q", seven.Issue.Repo, st.Boards[0].Issues.Error)
	}
	if !strings.Contains(seven.Body, "1. open — 起動") || !strings.Contains(seven.Body, "https://github.com/me/alpha/issues/7") {
		t.Fatalf("imported body = %q", seven.Body)
	}
	// The list is read from the repository by its name, not from wherever the folder points.
	if got := calls("gh"); !strings.Contains(got, workspace+"|issue list --state open --limit 50 --json number,title,body,url") || !strings.Contains(got, "--label agent ready --repo me/alpha\n") {
		t.Fatalf("gh was called as:\n%s", got)
	}
	if st.Outbox.Order != "" {
		t.Fatalf("outbox after the import = %q", st.Outbox.Order)
	}

	// Importing again adds nothing.
	b.must("issue_sync", map[string]any{"board_id": boardID})
	if st = b.sync(); len(st.Boards[0].Cards) != 2 {
		t.Fatalf("a second import left %d cards", len(st.Boards[0].Cards))
	}

	// The board moves to another folder, of another repository: the same number there is another
	// issue, and the cards keep the repository they came from.
	elsewhere := filepath.Join(t.TempDir(), "beta")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	b.must("board_save", map[string]any{"id": boardID, "workspace_dir": elsewhere})
	write("gh.repo", "https://github.com/me/beta\n")
	write("gh.list.json", `[{"number":7,"title":"Seven of beta","body":"","url":"https://github.com/me/beta/issues/7"}]`)
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st = b.sync()
	other := st.card("#7 Seven of beta")
	if other == nil || other.Issue.Repo != "me/beta" || len(st.Boards[0].Cards) != 3 || st.card(`#7 Crash on "start"`).Issue.Repo != "me/alpha" {
		t.Fatalf("after the import from another folder: error %q, cards %+v", st.Boards[0].Issues.Error, st.Boards[0].Cards)
	}
	if got := calls("gh"); !strings.Contains(got, elsewhere+"|issue list") || !strings.Contains(got, "--repo me/beta\n") {
		t.Fatalf("gh was called as:\n%s", got)
	}
	b.must("issue_sync", map[string]any{"board_id": boardID})
	if st = b.sync(); len(st.Boards[0].Cards) != 3 {
		t.Fatalf("a second import from the other folder left %d cards", len(st.Boards[0].Cards))
	}
	// Away from github.com the host is part of the name, so that the name alone finds the issue.
	write("gh.repo", "https://GHE.example.com/me/alpha/\n")
	write("gh.list.json", `[{"number":7,"title":"Seven of GHE","body":"","url":"https://ghe.example.com/me/alpha/issues/7"}]`)
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st = b.sync()
	if c := st.card("#7 Seven of GHE"); c == nil || c.Issue.Repo != "GHE.example.com/me/alpha" || !strings.Contains(calls("gh"), "--repo GHE.example.com/me/alpha\n") {
		t.Fatalf("after the import from another host: error %q, cards %+v, gh:\n%s", st.Boards[0].Issues.Error, st.Boards[0].Cards, calls("gh"))
	}
	b.must("card_delete", map[string]any{"card_id": st.card("#7 Seven of GHE").ID})
	write("gh.repo", "https://github.com/me/beta\n")

	// The board reads another repository from now on, too; the cards keep the one they came from.
	b.must("board_save", map[string]any{"id": boardID, "issues_repo": "other/repo"})
	if c := readBoardState(t, b.p).card(`#7 Crash on "start"`); c.Issue.Repo != "me/alpha" {
		t.Fatalf("the card's repository after the board's changed = %q", c.Issue.Repo)
	}

	// Done closes the issue; nothing else does. It is closed in its own repository, by name, from
	// the folder the board has now.
	b.must("card_move", map[string]any{"card_id": seven.ID, "column": "review"})
	b.sync()
	if strings.Contains(calls("gh"), "issue close") {
		t.Fatalf("an issue was closed before its card was done:\n%s", calls("gh"))
	}
	b.must("card_move", map[string]any{"card_id": seven.ID, "column": "done"})
	st = b.sync()
	if got := calls("gh"); !strings.Contains(got, elsewhere+"|issue close 7 --repo me/alpha\n") || strings.Count(got, "issue close") != 1 {
		t.Fatalf("gh was called as:\n%s", got)
	}
	if c := st.card(`#7 Crash on "start"`); !c.Issue.Closed || st.Outbox.Order != "" || st.card("#7 Seven of beta").Issue.Closed {
		t.Fatalf("closed card = %+v, outbox %q", c.Issue, st.Outbox.Order)
	}
	b.sync()
	if strings.Count(calls("gh"), "issue close 7") != 1 {
		t.Fatalf("the issue was closed more than once:\n%s", calls("gh"))
	}
	b.must("card_move", map[string]any{"card_id": other.ID, "column": "done"})
	b.sync()
	if got := calls("gh"); !strings.Contains(got, "|issue close 7 --repo me/beta\n") || strings.Contains(got, "close 7 --repo other/repo") {
		t.Fatalf("gh was called as:\n%s", got)
	}
	b.must("board_save", map[string]any{"id": boardID, "workspace_dir": workspace, "issues_repo": ""})

	// A CLI that fails is an error on the board; one that answers no JSON too.
	write("fail", "gh: not logged in to any hosts\n")
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st = b.sync()
	if !strings.Contains(st.Boards[0].Issues.Error, "not logged in") || st.Outbox.Order != "" {
		t.Fatalf("issues error = %q, outbox %q", st.Boards[0].Issues.Error, st.Outbox.Order)
	}
	if err := os.Remove(filepath.Join(bin, "fail")); err != nil {
		t.Fatal(err)
	}
	write("gh.list.json", "Welcome to gh! [not json")
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st = b.sync()
	if !strings.Contains(st.Boards[0].Issues.Error, "did not answer with a JSON list") {
		t.Fatalf("issues error = %q", st.Boards[0].Issues.Error)
	}
	if _, err := os.ReadFile(b.p.canvasStatePath()); err != nil {
		t.Fatal(err)
	}

	// Gitea: tea names the number "index" and gives it as text.
	b.must("board_save", map[string]any{"id": boardID, "issues_provider": "tea", "issues_label": "", "issues_repo": "me/alpha"})
	write("tea.list.json", `[{"index":"3","title":"Tea issue","body":"From Gitea","url":"https://git.example/me/alpha/issues/3"}]`)
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st = b.sync()
	tea := st.card("#3 Tea issue")
	if tea == nil || tea.Issue.Provider != "tea" || tea.Issue.Number != 3 {
		t.Fatalf("cards after the tea import = %+v", st.Boards[0].Cards)
	}
	if got := calls("tea"); !strings.Contains(got, workspace+"|issues list --state open --limit 50 --output json --fields index,title,body,url --repo me/alpha") {
		t.Fatalf("tea was called as:\n%s", got)
	}
	b.must("card_move", map[string]any{"card_id": tea.ID, "column": "done"})
	st = b.sync()
	if got := calls("tea"); !strings.Contains(got, "|issues close 3 --repo me/alpha\n") || !st.card("#3 Tea issue").Issue.Closed {
		t.Fatalf("tea was called as:\n%s", got)
	}

	// The same number of another repository is another issue, closed in its own repository.
	teaCards := func(st boardState) map[string]string {
		got := map[string]string{}
		for _, c := range st.Boards[0].Cards {
			if c.Issue != nil && c.Issue.Provider == "tea" {
				got[c.Issue.Repo] = c.ID
			}
		}
		return got
	}
	b.must("board_save", map[string]any{"id": boardID, "issues_repo": "me/beta"})
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st = b.sync()
	byRepo := teaCards(st)
	if len(byRepo) != 2 || byRepo["me/alpha"] != tea.ID || byRepo["me/beta"] == "" {
		t.Fatalf("tea cards by repository after the board's repository changed = %v", byRepo)
	}
	b.must("issue_sync", map[string]any{"board_id": boardID})
	if st = b.sync(); len(teaCards(st)) != 2 || len(st.Boards[0].Cards) != 5 {
		t.Fatalf("a second import from the new repository left %+v", st.Boards[0].Cards)
	}
	b.must("board_save", map[string]any{"id": boardID, "issues_repo": "me/gamma"})
	b.must("card_move", map[string]any{"card_id": byRepo["me/beta"], "column": "done"})
	b.sync()
	if got := calls("tea"); !strings.Contains(got, "|issues close 3 --repo me/beta\n") || strings.Contains(got, "close 3 --repo me/gamma") || strings.Count(got, "issues close 3") != 2 {
		t.Fatalf("tea was called as:\n%s", got)
	}

	// A repository name the script could not hand back as it is lists nothing.
	b.must("board_save", map[string]any{"id": boardID, "issues_repo": "me/dépôt"})
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st = b.sync()
	if !strings.Contains(st.Boards[0].Issues.Error, "plain text") || len(st.Boards[0].Cards) != 5 || strings.Contains(calls("tea"), "dépôt") {
		t.Fatalf("issues error = %q, cards %d, tea:\n%s", st.Boards[0].Issues.Error, len(st.Boards[0].Cards), calls("tea"))
	}
}

// A board that names no repository lists the one its workspace folder is of, and the script finds
// out which that is before it lists: for tea from the folder's git remote.
func TestBoardBindsTeaIssuesToTheWorkspaceRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	b := newBoardScript(t)
	workspace := filepath.Join(t.TempDir(), "alpha")
	bin := t.TempDir()
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeCLI(t, bin, "gh")
	fakeCLI(t, bin, "tea")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The folder's own git settings only: no insteadOf rule of the machine rewrites the remotes.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", workspace}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	calls := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(bin, name+".log"))
		return string(raw)
	}
	list := func(number int, title string) {
		t.Helper()
		text := fmt.Sprintf(`[{"index":"%d","title":%q,"body":"","url":"https://git.example/x/issues/%d"}]`, number, title, number)
		if err := os.WriteFile(filepath.Join(bin, "tea.list.json"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b.must("board_save", map[string]any{"name": "Alpha", "workspace_dir": workspace, "parallel": 0, "issues_provider": "tea"})
	boardID := readBoardState(t, b.p).Boards[0].ID
	list(12, "Twelve")
	refused := func(why string) {
		t.Helper()
		b.must("issue_sync", map[string]any{"board_id": boardID})
		st := b.sync()
		if len(st.Boards[0].Cards) != 0 || !strings.Contains(st.Boards[0].Issues.Error, "Could not tell which repository") || !strings.Contains(st.Boards[0].Issues.Error, "Nothing was imported") || st.Outbox.Order != "" {
			t.Fatalf("%s: cards %+v, error %q, outbox %q", why, st.Boards[0].Cards, st.Boards[0].Issues.Error, st.Outbox.Order)
		}
		if strings.Contains(calls("tea"), "issues list") {
			t.Fatalf("%s: tea listed issues of a repository nobody named:\n%s", why, calls("tea"))
		}
	}

	refused("a folder that is no git repository")
	git("init", "-q")
	refused("a repository without a remote")
	git("remote", "add", "one", "https://git.example/a/one.git")
	git("remote", "add", "two", "https://git.example/a/two.git")
	refused("two remotes, neither named origin")
	git("remote", "add", "origin", "https://git.example/")
	refused("a remote that names no repository")
	for _, url := range []string{"https://git.example/onlyone", "https://git.example", "git@git.example:onlyone.git", "/srv/git/me/alpha.git", "https://git.example/me/al pha.git"} {
		git("remote", "set-url", "origin", url)
		refused("the remote " + url)
	}

	wantCards := 0
	for _, tc := range []struct{ url, repo string }{
		{"git@git.example:me/alpha.git", "me/alpha"},
		{"ssh://git@git.example:2222/me/beta.git", "me/beta"},
		{"https://git.example/gitea/Me/gamma/", "Me/gamma"},
	} {
		git("remote", "set-url", "origin", tc.url)
		for round := 1; round <= 2; round++ {
			b.must("issue_sync", map[string]any{"board_id": boardID})
			st := b.sync()
			if round == 1 {
				wantCards++
			}
			// The same number of each repository is an issue of its own, imported once.
			var got []string
			for _, c := range st.Boards[0].Cards {
				got = append(got, c.Issue.Repo)
			}
			if len(got) != wantCards || got[len(got)-1] != tc.repo || st.Boards[0].Issues.Error != "" {
				t.Fatalf("%s, import %d: cards of %v, error %q", tc.url, round, got, st.Boards[0].Issues.Error)
			}
		}
		if got := calls("tea"); !strings.Contains(got, workspace+"|issues list --state open --limit 50 --output json --fields index,title,body,url --repo "+tc.repo+"\n") {
			t.Fatalf("%s: tea was called as:\n%s", tc.url, got)
		}
	}
	git("remote", "remove", "origin")
	git("remote", "remove", "two")
	b.must("issue_sync", map[string]any{"board_id": boardID})
	st := b.sync()
	if c := st.Boards[0].Cards; len(c) != 4 || c[3].Issue.Repo != "a/one" {
		t.Fatalf("with one remote of another name: error %q, cards %+v", st.Boards[0].Issues.Error, c)
	}

	// Done closes the first card's issue in the repository it was listed from, though the folder
	// is of another one by now.
	first := st.Boards[0].Cards[0]
	b.must("card_move", map[string]any{"card_id": first.ID, "column": "done"})
	st = b.sync()
	if got := calls("tea"); !strings.Contains(got, workspace+"|issues close 12 --repo me/alpha\n") || strings.Count(got, "issues close") != 1 || !st.Boards[0].Cards[0].Issue.Closed {
		t.Fatalf("tea was called as:\n%s", got)
	}

	// A card that does not say which repository its issue is in (state of before the cards kept
	// it) closes nothing: neither the board nor, were it asked to, the script.
	raw, err := os.ReadFile(b.p.canvasStatePath())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	second := doc["boards"].([]any)[0].(map[string]any)["cards"].([]any)[1].(map[string]any)
	second["issue"].(map[string]any)["repo"] = ""
	second["issue"].(map[string]any)["url"] = ""
	secondID := second["id"].(string)
	doc["outbox"] = map[string]any{"order": "close-zz", "jobs": map[string]any{"close-zz": map[string]any{"kind": "close", "board": boardID, "card": secondID, "dir": workspace, "provider": "tea", "number": 12, "repo": ""}}}
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(b.p.canvasStatePath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	b.must("flush", map[string]any{})
	if after, _ := os.ReadFile(b.p.canvasStatePath()); !bytes.Contains(after, []byte("does not say which repository issue #12 is in")) {
		t.Fatalf("the script's answer to a close job of no repository:\n%s", after)
	}
	b.must("ingest", map[string]any{})
	b.must("card_move", map[string]any{"card_id": secondID, "column": "done"})
	st = b.sync()
	if got := calls("tea"); strings.Count(got, "issues close") != 1 {
		t.Fatalf("an issue of no known repository was closed:\n%s", got)
	}
	if c := st.Boards[0].Cards[1]; c.ID != secondID || c.Issue.Repo != "" || c.Issue.Closed || !c.Issue.Failed || !strings.Contains(c.Issue.CloseError, "which repository") || st.Outbox.Order != "" {
		t.Fatalf("the card of no known repository = %+v, outbox %q", c.Issue, st.Outbox.Order)
	}
	// And the board's folder is of a/one now: its issue 12 has a card already, that one's.
	b.must("issue_sync", map[string]any{"board_id": boardID})
	if st = b.sync(); len(st.Boards[0].Cards) != 4 {
		t.Fatalf("cards after one more import = %+v", st.Boards[0].Cards)
	}
}

func TestBoardRemovesACardsWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	b := newBoardScript(t)
	// Git names folders by their real path, as the runtime does for a card's worktree.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "init", "-q")
	git(repo, "commit", "-q", "--allow-empty", "-m", "init")
	clean := filepath.Join(base, "wt-clean")
	dirty := filepath.Join(base, "wt-dirty")
	git(repo, "worktree", "add", "-q", "--detach", clean, "HEAD")
	git(repo, "worktree", "add", "-q", "--detach", dirty, "HEAD")
	if err := os.WriteFile(filepath.Join(dirty, "notes.txt"), []byte("not committed"), 0o644); err != nil {
		t.Fatal(err)
	}
	stranger := filepath.Join(base, "not-a-worktree")
	if err := os.MkdirAll(stranger, 0o755); err != nil {
		t.Fatal(err)
	}

	b.must("board_save", map[string]any{"name": "Alpha", "workspace_dir": repo, "parallel": 0})
	boardID := readBoardState(t, b.p).Boards[0].ID
	for _, title := range []string{"clean", "dirty", "stranger", "repo"} {
		b.must("card_save", map[string]any{"board_id": boardID, "title": title, "column": "done"})
	}
	// The service writes a card's worktree when it starts the card; here the test does.
	raw, err := os.ReadFile(b.p.canvasStatePath())
	if err != nil {
		t.Fatal(err)
	}
	var whole map[string]any
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{"clean": clean, "dirty": dirty, "stranger": stranger, "repo": repo}
	ids := map[string]string{}
	for _, item := range whole["boards"].([]any)[0].(map[string]any)["cards"].([]any) {
		c := item.(map[string]any)
		c["worktree_dir"] = dirs[c["title"].(string)]
		ids[c["title"].(string)] = c["id"].(string)
	}
	raw, _ = json.Marshal(whole)
	if err := os.WriteFile(b.p.canvasStatePath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	exists := func(dir string) bool {
		_, err := os.Stat(dir)
		return err == nil
	}

	for _, title := range []string{"clean", "dirty", "stranger", "repo"} {
		b.must("worktree_cleanup", map[string]any{"card_id": ids[title]})
	}
	st := b.sync()
	if exists(clean) || st.card("clean").WorktreeDir != "" || st.card("clean").Error != "" {
		t.Fatalf("clean worktree: exists=%v card=%+v", exists(clean), st.card("clean"))
	}
	if !exists(dirty) || st.card("dirty").WorktreeDir != dirty || !strings.Contains(st.card("dirty").Error, "could not remove the worktree") {
		t.Fatalf("a worktree with changes: exists=%v card=%+v", exists(dirty), st.card("dirty"))
	}
	if !exists(stranger) || !strings.Contains(st.card("stranger").Error, "is not a worktree of") {
		t.Fatalf("a folder that is no worktree: exists=%v card=%+v", exists(stranger), st.card("stranger"))
	}
	if !exists(filepath.Join(repo, ".git")) || !strings.Contains(st.card("repo").Error, "the repository itself") {
		t.Fatalf("the repository: card=%+v", st.card("repo"))
	}
	if st.Outbox.Order != "" {
		t.Fatalf("outbox = %q", st.Outbox.Order)
	}

	// Forced, the worktree with changes goes too.
	b.must("worktree_cleanup", map[string]any{"card_id": ids["dirty"], "force": true})
	st = b.sync()
	if exists(dirty) || st.card("dirty").WorktreeDir != "" {
		t.Fatalf("forced removal: exists=%v card=%+v", exists(dirty), st.card("dirty"))
	}
}
