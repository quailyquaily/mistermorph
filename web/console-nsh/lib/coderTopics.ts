// Direct-coder topics (FT308): Console conversations bound directly to a local coding CLI
// (Codex, Claude Code, Antigravity CLI, Grok Build, GitHub Copilot, or Muse Code) without outer Morph LLM turns.
import claudeLogo from "../assets/model-vendors/claude.svg";
import copilotLogo from "../assets/model-vendors/copilot.svg";
import geminiLogo from "../assets/model-vendors/gemini.png";
import metaLogo from "../assets/model-vendors/meta.svg";
import openaiLogo from "../assets/model-vendors/openai.svg";
import xaiLogo from "../assets/model-vendors/xai.svg";
import { CODERS } from "../components/observe/coder-quota";

export const CODER_PROFILE_PREFIX = "coder:";

export type CoderBackend = (typeof CODERS)[number]["backend"];

export interface CoderMeta {
  backend: CoderBackend;
  title: string;
  logo: any;
}

export interface TopicCoderInfo {
  backend: CoderBackend;
  workspaceDir: string;
  sessionID: string;
  bypassApprovals: boolean;
}

const LOGOS: Record<CoderBackend, any> = {
  codex: openaiLogo,
  claude: claudeLogo,
  agy: geminiLogo,
  grok: xaiLogo,
  copilot: copilotLogo,
  muse: metaLogo,
};

export function coderMeta(raw: unknown): CoderMeta | null {
  const backend = String(raw ?? "").trim().toLowerCase();
  const entry = CODERS.find((item) => item.backend === backend);
  if (!entry) return null;
  return {
    backend: entry.backend,
    title: entry.title,
    logo: LOGOS[entry.backend],
  };
}

export function coderMetaByTitleOrBackend(raw: unknown): CoderMeta | null {
  const direct = coderMeta(raw);
  if (direct) return direct;
  const label = String(raw ?? "").trim().toLowerCase();
  if (!label) return null;
  const entry = CODERS.find((item) => item.title.toLowerCase() === label);
  return entry ? coderMeta(entry.backend) : null;
}

export function coderProfileValue(backend: CoderBackend): string {
  return `${CODER_PROFILE_PREFIX}${backend}`;
}

export function coderBackendOfProfileValue(raw: unknown): CoderBackend | "" {
  const text = String(raw ?? "").trim().toLowerCase();
  if (!text.startsWith(CODER_PROFILE_PREFIX)) return "";
  const meta = coderMeta(text.slice(CODER_PROFILE_PREFIX.length));
  return meta ? meta.backend : "";
}

export function topicCoder(topic: any): TopicCoderInfo | null {
  const raw = topic?.coder;
  if (!raw || typeof raw !== "object") return null;
  const meta = coderMeta(raw.backend);
  if (!meta) return null;
  return {
    backend: meta.backend,
    workspaceDir: String(raw.workspace_dir ?? raw.workspaceDir ?? "").trim(),
    sessionID: String(raw.session_id ?? raw.sessionID ?? "").trim(),
    bypassApprovals: raw.bypass_approvals === true || raw.bypassApprovals === true,
  };
}
