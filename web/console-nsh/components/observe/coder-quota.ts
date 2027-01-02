// The local coding CLIs' subscription quotas (GET /stats/coder/quota; internal/coderusage): each
// coder's windows (Claude Code's 5-hour and 7-day ones, Codex's weekly one, the Antigravity CLI's
// per model group, Grok Build's plan limit, GitHub Copilot's monthly one, Muse Code's 5-hour and
// weekly ones), how much of each is used and when it starts again. Pure helpers for the Usage
// page's Coding agents block.

export type QuotaStatus = "allowed" | "allowed_warning" | "rejected" | "";

export interface QuotaWindow {
  kind: string;
  /** The model group the window is a limit of (the Antigravity CLI's "Gemini Models"); "" for none. */
  group?: string;
  window_minutes?: number;
  used_percent?: number;
  resets_at?: string;
  status?: QuotaStatus;
}

export interface CoderQuota {
  backend: string;
  plan?: string;
  status?: QuotaStatus;
  windows: QuotaWindow[];
  /** The model groups the windows belong to, in the CLI's order; empty for a coder without groups. */
  groups?: QuotaGroup[];
  observed_at: string;
  source?: "run" | "read";
}

/** Models that share their usage windows. */
export interface QuotaGroup {
  name: string;
  models: string[];
}

/** A coder's windows under one group: `name` is "" for windows of the whole subscription. */
export interface WindowGroup extends QuotaGroup {
  windows: QuotaWindow[];
}

export interface CoderQuotaPayload {
  quotas: CoderQuota[];
  available: Record<string, boolean>;
  errors: Record<string, string>;
  /**
   * Why a coder has no quota to read, after a refresh: not a failed read (a CLI without a
   * sign-in, limits managed by a team, an API-key sign-in without a subscription allowance, or no
   * usage recorded in the current window yet).
   */
  notes: Record<string, string>;
  /** The Console used one reading for an explicitly opted-in Grok Build quota pool. */
  sharedGrok?: boolean;
  /** An older shared reading, provided while a fresh one is fetched. */
  grokPreview?: boolean;
}

/** The coders, in the order shown, with their names. */
export const CODERS = [
  { backend: "codex", title: "Codex" },
  { backend: "claude", title: "Claude Code" },
  { backend: "agy", title: "Antigravity CLI" },
  { backend: "grok", title: "Grok Build" },
  { backend: "copilot", title: "GitHub Copilot" },
  { backend: "muse", title: "Muse Code" },
] as const;

/** A response as the block reads it: missing or odd fields made empty. */
export function normalizeCoderQuota(data: any): CoderQuotaPayload {
  const quotas = (Array.isArray(data?.quotas) ? data.quotas : [])
    .filter((q: any) => q && typeof q.backend === "string" && q.backend)
    .map((q: any) => ({
      backend: String(q.backend),
      plan: typeof q.plan === "string" ? q.plan : "",
      status: typeof q.status === "string" ? q.status : "",
      observed_at: typeof q.observed_at === "string" ? q.observed_at : "",
      source: q.source === "read" ? "read" : "run",
      groups: (Array.isArray(q.groups) ? q.groups : [])
        .filter((g: any) => g && typeof g.name === "string" && g.name)
        .map((g: any) => ({ name: g.name, models: (Array.isArray(g.models) ? g.models : []).filter((m: any) => typeof m === "string" && m) })),
      windows: (Array.isArray(q.windows) ? q.windows : [])
        .filter((w: any) => w && typeof w.kind === "string")
        .map((w: any) => ({
          kind: w.kind,
          group: typeof w.group === "string" ? w.group : "",
          window_minutes: Number(w.window_minutes) > 0 ? Number(w.window_minutes) : 0,
          used_percent: typeof w.used_percent === "number" && Number.isFinite(w.used_percent) ? Math.max(0, Math.min(100, w.used_percent)) : undefined,
          resets_at: typeof w.resets_at === "string" ? w.resets_at : "",
          status: typeof w.status === "string" ? w.status : "",
        })),
    }));
  const available: Record<string, boolean> = {};
  for (const [key, value] of Object.entries(data?.available && typeof data.available === "object" ? data.available : {})) {
    available[key] = value === true;
  }
  const texts = (raw: any) => {
    const out: Record<string, string> = {};
    for (const [key, value] of Object.entries(raw && typeof raw === "object" ? raw : {})) {
      if (typeof value === "string" && value) out[key] = value;
    }
    return out;
  };
  const sharedGrok = data?.shared_grok === true && quotas.some((q: CoderQuota) => q.backend === "grok" && q.windows.length > 0);
  return {
    quotas, available, errors: texts(data?.errors), notes: texts(data?.notes),
    sharedGrok, grokPreview: sharedGrok && data?.grok_preview === true,
  };
}

