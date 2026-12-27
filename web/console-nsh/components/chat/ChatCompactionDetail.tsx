// Structured readout of a context compaction checkpoint in ActivityDetailPanel:
// separates what stays in the model's active context (`[IN CONTEXT]`: Summary, User Intent,
// Constraints, Progress, References & Findings) from the pre-compaction raw transcript files
// stored only on disk (`[ON DISK]`: Compaction Archives), with press-to-copy syntax highlighting
// for inline code, relative/alias/absolute paths, URLs, and commit SHAs / IDs.
import { Image, signal, Text, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { ICONS } from "../icons";
import { copyText } from "../../lib/platform";
import { TERMINAL_FG, TERMINAL_MUTED, TERMINAL_NOTE } from "./ChatTerminal";
import { NEON, StatusTag } from "./TerminalText";
import { t } from "./i18n";

export interface CompactionMeta {
  messagesBefore?: number;
  messagesAfter?: number;
  revision?: number;
  stage?: string;
}

export function compactionFigure(meta: CompactionMeta | null | undefined): string {
  if (!meta) return "";
  const before = Number(meta.messagesBefore) || 0;
  const after = Number(meta.messagesAfter) || 0;
  if (before > 0 && after > 0) return `${before} → ${after}`;
  const rev = Number(meta.revision) || 0;
  return rev > 0 ? `#${rev}` : "";
}

type HighlightKind = "code" | "url" | "id" | "path" | "plain";

interface HighlightSpan {
  kind: HighlightKind;
  text: string;
  copyValue: string;
}

const SPAN_COLOR: Record<Exclude<HighlightKind, "plain">, string> = {
  code: NEON.violet,
  url: NEON.cyan,
  id: NEON.magenta,
  path: NEON.amber,
};

const NON_PATH_SLASH = new Set([
  "and/or",
  "or/and",
  "yes/no",
  "no/yes",
  "true/false",
  "on/off",
  "n/a",
  "w/o",
  "i/o",
  "r/w",
  "read/write",
  "min/max",
  "start/end",
  "old/new",
  "in/out",
  "up/down",
  "left/right",
  "pass/fail",
  "input/output",
  "client/server",
  "key/value",
  "text/plain",
  "text/html",
  "text/markdown",
  "application/json",
  "image/png",
  "image/jpeg",
  "image/webp",
]);

const HIGHLIGHT_RE = new RegExp(
  [
    // 1. Backticked inline code (`...`)
    /`([^`\n]+)`/.source,
    // 2. HTTP(S) URLs
    /(https?:\/\/[^\s"'`<>()[\]{}]*[^\s"'`<>()[\]{}.,;:!?])/.source,
    // 3. UUIDs
    /\b([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})\b/.source,
    // 4. Ticket / prefixed IDs (FT362, task_8f3k2l, PR-42)
    /\b((?:FT|PR|GH)[-_]?\d{2,6}|[A-Za-z]{2,16}[_-](?=[A-Za-z0-9]*\d)[A-Za-z0-9]{4,})\b/.source,
    // 5. Git hex SHAs (7-40 chars containing both digits and a-f)
    /\b((?=[0-9a-f]*[a-f])(?=[0-9a-f]*\d)[0-9a-f]{7,40})\b/.source,
    // 6. Paths: absolute, ~/..., ./..., workspace_dir/..., file_cache_dir/..., or relative dir/file
    /((?:~|\.{1,2}|workspace_dir|file_cache_dir|file_state_dir)?\/[\w.@+-]+(?:\/[\w.@+-]+)*\/?|[A-Za-z0-9_.-]+\/[\w.@+-]+(?:\/[\w.@+-]+)*\/?)/.source,
  ].join("|"),
  "g",
);

