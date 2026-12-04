// The Usage page's Coding agents button, in its toolbar pill (components/shared/ToolbarPill.tsx): it opens the Coding agents page (pages/coders), the
// subscription quota of each local coding CLI the coder tool runs (Codex, Claude Code, the
// Antigravity CLI, Grok Build). It is in the bar only for the coders installed where the agent runs or
// that reported a quota, and not for an agent built before the quota routes (they answer 404).
import { effect, signal, untracked } from "nsh";
import { endpointState, runtimeApiFetch } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { navigate } from "../../lib/router";
import { ToolbarPillButton } from "../shared/ToolbarPill";
import { normalizeCoderQuota, shownCoders, type CoderQuotaPayload } from "./coder-quota";
import { t } from "./parts";

const EMPTY: CoderQuotaPayload = { quotas: [], available: {}, errors: {}, notes: {} };

export function CoderQuotaButton() {
  const payload = signal<CoderQuotaPayload>(EMPTY);

  effect(() => {
    const ref = String(endpointState.selectedRef || "").trim();
    untracked(() => {
      if (!ref) return;
      payload.set(EMPTY);
      runtimeApiFetch("/stats/coder/quota")
        .then((data: unknown) => payload.set(normalizeCoderQuota(data)))
        .catch((e: any) => {
          // Agents built before the quota routes answer 404: no button. Anything else still
          // offers the page, which says what went wrong.
          if (e?.status === 404) payload.set(EMPTY);
          else {
            console.warn("coder quota:", e?.message || e);
            payload.set({ ...EMPTY, errors: { "": String(e?.message || "") } });
          }
        });
    });
  });

  const shown = () => shownCoders(payload()).length > 0 || Object.keys(payload().errors).includes("");

  return (
    <If when={shown()}>
      <ToolbarPillButton
        icon="PhTerminalWindow"
        label={t("stats_coders_title")}
        onPress={() => void navigate(endpointRoutePath(endpointState.selectedRef, "/coders"))}
        testID="stats-coders-open"
      />
    </If>
  );
}
