// What the composer holds besides its text: the files attached to each conversation's draft (some of
// them still uploading) and the workspace chosen for the next message. A chat page's controller holds
// them for as long as it is there, and they go with it: the picked files back to the host. One page is
// a side step, not a way out: managing the workspaces from Solo (pages/solo/SoloWorkspacesPage.tsx).
// Its drafts are kept for the agent's next chat page, which takes them as they are by then: an upload
// that ended meanwhile has ended in them. (The text is kept anyway: lib/core/chat-draft-memory.js.)
import { signal } from "nsh";
import type { ComposerFileItem } from "../components/chat/ChatComposer";
import { isPickedFile } from "../components/chat/filePreview";
import { clearChatDrafts } from "./core/chat-draft-memory.js";
import { forgetLastTopicIDs } from "./core/chat-topic-memory.js";
import { releaseFile } from "./platform";

export class ComposerDrafts {
  /** By the draft's key (composerFileDraftKey). */
  readonly files = new Map<string, ComposerFileItem[]>();
  /** The workspace of the next message, and the key of the draft it was chosen for. */
  readonly workspaceDir = signal("");
  workspaceKey = "";
  private readonly holders = new Set<(key: string) => void>();

  /** Holds the drafts; `changed` hears the key of each one whose files changed. */
  hold(changed: (key: string) => void) {
    this.holders.add(changed);
    return () => {
      this.holders.delete(changed);
    };
  }

  get held() {
    return this.holders.size > 0;
  }

  notify(key: string) {
    for (const changed of [...this.holders]) changed(key);
  }

  /** The drafts are gone: their picked files go back to the host. */
  release() {
    for (const items of this.files.values()) {
      for (const item of items) if (isPickedFile(item.sourceFile)) releaseFile(item.sourceFile);
    }
    this.files.clear();
    this.workspaceDir.set("");
  }
}

/** By agent: the drafts no chat page holds now. */
const kept = new Map<string, ComposerDrafts>();

/** The agent's kept drafts, or new ones. */
export function takeComposerDrafts(endpointRef: string): ComposerDrafts {
  const drafts = kept.get(endpointRef) ?? new ComposerDrafts();
  kept.delete(endpointRef);
  return drafts;
}

/** Keeps `drafts` for the agent's next chat page. */
export function keepComposerDrafts(endpointRef: string, drafts: ComposerDrafts) {
  if (!endpointRef) return;
  const before = kept.get(endpointRef);
  if (before && before !== drafts) before.release();
  kept.set(endpointRef, drafts);
}

/** A holder has gone: the drafts with it, unless they are kept or another page has taken them. */
export function dropComposerDrafts(drafts: ComposerDrafts) {
  if (drafts.held || [...kept.values()].includes(drafts)) return;
  drafts.release();
}

/**
 * Logged out, or pointed at another server: nothing written in the session is kept for another,
 * the drafts' files, their text, and the topic each agent's chat was last on. A session the console
 * rejected (a 401) is not that: the same person logs in again and finds the draft.
 */
export function forgetKeptComposerDrafts() {
  for (const drafts of kept.values()) drafts.release();
  kept.clear();
  clearChatDrafts();
  forgetLastTopicIDs();
}