/** Apply just one half of a split refresh without replacing anything in the other half. */
export function mergeCoderQuota(current: CoderQuotaPayload, next: CoderQuotaPayload, grok: boolean): CoderQuotaPayload {
  const matches = (backend: string) => (backend === "grok") === grok;
  const merge = <T,>(oldValues: Record<string, T>, newValues: Record<string, T>) => Object.fromEntries([
    ...Object.entries(oldValues).filter(([backend]) => !matches(backend)),
    ...Object.entries(newValues).filter(([backend]) => matches(backend)),
  ]);
  return {
    quotas: [...current.quotas.filter((q) => !matches(q.backend)), ...next.quotas.filter((q) => matches(q.backend))],
    available: merge(current.available, next.available),
    errors: merge(current.errors, next.errors),
    notes: merge(current.notes, next.notes),
    sharedGrok: grok ? next.sharedGrok : current.sharedGrok,
    grokPreview: grok ? next.grokPreview : current.grokPreview,
  };
}

/** The coders the page shows, in the fixed order: those whose CLI is installed here. */
export function shownCoders(payload: CoderQuotaPayload) {
  return CODERS.filter((coder) => payload.available[coder.backend] === true).map((coder) => ({
    ...coder,
    quota: payload.quotas.find((q) => q.backend === coder.backend) ?? null,
    available: true,
    error: payload.errors[coder.backend] ?? "",
    note: payload.notes[coder.backend] ?? "",
    shared: coder.backend === "grok" && payload.sharedGrok === true,
  }));
}

/** A tank's least width, its gap to the next, and a panel's padding and gap to the next (points). */
export const TANK_MIN = 112;
export const TANK_GAP = 12;
export const PANEL_PAD = 16;
export const PANEL_GAP = 14;

/** The width a panel of `tanks` tanks needs; a panel without tanks counts as one. */
export const panelNeeds = (tanks: number) => Math.max(1, tanks) * TANK_MIN + Math.max(0, tanks - 1) * TANK_GAP + PANEL_PAD * 2 + 2;

/** The least width of a coder's panel: its windows' tanks. */
export const coderNeeds = (coder: { quota: { windows: unknown[] } | null }) => panelNeeds(coder.quota?.windows.length ?? 0);

/** Whether the panels fit in one row, each at its least width. */
export function codersFitOneRow(coders: { quota: { windows: unknown[] } | null }[], width: number): boolean {
  return coders.length > 0 && width >= coders.reduce((sum, coder) => sum + coderNeeds(coder), 0) + PANEL_GAP * (coders.length - 1);
}

/**
 * The panels in rows, for a width they do not fit in side by side: ordered by their number of
 * tanks, most first (the order given among equals, so a panel without tanks is last), each row
 * filled with as many as fit at their least widths and the gaps between them. A panel always gets
 * a row, however narrow the width.
 */
export function packCoderRows<T extends { quota: { windows: unknown[] } | null }>(coders: readonly T[], width: number): T[][] {
  const tanks = (coder: T) => coder.quota?.windows.length ?? 0;
  // Array.prototype.sort is stable: equals keep the order given.
  const ordered = [...coders].sort((a, b) => tanks(b) - tanks(a));
  const rows: T[][] = [];
  let used = 0;
  for (const coder of ordered) {
    const needs = coderNeeds(coder);
    const row = rows[rows.length - 1];
    if (row && used + PANEL_GAP + needs <= width) {
      row.push(coder);
      used += PANEL_GAP + needs;
    } else {
      rows.push([coder]);
      used = needs;
    }
  }
  return rows;
}