const PATH_BEFORE = /[\s"'`=:([{,-]/;

export function compactionSpans(text: string): HighlightSpan[] {
  const out: HighlightSpan[] = [];
  let plainFrom = 0;
  const pushPlain = (until: number) => {
    if (until > plainFrom) {
      const s = text.slice(plainFrom, until);
      out.push({ kind: "plain", text: s, copyValue: s });
    }
  };
  HIGHLIGHT_RE.lastIndex = 0;
  for (let m = HIGHLIGHT_RE.exec(text); m; m = HIGHLIGHT_RE.exec(text)) {
    const at = m.index;
    let kind: HighlightKind = "plain";
    let display = m[0];
    let copyVal = m[0];
    if (m[1] !== undefined) {
      kind = "code";
      copyVal = m[1];
    } else if (m[2] !== undefined) {
      kind = "url";
    } else if (m[3] !== undefined || m[4] !== undefined || m[5] !== undefined) {
      kind = "id";
    } else if (m[6] !== undefined) {
      if (at > 0 && !PATH_BEFORE.test(text[at - 1])) continue;
      const candidate = m[6].replace(/[.,;:!?)]+$/, "");
      if (!candidate || candidate.replace(/[~./]/g, "") === "" || NON_PATH_SLASH.has(candidate.toLowerCase())) continue;
      if (candidate.length < m[0].length) {
        HIGHLIGHT_RE.lastIndex = at + candidate.length;
      }
      display = candidate;
      copyVal = candidate;
      kind = "path";
    }
    pushPlain(at);
    out.push({ kind, text: display, copyValue: copyVal });
    plainFrom = at + display.length;
  }
  pushPlain(text.length);
  return out;
}

const COPIED_MS = 1200;
const COPIED_STYLE = { color: NEON.ok, backgroundColor: "rgba(61, 220, 151, 0.16)" };

function CompactionRichLine(props: { text: string }) {
  const copied = signal(-1);
  let timer: ReturnType<typeof setTimeout> | undefined;
  const parsed = () => {
    const raw = props.text;
    const bulletMatch = /^(\s*(?:[-*•]|\d+\.)\s+)(.*)$/.exec(raw);
    const prefix = bulletMatch ? bulletMatch[1] : "";
    const rest = bulletMatch ? bulletMatch[2] : raw;
    return { prefix, spans: compactionSpans(rest) };
  };
  const copy = (index: number, value: string) => {
    copied.set(index);
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => copied.set(-1), COPIED_MS);
    setTimeout(() => void copyText(value), 0);
  };
  return (
    <Text class={`font-mono text-xs text-(--text-xs) leading-(--leading-19) ${TERMINAL_NOTE}`}>
      <If when={parsed().prefix}>
        <Text style={{ color: NEON.key }}>{parsed().prefix}</Text>
      </If>
      <Each of={parsed().spans} key="index">
        {(span, index) => (
          <If when={span().kind !== "plain"} else={<Text>{span().text}</Text>}>
            <Text
              role="button"
              accessibilityLabel={`${t("action_copy")} ${span().copyValue}`}
              onPress={() => copy(index(), span().copyValue)}
              class={span().kind === "code" ? "rounded-[3px] px-1 hover:underline" : "hover:underline"}
              activeStyle={COPIED_STYLE}
              style={{
                color: copied() === index() ? COPIED_STYLE.color : SPAN_COLOR[span().kind as Exclude<HighlightKind, "plain">],
                backgroundColor:
                  copied() === index()
                    ? COPIED_STYLE.backgroundColor
                    : span().kind === "code"
                      ? "rgba(179, 157, 255, 0.13)"
                      : undefined,
              }}
            >
              {span().text}
            </Text>
          </If>
        )}
      </Each>
    </Text>
  );
}

interface ParsedSection {
  heading: string;
  body: string;
  isArchive: boolean;
}

function parseCompactionMarkdown(raw: string): { inContext: ParsedSection[]; archives: ParsedSection[] } {
  const lines = String(raw || "").replace(/\r\n/g, "\n").split("\n");
  const blocks: { heading: string; lines: string[] }[] = [];
  let current: { heading: string; lines: string[] } = { heading: "", lines: [] };
  for (const line of lines) {
    const m = /^##\s+(.+)$/.exec(line.trim());
    if (m) {
      if (current.heading || current.lines.some((l) => l.trim() !== "")) blocks.push(current);
      current = { heading: m[1].trim(), lines: [] };
    } else {
      current.lines.push(line);
    }
  }
  if (current.heading || current.lines.some((l) => l.trim() !== "")) blocks.push(current);

  const inContext: ParsedSection[] = [];
  const archives: ParsedSection[] = [];
  for (const b of blocks) {
    const body = b.lines.join("\n").trim();
    if (!b.heading && !body) continue;
    const isArchive = /compaction\s+archives?/i.test(b.heading);
    const entry: ParsedSection = { heading: b.heading, body, isArchive };
    if (isArchive) archives.push(entry);
    else inContext.push(entry);
  }
  return { inContext, archives };
}

function sectionAccent(heading: string): string {
  const lower = heading.toLowerCase();
  if (lower.includes("constraint")) return NEON.orange;
  if (lower.includes("intent")) return NEON.ok;
  if (lower.includes("progress")) return NEON.run;
  if (lower.includes("reference") || lower.includes("finding")) return NEON.cyan;
  if (lower.includes("summary")) return NEON.violet;
  return NEON.idle;
}

