// A test entry for tests/web/daily-usage.test.tsx, in a real browser: simulates Firefox/Gecko's
// 0 Hz hidden-iframe `requestAnimationFrame` by replacing the hidden frame's own rAF with a dead
// stub, then installing `installPageAnimationFrame` so all frame ticks must cross `pageWindow()`.
import { mount, View } from "nsh";
import { installPageAnimationFrame } from "../../lib/pageFrame";
import { DailyUsagePanel } from "../../components/observe/DailyUsagePanel";
import { endpointState } from "../../lib/core/context.js";

// Poison the hidden iframe's own rAF before bridging to the visible parent page: if
// DailyUsagePanel still relied on the hidden frame's rAF, switching Cost -> Tokens would freeze.
globalThis.requestAnimationFrame = () => 1;
globalThis.cancelAnimationFrame = () => {};
installPageAnimationFrame(globalThis, undefined, { force: true });

const totals = (requests: number, cost: number, extra: Record<string, unknown> = {}) => ({
  requests,
  input_tokens: requests * 1000,
  output_tokens: requests * 250,
  total_tokens: requests * 1250,
  cached_input_tokens: requests * 600,
  cache_creation_input_tokens: requests * 100,
  cost_currency: "USD",
  input_cost: cost * 0.4,
  cached_input_cost: cost * 0.05,
  cache_creation_input_cost: cost * 0.05,
  output_cost: cost * 0.5,
  total_cost: cost,
  ...extra,
});

const model = (name: string, requests: number, cost: number) => ({ model: name, ...totals(requests, cost) });

function sourcedDaily(days = 7) {
  const list = Array.from({ length: days }, (_, i) => {
    const date = `2026-11-${String(i + 1).padStart(2, "0")}`;
    return {
      date,
      ...totals(5, 5),
      models: [model("gpt-6.2-sol", 3, 2), model("claude-opus-5-5", 2, 3)],
      sources: {
        agent: { totals: totals(3, 2), models: [model("gpt-6.2-sol", 3, 2)] },
        coder: { totals: totals(2, 3, { cost_estimated: true }), models: [model("claude-opus-5-5", 2, 3)] },
      },
    };
  });
  return {
    to: list[list.length - 1].date,
    days: list,
    summary: totals(days * 5, days * 5),
    models: [model("gpt-6.2-sol", days * 3, days * 2), model("claude-opus-5-5", days * 2, days * 3)],
    sources: {
      agent: { summary: totals(days * 3, days * 2), models: [model("gpt-6.2-sol", days * 3, days * 2)] },
      coder: { summary: totals(days * 2, days * 3, { cost_estimated: true }), models: [model("claude-opus-5-5", days * 2, days * 3)] },
    },
  };
}

globalThis.fetch = (async () => {
  await new Promise((resolve) => setTimeout(resolve, 60));
  return new Response(JSON.stringify(sourcedDaily(7)), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}) as typeof fetch;

endpointState.selectedRef = "ep_console_local";

mount(() => (
  <View class="flex-1 bg-paper p-4">
    <DailyUsagePanel />
  </View>
));