/**
 * A coder's windows by model group, the groups in the order of their first window: one group named
 * "" for a coder whose windows are of the whole subscription (Codex, Claude Code), and a group per
 * model group for the Antigravity CLI, each with the models in it.
 */
export function windowGroups(quota: CoderQuota | null | undefined): WindowGroup[] {
  const out: WindowGroup[] = [];
  for (const w of quota?.windows ?? []) {
    const name = w.group ?? "";
    let group = out.find((g) => g.name === name);
    if (!group) {
      group = { name, models: quota?.groups?.find((g) => g.name === name)?.models ?? [], windows: [] };
      out.push(group);
    }
    group.windows.push(w);
  }
  return out;
}

/** A window named by its length, and a model's or team's own window by its scope too: "5h", "7d", "7d fable", "1d team". */
export function windowLabel(w: QuotaWindow): string {
  const minutes = w.window_minutes ?? 0;
  let label = w.kind;
  if (minutes > 0 && minutes % 1440 === 0) label = `${minutes / 1440}d`;
  else if (minutes > 0 && minutes % 60 === 0) label = `${minutes / 60}h`;
  else if (minutes > 0) label = `${minutes}m`;
  if (minutes > 0 && (w.kind === "team_daily" || w.kind === "team_weekly")) {
    return `${label} team`;
  }
  if (minutes > 0 && w.kind === "extra_usage") {
    return `${label} extra`;
  }
  const model = /^(?:five_hour|one_day|team_daily|daily|seven_day|team_weekly|weekly|monthly|extra_usage)_(.+)$/.exec(w.kind)?.[1];
  if (model && minutes > 0) label += ` ${model.replace(/_/g, " ")}`;
  return label;
}

/** How long until `at`, briefly ("3h10m", "5d 4h", "12m"); "" once it has passed or when unknown. */
export function untilText(at: string | undefined, now: Date = new Date()): string {
  const time = at ? new Date(at).getTime() : NaN;
  if (!Number.isFinite(time)) return "";
  const minutesLeft = Math.round((time - now.getTime()) / 60000);
  if (minutesLeft <= 0) return "";
  const days = Math.floor(minutesLeft / 1440);
  const hours = Math.floor((minutesLeft % 1440) / 60);
  const minutes = minutesLeft % 60;
  if (days > 0) return hours > 0 ? `${days}d ${hours}h` : `${days}d`;
  if (hours > 0) return minutes > 0 ? `${hours}h${String(minutes).padStart(2, "0")}m` : `${hours}h`;
  return `${minutes}m`;
}

/** The bar's tone: red at the limit or from 90%, amber from 70% or when the CLI warns. */
export function windowTone(w: QuotaWindow): "danger" | "warn" | undefined {
  const used = w.used_percent ?? 0;
  if (w.status === "rejected" || used >= 90) return "danger";
  if (w.status === "allowed_warning" || used >= 70) return "warn";
  return undefined;
}

/**
 * When a window runs out at the pace it has been used so far, if that comes before it starts
 * again: the time from `now`, as an ISO time `untilText` reads; "" when it lasts until its reset
 * (or its length, its reset or its use is not known, or it is already used up). Used faster than
 * time passes is the same thing: its share used is past the share of its length gone by.
 */
export function runsOutAt(w: QuotaWindow, now: Date = new Date()): string {
  const length = (w.window_minutes ?? 0) * 60000;
  const reset = w.resets_at ? new Date(w.resets_at).getTime() : NaN;
  const used = w.used_percent ?? 0;
  if (length <= 0 || !Number.isFinite(reset) || used <= 0 || used >= 100) return "";
  const gone = length - (reset - now.getTime());
  if (gone <= 0 || reset <= now.getTime()) return "";
  const left = (gone * (100 - used)) / used;
  return now.getTime() + left < reset ? new Date(now.getTime() + left).toISOString() : "";
}

/**
 * Whether a window has started again since the quota was seen: its reset time has passed, so what
 * it said is no longer what is used (the next run or refresh will say).
 */
export function windowExpired(w: QuotaWindow, now: Date = new Date()): boolean {
  const time = w.resets_at ? new Date(w.resets_at).getTime() : NaN;
  return Number.isFinite(time) && time <= now.getTime();
}
