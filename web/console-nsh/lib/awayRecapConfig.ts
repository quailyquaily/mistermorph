// Client-visible away recap settings (`console.away_recap.enabled`, `console.away_recap.quiet_minutes`),
// kept in sync from GET/POST /topics/{id}/recaps responses and Console Settings reads/saves.
// Defaults to enabled=true, quiet_minutes=5 (clamped to [1, 1440]) when not yet exposed by the server.
import { batch, signal } from "nsh";
import { clampAwayRecapQuietMinutes, DEFAULT_AWAY_RECAP_QUIET_MINUTES } from "./core/chat-away-recaps.js";

const enabled = signal(true);
const quietMinutes = signal(DEFAULT_AWAY_RECAP_QUIET_MINUTES);

export const awayRecapEnabled = () => enabled();
export const awayRecapQuietMinutes = () => quietMinutes();

export function noteAwayRecapResponseConfig(payload: any) {
  if (!payload || typeof payload !== "object") return;
  batch(() => {
    if (typeof payload.enabled === "boolean") {
      enabled.set(payload.enabled);
    }
    if (payload.quiet_minutes !== undefined && payload.quiet_minutes !== null) {
      quietMinutes.set(clampAwayRecapQuietMinutes(payload.quiet_minutes));
    }
  });
}

export function noteAwayRecapConsoleConfigValues(values: Record<string, any> | null | undefined) {
  if (!values || typeof values !== "object") return;
  batch(() => {
    if (typeof values["console.away_recap.enabled"] === "boolean") {
      enabled.set(values["console.away_recap.enabled"]);
    }
    if (values["console.away_recap.quiet_minutes"] !== undefined && values["console.away_recap.quiet_minutes"] !== null) {
      quietMinutes.set(clampAwayRecapQuietMinutes(values["console.away_recap.quiet_minutes"]));
    }
  });
}

export function resetAwayRecapClientConfig() {
  batch(() => {
    enabled.set(true);
    quietMinutes.set(DEFAULT_AWAY_RECAP_QUIET_MINUTES);
  });
}