interface ProgressItem {
  status: "completed" | "in_progress" | "pending";
  text: string;
}

function parseProgressItems(body: string): ProgressItem[] | null {
  const lines = body.split("\n");
  let status: "completed" | "in_progress" | "pending" | null = null;
  const items: ProgressItem[] = [];
  for (const raw of lines) {
    const trimmed = raw.trim();
    if (!trimmed) continue;
    const sub = /^###\s+(.+)$/.exec(trimmed);
    if (sub) {
      const label = sub[1].toLowerCase();
      if (label.includes("complete") || label.includes("done")) status = "completed";
      else if (label.includes("progress") || label.includes("active") || label.includes("doing")) status = "in_progress";
      else status = "pending";
      continue;
    }
    const bullet = /^[-*•]\s+(.+)$/.exec(trimmed);
    if (bullet && status) {
      if (/^\(?none\)?$/i.test(bullet[1].trim())) continue;
      items.push({ status, text: bullet[1].trim() });
    } else if (status) {
      if (/^\(?none\)?$/i.test(trimmed)) continue;
      items.push({ status, text: trimmed });
    } else {
      return null;
    }
  }
  return items.length > 0 ? items : null;
}

const ARCHIVE_PATH_RE = /((?:workspace_dir|file_cache_dir)\/[^\s"'`<>()[\]{},;:)]+\.md)/g;

function parseArchiveBody(body: string): { paths: string[]; notes: string[] } {
  const paths: string[] = [];
  const notes: string[] = [];
  for (const rawLine of body.split("\n")) {
    const trimmed = rawLine.trim();
    if (!trimmed) continue;
    ARCHIVE_PATH_RE.lastIndex = 0;
    const matches = [...trimmed.matchAll(ARCHIVE_PATH_RE)].map((m) => m[1]);
    if (matches.length > 0) {
      for (const p of matches) {
        if (!paths.includes(p)) paths.push(p);
      }
      // If the line was just `- <path>`, don't duplicate it in notes.
      const stripped = trimmed.replace(/^[-*•]\s*/, "");
      if (!matches.includes(stripped)) notes.push(rawLine);
    } else {
      notes.push(rawLine);
    }
  }
  return { paths, notes };
}

function ZoneBadge(props: { label: string; color: string; bg: string; testID?: string }) {
  return (
    <View
      class="shrink-0 self-center rounded-[3px] border px-1.5 py-0.5"
      style={{ borderColor: `${props.color}66`, backgroundColor: props.bg }}
      testID={props.testID}
    >
      <Text class="font-mono text-(--text-10) leading-(--leading-14)" style={{ color: props.color }}>
        {props.label}
      </Text>
    </View>
  );
}

function ArchiveFileRow(props: { path: string; index: number }) {
  const copied = signal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  const copy = () => {
    copied.set(true);
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => copied.set(false), COPIED_MS);
    setTimeout(() => void copyText(props.path), 0);
  };
  return (
    <BaseButton
      onPress={copy}
      accessibilityLabel={`${t("action_copy")} ${props.path}`}
      testID={`chat-compaction-archive-${props.index}`}
      class="flex-row items-center gap-2 rounded-[6px] border border-white/10 bg-white/5 px-2.5 py-1.5 hover:bg-white/10"
    >
      <Image
        class="overflow-hidden"
        src={ICONS.PhFileText}
        accessibilityElementsHidden
        style={{ width: 14, height: 14, tintColor: NEON.amber }}
      />
      <Text
        class="min-w-0 flex-1 font-mono text-xs text-(--text-xs) leading-(--leading-18)"
        style={{ color: copied() ? NEON.ok : NEON.amber }}
      >
        {props.path}
      </Text>
      <Image
        class="overflow-hidden"
        src={copied() ? ICONS.PhCheck : ICONS.PhCopy}
        accessibilityElementsHidden
        style={{ width: 13, height: 13, tintColor: copied() ? NEON.ok : "#d5e0ec99" }}
      />
    </BaseButton>
  );
}

export function ChatCompactionDetail(props: { text: string; meta?: CompactionMeta | null }) {
  const parsed = () => parseCompactionMarkdown(props.text);
  const archiveDetails = () => {
    const combined = parsed().archives.map((a) => a.body).join("\n");
    return parseArchiveBody(combined);
  };
  const statsText = () => {
    const m = props.meta;
    if (!m) return "";
    const parts: string[] = [];
    if ((m.messagesBefore ?? 0) > 0 && (m.messagesAfter ?? 0) > 0) {
      parts.push(`${m.messagesBefore} → ${m.messagesAfter} msgs`);
    }
    if ((m.revision ?? 0) > 0) parts.push(`rev #${m.revision}`);
    if (m.stage === "tool_output_clear") parts.push("tool clear");
    return parts.join(" · ");
  };

  return (
    <View class="gap-3.5" testID="chat-detail-compaction-content">
      {/* Zone 1: Active checkpoint summary injected into the LLM context */}
      <If when={parsed().inContext.length > 0}>
        <View class="gap-2.5" testID="chat-compaction-zone-context">
          <View class="flex-row flex-wrap items-center justify-between gap-2">
            <View class="min-w-0 flex-1 flex-row flex-wrap items-center gap-2">
              <ZoneBadge
                label={t("chat_compaction_in_context_tag")}
                color={NEON.ok}
                bg="rgba(61, 220, 151, 0.12)"
                testID="chat-compaction-badge-in-context"
              />
              <Text class={`min-w-0 shrink font-mono text-(--text-11) leading-(--leading-16) ${TERMINAL_MUTED}`}>
                {t("chat_compaction_in_context_note")}
              </Text>
            </View>
            <If when={statsText()}>
              <Text class={`font-mono text-(--text-11) leading-(--leading-16) ${TERMINAL_FG}`} testID="chat-compaction-stats">
                {statsText()}
              </Text>
            </If>
          </View>

          <Each of={parsed().inContext} key={(s, i) => `${i}:${s.heading}`}>
            {(section) => {
              const accent = () => sectionAccent(section().heading);
              const progress = () =>
                section().heading.toLowerCase().includes("progress") ? parseProgressItems(section().body) : null;
              const lines = () => section().body.split("\n").filter((l) => l.trim() !== "");
              return (
                <View class="gap-1">
                  <If when={section().heading}>
                    <Text
                      class="font-mono text-(--text-11) leading-(--leading-16) uppercase"
                      style={{ color: accent() }}
                    >
                      {section().heading}
                    </Text>
                  </If>
                  <If
                    when={progress()}
                    else={
                      <View
                        selectable
                        class="gap-0.5 border-l-2 pl-2.5"
                        style={{ borderColor: `${accent()}66` }}
                      >
                        <Each of={lines()} key="index">
                          {(line) => <CompactionRichLine text={line()} />}
                        </Each>
                      </View>
                    }
                  >
                    {(items) => (
                      <View
                        selectable
                        class="gap-1 border-l-2 pl-2.5"
                        style={{ borderColor: `${accent()}66` }}
                      >
                        <Each of={items()} key="index">
                          {(entry) => (
                            <View class="flex-row items-start gap-2">
                              <StatusTag status={entry().status} />
                              <View class="min-w-0 flex-1">
                                <CompactionRichLine text={entry().text} />
                              </View>
                            </View>
                          )}
                        </Each>
                      </View>
                    )}
                  </If>
                </View>
              );
            }}
          </Each>
        </View>
      </If>

      {/* Zone 2: Verbatim pre-compaction transcripts stored only in local archive files */}
      <If when={parsed().archives.length > 0}>
        <View
          class={`gap-2 ${parsed().inContext.length > 0 ? "border-t border-white/10 pt-3" : ""}`}
          testID="chat-compaction-zone-disk"
        >
          <View class="flex-row flex-wrap items-center gap-2">
            <ZoneBadge
              label={t("chat_compaction_on_disk_tag")}
              color={NEON.amber}
              bg="rgba(245, 197, 107, 0.12)"
              testID="chat-compaction-badge-on-disk"
            />
            <Text class={`min-w-0 shrink font-mono text-(--text-11) leading-(--leading-16) ${TERMINAL_MUTED}`}>
              {t("chat_compaction_on_disk_note")}
            </Text>
          </View>

          <If when={archiveDetails().paths.length > 0}>
            <View class="gap-1.5">
              <Each of={archiveDetails().paths} key={(p) => p}>
                {(path, idx) => <ArchiveFileRow path={path()} index={idx()} />}
              </Each>
            </View>
          </If>

          <If when={archiveDetails().notes.length > 0}>
            <View selectable class="gap-0.5 pl-0.5">
              <Each of={archiveDetails().notes} key="index">
                {(note) => <CompactionRichLine text={note()} />}
              </Each>
            </View>
          </If>
        </View>
      </If>
    </View>
  );
}
