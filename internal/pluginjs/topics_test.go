package pluginjs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

type stubOrchestrator struct {
	calls atomic.Int32
}

func (s *stubOrchestrator) CreateTopic(_ context.Context, req plugins.OrchestrationCreateRequest) (plugins.OrchestrationCreateResponse, error) {
	s.calls.Add(1)
	return plugins.OrchestrationCreateResponse{
		TopicID:      "t-created",
		SessionID:    "console:t-created",
		TaskID:       "task-1",
		WorkspaceDir: req.Workspace,
	}, nil
}

func (s *stubOrchestrator) SendMessage(_ context.Context, req plugins.OrchestrationSendRequest) (plugins.OrchestrationSendResponse, error) {
	s.calls.Add(1)
	return plugins.OrchestrationSendResponse{
		Delivered: true,
		TaskID:    "task-2",
		SessionID: req.SessionID,
	}, nil
}

func (s *stubOrchestrator) Status(_ context.Context, req plugins.OrchestrationStatusRequest) (plugins.OrchestrationStatusResponse, error) {
	s.calls.Add(1)
	sessions := map[string]plugins.OrchestrationSessionStatus{}
	for _, id := range req.Sessions {
		sessions[id] = plugins.OrchestrationSessionStatus{
			Exists: true,
			State:  "done",
		}
	}
	return plugins.OrchestrationStatusResponse{Sessions: sessions}, nil
}

func (s *stubOrchestrator) ReadMessages(_ context.Context, req plugins.OrchestrationReadRequest) (plugins.OrchestrationReadResponse, error) {
	s.calls.Add(1)
	return plugins.OrchestrationReadResponse{
		SessionID: req.SessionID,
		Messages: []plugins.OrchestrationMessage{
			{Role: "user", Text: "hello:" + req.Plugin, CreatedAt: "2026-12-28T00:00:00Z"},
		},
	}, nil
}

func (s *stubOrchestrator) StopTopic(_ context.Context, _ plugins.OrchestrationStopRequest) (plugins.OrchestrationStopResponse, error) {
	s.calls.Add(1)
	return plugins.OrchestrationStopResponse{Stopped: true}, nil
}

func TestHostTopicsCapabilityGateAndDelegation(t *testing.T) {
	ctx := context.Background()

	const moduleSrc = `
export async function exerciseAll(host) {
  const created = await host.topics.create({ plugin: "spoofed", title: "Worker A", workspace: "/repo" });
  const sent = await host.topics.send({ session_id: created.session_id, text: "ping", only_if_idle_ms: 4000 });
  const status = await host.topics.status([created.session_id]);
  const read = await host.topics.read(created.session_id, 10);
  const stopped = await host.topics.stop(created.session_id);
  return { created, sent, status, read, stopped };
}

export async function checkRejections(host) {
  const ops = [
    () => host.topics.create({ title: "x" }),
    () => host.topics.send({ session_id: "console:1", text: "hi" }),
    () => host.topics.status(["console:1"]),
    () => host.topics.read("console:1"),
    () => host.topics.stop("console:1"),
  ];
  const results = [];
  for (const op of ops) {
    try {
      await op();
      results.push({ rejected: false });
    } catch (err) {
      results.push({
        rejected: true,
        code: err.code || "",
        status: err.status || 0,
        message: String(err.message || ""),
      });
    }
  }
  return results;
}
`

	// 1. Plugin WITHOUT "orchestration" capability rejects all 5 calls with capability_not_declared (403)
	// and never calls the orchestrator callback.
	undeclaredRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(undeclaredRoot, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(undeclaredRoot, ".morph-plugin", "plugin.json"), []byte(`{"name":"no-orch","capabilities":["workspace"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(undeclaredRoot, "mod.js"), []byte(moduleSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	undeclaredPlugin, err := plugins.Load(undeclaredRoot, plugins.LoadOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	orch := &stubOrchestrator{}
	hostNoCap, err := Start(ctx, Options{
		Plugin:        undeclaredPlugin,
		Entry:         "mod.js",
		Orchestration: orch,
	})
	if err != nil {
		t.Fatalf("Start(no-orch): %v", err)
	}
	defer hostNoCap.Close()

	var rejections []struct {
		Rejected bool   `json:"rejected"`
		Code     string `json:"code"`
		Status   int    `json:"status"`
		Message  string `json:"message"`
	}
	if err := hostNoCap.CallHook(ctx, "checkRejections", nil, &rejections); err != nil {
		t.Fatalf("checkRejections: %v", err)
	}
	if len(rejections) != 5 {
		t.Fatalf("got %d results, want 5", len(rejections))
	}
	for i, r := range rejections {
		if !r.Rejected || r.Code != plugins.ErrCodeCapabilityNotDeclared || r.Status != 403 || !strings.Contains(r.Message, plugins.ErrCodeCapabilityNotDeclared) {
			t.Fatalf("op %d rejection = %+v, want 403 capability_not_declared", i, r)
		}
	}
	if orch.calls.Load() != 0 {
		t.Fatalf("orchestrator callback was invoked %d times by undeclared plugin", orch.calls.Load())
	}

	// 2. Plugin WITH "orchestration" capability resolves all 5 operations and binds plugin identity.
	declaredRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(declaredRoot, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(declaredRoot, ".morph-plugin", "plugin.json"), []byte(`{"name":"swarm","capabilities":["orchestration"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(declaredRoot, "mod.js"), []byte(moduleSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)
	rec, err := store.Install(ctx, plugins.InstallOptions{Source: declaredRoot, FromPerson: true})
	if err != nil {
		t.Fatalf("Install(swarm): %v", err)
	}
	declaredPlugin, err := store.Load(rec)
	if err != nil {
		t.Fatalf("Load(swarm): %v", err)
	}

	hostCap, err := Start(ctx, Options{
		Plugin:        declaredPlugin,
		Entry:         "mod.js",
		Orchestration: orch,
	})
	if err != nil {
		t.Fatalf("Start(swarm): %v", err)
	}
	defer hostCap.Close()

	var okOut struct {
		Created plugins.OrchestrationCreateResponse `json:"created"`
		Sent    plugins.OrchestrationSendResponse   `json:"sent"`
		Status  plugins.OrchestrationStatusResponse `json:"status"`
		Read    plugins.OrchestrationReadResponse   `json:"read"`
		Stopped plugins.OrchestrationStopResponse   `json:"stopped"`
	}
	if err := hostCap.CallHook(ctx, "exerciseAll", nil, &okOut); err != nil {
		t.Fatalf("exerciseAll: %v", err)
	}
	if okOut.Created.SessionID != "console:t-created" || !okOut.Sent.Delivered || okOut.Status.Sessions["console:t-created"].State != "done" || !okOut.Stopped.Stopped {
		t.Fatalf("unexpected host.topics output: %+v", okOut)
	}
	// Verify plugin identity was forced to "swarm", not "spoofed".
	if len(okOut.Read.Messages) != 1 || okOut.Read.Messages[0].Text != "hello:swarm" {
		t.Fatalf("expected forced plugin identity 'swarm', got messages=%+v", okOut.Read.Messages)
	}
	if orch.calls.Load() != 5 {
		t.Fatalf("orchestrator calls = %d, want 5", orch.calls.Load())
	}

	// 3. Disabling the installed plugin at runtime makes subsequent host.topics calls fail closed with 403.
	if err := store.SetEnabled("swarm", false); err != nil {
		t.Fatal(err)
	}
	rejections = nil
	if err := hostCap.CallHook(ctx, "checkRejections", nil, &rejections); err != nil {
		t.Fatalf("checkRejections after disable: %v", err)
	}
	for i, r := range rejections {
		if !r.Rejected || r.Code != plugins.ErrCodeCapabilityNotDeclared || r.Status != 403 {
			t.Fatalf("disabled plugin op %d = %+v, want 403 capability_not_declared", i, r)
		}
	}
	if orch.calls.Load() != 5 {
		t.Fatalf("orchestrator calls after disable = %d, want still 5", orch.calls.Load())
	}
}

func TestHostDeclarationIncludesTopicsContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "assets", "schema", "morph-plugin-host.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	dts := string(raw)
	for _, needle := range []string{
		"readonly topics: TopicsHost;",
		"export interface TopicsHost",
		"create(req: TopicCreateRequest): Promise<TopicCreateResult>;",
		"send(req: TopicSendRequest): Promise<TopicSendResult>;",
		"status(req: TopicStatusRequest | string[]): Promise<TopicStatusResult>;",
		"read(req: TopicReadRequest | string, limit?: number): Promise<TopicReadResult>;",
		"stop(req: TopicStopRequest | string): Promise<TopicStopResult>;",
	} {
		if !strings.Contains(dts, needle) {
			t.Errorf("morph-plugin-host.d.ts missing %q", needle)
		}
	}
}
