// What a paste into the chat composer attaches (FT197, FT205): the files the platform delivers with
// their bytes, or, in the desktop app, the local files the paste names. The platform reads the
// clipboard when the user pastes and gives the field's `onPaste` what it held; the app never reads
// the clipboard itself. The text of a paste goes into the field as before (nsh's `pasteBehavior`
// "insert") and stays there: a paste adds attachments, takes nothing away and never sends.
//
// Delivered files. An image, by what it says it is or by its bytes (imagePaste.ts `heldAsImage`), is
// checked and named after its bytes. Any other file is attached as it is, an empty one too.
//
// Named files. Only the desktop app's host can look at this device's disk (lib/platform.ts
// `resolvePastedPaths`, feature `filePaste`); a browser, a phone and an older desktop app are asked
// nothing, so there a path is text. A file manager's copy comes as `file:` URLs (macOS, Windows) or
// as text (Linux). Text is taken only when all of it is absolute local paths or local `file:` URLs, a
// line each (`pastedPathEntries`): no prose is searched, nothing is expanded, nothing is relative to
// anything. The host takes every entry or none, each a readable regular file of this device. What is
// not taken is an ordinary paste, without a word.
//
// One source. Whether a delivered file and a path beside it are the same file cannot be told, so a
// paste's delivered files are all it attaches, then its URLs, and only a paste of neither has its
// text looked at. The host counts a file named twice once; files are never matched by their names.
//
// Budgets. A file over 128 MiB is refused before it is uploaded, and a paste attaches at most
// 256 MiB of files in all, images and others together, in its order: one that would pass it is
// refused, a later one that fits is taken.
//
// Order. Pastes are taken one after another as the user made them, each waiting for the one before,
// and the files of one keep theirs. The draft, its agent and the paste's place are taken when the
// paste is made: in a browser that is before its files' bytes are read (`start`, host.js
// `watchPastes`), elsewhere the paste comes with them. One whose draft is no longer on screen, or
// whose composer is gone, is dropped without a word, its files given back to the host.
import { platform } from "nsh";
import { hasFeature, isDesktop, pasteID, type PastedReference, type PickedFile } from "../../lib/platform";
import { checkImage, HEAD, heldAsImage, isUnnamed, pasteRefusalLines, sniffImage, TAIL, type FileEdges, type PasteRefusal } from "./imagePaste";
import { PASTE_BATCH_MAX_BYTES, UPLOAD_MAX_FILE_BYTES } from "./uploads";

/** What a paste held, as the field's `onPaste` says it. */
export interface PastedContent {
  /** Files with their bytes, in the paste's order, each once. */
  files: File[];
  /** `file:` URLs of files copied in a file manager. */
  uris: string[];
  text: string;
  /** The paste's id, when it was told as it was made and its bytes were read since (`start`). */
  id?: string;
}

export function pastedContent(event: unknown): PastedContent {
  const { files, uris, text } = (event ?? {}) as { files?: unknown; uris?: unknown; text?: unknown };
  const content: PastedContent = {
    files: [...new Set(Array.isArray(files) ? (files as File[]).filter((file) => !!file && typeof file.size === "number") : [])],
    uris: Array.isArray(uris) ? uris.map((uri) => String(uri ?? "")).filter((uri) => uri !== "") : [],
    text: typeof text === "string" ? text : "",
  };
  const id = content.files.length ? pasteID(content.uris) : "";
  return id ? { ...content, uris: content.uris.slice(1), id } : content;
}

/** Whether a paste's paths can be looked at: the desktop app, with a host that does. */
export const filePasteAvailable = () => isDesktop() && hasFeature("filePaste");

/* ---------- the paths of a paste ---------- */

/** The most files one paste names (the host's own bound, desktop/nsh/src/paste.rs). */
export const PASTE_MAX_ENTRIES = 100;
/** Text longer than this names no files. */
const MAX_TEXT = 256 * 1024;

// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f-\u009f]/;

/** A `file:` URL that names a file of this device by its words: no remote host, query or fragment, escapes well formed. */
function isLocalFileURL(text: string): boolean {
  return /^file:(\/\/(localhost)?)?\/[^/]/i.test(text) && !/[\s?#\\]/.test(text) && !/%(?![0-9a-f]{2})/i.test(text);
}

/** An absolute path as this host writes them: drive-rooted on Windows, from `/` elsewhere; never a share. */
function isLocalPath(text: string, windows: boolean): boolean {
  return windows ? /^[a-z]:[\\/][^\\/]/i.test(text) : /^\/[^/]/.test(text);
}

/** What a line of text names, or "": a local file URL, or an absolute path, plain or in one pair of quotes. */
function lineEntry(line: string, windows: boolean): string {
  if (CONTROL.test(line)) return "";
  if (isLocalFileURL(line)) return line;
  const quote = line[0];
  if (quote === '"' || quote === "'") {
    const inner = line.slice(1, -1);
    return line.length > 2 && line.endsWith(quote) && !inner.includes(quote) && isLocalPath(inner, windows) ? inner : "";
  }
  return isLocalPath(line, windows) ? line : "";
}

/**
 * The files a paste names, as the host is asked for them: its `file:` URLs, or its text when every
 * line of it that is not blank is one absolute local path or local `file:` URL. Empty when the
 * paste is anything else. Only the words are looked at here; the host looks at the files.
 */
export function pastedPathEntries(content: Pick<PastedContent, "uris" | "text">, windows = platform.os === "windows"): string[] {
  let entries: string[];
  if (content.uris.length) {
    if (!content.uris.every((uri) => !CONTROL.test(uri) && isLocalFileURL(uri))) return [];
    entries = content.uris;
  } else {
    if (content.text.length > MAX_TEXT) return [];
    entries = content.text
      .split(/\r?\n/)
      .filter((line) => line.trim() !== "")
      .map((line) => lineEntry(line, windows));
    if (entries.includes("")) return [];
  }
  return entries.length <= PASTE_MAX_ENTRIES ? entries : [];
}

/* ---------- what a paste's files are attached as ---------- */

/** A file of a paste: delivered with its bytes, or held by the host. */
export type PastedFile = File | PastedReference;

const isReference = (file: PastedFile): file is PastedReference => Array.isArray((file as PastedReference).head);

export interface CheckedPaste {
  /** The files to attach, in the paste's order, the images named and typed after their bytes. */
  accepted: (File | PickedFile)[];
  refused: PasteRefusal[];
}

export interface CheckOptions {
  /** The most bytes of one file (UPLOAD_MAX_FILE_BYTES). */
  maxBytes?: number;
  /** The most bytes of the paste's accepted files together (PASTE_BATCH_MAX_BYTES). */
  maxBatchBytes?: number;
  /** The number the next unnamed file is named after (`clipboard-image-<n>.png`). */
  nextNumber?: () => number;
}

async function bytesOf(blob: Blob, start: number, end: number): Promise<Uint8Array> {
  return new Uint8Array(await blob.slice(start, end).arrayBuffer());
}

async function edgesOf(file: PastedFile, size: number): Promise<FileEdges> {
  if (isReference(file)) return { head: new Uint8Array(file.head), tail: new Uint8Array(file.tail) };
  if (size <= 0) return { head: new Uint8Array(), tail: new Uint8Array() };
  const head = await bytesOf(file, 0, Math.min(HEAD, size));
  return { head, tail: size > HEAD ? await bytesOf(file, Math.max(0, size - TAIL), size) : head };
}

const EXTENSIONS: Record<string, string> = {
  "application/pdf": ".pdf",
  "application/zip": ".zip",
  "application/json": ".json",
  "text/plain": ".txt",
  "text/html": ".html",
  "text/csv": ".csv",
  "text/markdown": ".md",
};

/** The name an ordinary file is attached as: its own, or one after its type for a file without one. */
function ordinaryName(file: PastedFile, nextNumber: () => number): string {
  const name = String(file.name || "").trim().replace(/[\\/]/g, "_");
  if (isReference(file) || !isUnnamed(name)) return name || "file";
  return `clipboard-file-${nextNumber()}${EXTENSIONS[String(file.type || "").split(";")[0].trim().toLowerCase()] ?? ""}`;
}

/** The file as it is attached: under `name` and `type`, without the bytes the check read. */
function attached(file: PastedFile, name: string, type: string): File | PickedFile {
  if (!isReference(file)) return name === file.name && type === file.type ? file : new File([file], name, { type });
  const { head: _head, tail: _tail, ...held } = file;
  return name === held.name ? held : { ...held, name, type, uploadName: name };
}

/**
 * Looks at a paste's files, at most the first and last bytes of each: the images that hold together
 * and every other file are accepted in their order while each, and all of them together, stay within
 * the budgets; the rest are refused with their reasons.
 */
export async function checkPastedFiles(files: PastedFile[], options: CheckOptions = {}): Promise<CheckedPaste> {
  const maxBytes = options.maxBytes ?? UPLOAD_MAX_FILE_BYTES;
  const maxBatchBytes = options.maxBatchBytes ?? PASTE_BATCH_MAX_BYTES;
  let counter = 0;
  const nextNumber = options.nextNumber ?? (() => ++counter);
  const edges = await Promise.all(files.map((file) => edgesOf(file, Number(file.size) || 0).catch(() => null)));
  const accepted: (File | PickedFile)[] = [];
  const refused: PasteRefusal[] = [];
  let total = 0;
  files.forEach((file, index) => {
    const name = String(file.name || "").trim();
    const size = Number(file.size) || 0;
    const read = edges[index];
    if (!read) {
      refused.push({ name, reason: "unreadable" });
      return;
    }
    const onDisk = isReference(file);
    const image = heldAsImage({ name, type: file.type, kind: sniffImage(read.head), onDisk }) ? checkImage({ name, size, edges: read, onDisk }) : null;
    if (image && "refusal" in image) {
      refused.push(image.refusal);
      return;
    }
    if (size > maxBytes) {
      refused.push({ name, reason: "too_large" });
      return;
    }
    if (total + size > maxBatchBytes) {
      refused.push({ name, reason: "batch_too_large" });
      return;
    }
    total += size;
    accepted.push(image ? attached(file, image.name(nextNumber), image.type) : attached(file, ordinaryName(file, nextNumber), file.type));
  });
  return { accepted, refused };
}

/* ---------- a composer's pastes ---------- */

/** What a composer's paste handling works with (the chat page's controller; fakes in tests). */
export interface ComposerPasteHost {
  /**
   * Names the draft on screen now (as the drop's), "" once there is none (the page was left): a paste
   * is applied only to the draft it was made in.
   */
  draft: () => string;
  /** The agent the draft's files are uploaded to now. */
  endpoint: () => string;
  /** Why the composer takes no files now (editing, sending, no agent), or "". */
  blocked: () => string;
  /** Whether the paths of a paste can be looked at here (`filePasteAvailable`). */
  pathsAvailable: () => boolean;
  /** Asks the host for the files the entries name (`resolvePastedPaths`): all of them, or none. */
  resolve: (entries: string[]) => Promise<PastedReference[]>;
  /** Gives a file the host holds back to it (`releaseFile`). */
  release: (file: PickedFile) => void;
  /** Adds the files to the draft and uploads them to the paste's agent, as picked files are; adds them before it returns. */
  takeFiles: (files: (File | PickedFile)[], endpoint: string) => void;
  /** Tells the user why files were not taken. */
  refuse: (text: string, type: "error" | "warning") => void;
  /** The words of a refusal (`pasteRefusalKey`). */
  text: (key: string, values: Record<string, string>) => string;
  /** How long the host may take to look at a paste's paths before it is an ordinary one. */
  resolveTimeoutMs?: number;
}

/** `text`: an ordinary paste, which attached nothing and said nothing. */
export type PasteOutcome = "taken" | "partial" | "refused" | "stale" | "text";

const RESOLVE_TIMEOUT_MS = 10_000;

/** A paste's place among the composer's, taken as it is made: what it was made in, then what it held. */
interface PlacedPaste {
  draft: string;
  endpoint: string;
  blocked: string;
  /** What the paste held, or null when nothing of it comes. */
  settle: (content: PastedContent | null) => void;
  outcome: Promise<PasteOutcome>;
}

/**
 * A composer's handling of pastes: checked one after another, attached in the order of the pastes.
 * Delivered files that are not taken are refused with a reason; a paste that only names files is an
 * ordinary paste, in silence, unless every file it names can be had. Never sent. The returned
 * function resolves once the paste is handled. A browser's paste with files is told by its id before
 * its bytes are read (`start`), and once nothing more comes of it (`end`); `close` ends them all.
 */
export function createComposerPaste(host: ComposerPasteHost) {
  let queue: Promise<unknown> = Promise.resolve();
  let numbered = 0;
  const nextNumber = () => ++numbered;

  const giveBack = (files: PastedReference[]) => {
    for (const file of files) host.release(file);
  };

  /** The host's answer, or none once it takes too long (a disk that hangs); a later one goes back. */
  function resolved(entries: string[]): Promise<PastedReference[]> {
    return new Promise((settle) => {
      let late = false;
      const timer = setTimeout(() => {
        late = true;
        settle([]);
      }, host.resolveTimeoutMs ?? RESOLVE_TIMEOUT_MS);
      Promise.resolve()
        .then(() => host.resolve(entries))
        .catch(() => [] as PastedReference[])
        .then((files) => {
          clearTimeout(timer);
          if (late) giveBack(files);
          else settle(files);
        });
    });
  }

  const current = (placed: PlacedPaste) => placed.draft !== "" && placed.draft === host.draft() && placed.endpoint === host.endpoint();

  async function take(files: PastedFile[], placed: PlacedPaste): Promise<PasteOutcome> {
    const references = files.filter(isReference);
    const checked = await checkPastedFiles(files, { nextNumber });
    if (!current(placed)) {
      giveBack(references);
      return "stale";
    }
    // What held as the paste came may not hold now (a send began, an edit opened).
    const blocked = host.blocked();
    if (blocked) {
      giveBack(references);
      // A path is text where files are not taken; a file that was pasted is owed a reason.
      if (references.length) return "text";
      host.refuse(blocked, "warning");
      return "refused";
    }
    const kept = new Set(checked.accepted.map((file) => (file as PickedFile).id));
    giveBack(references.filter((file) => !kept.has(file.id)));
    if (checked.accepted.length) host.takeFiles(checked.accepted, placed.endpoint);
    if (checked.refused.length) host.refuse(pasteRefusalLines(checked.refused, host.text).join("\n"), "error");
    if (!checked.accepted.length) return "refused";
    return checked.refused.length ? "partial" : "taken";
  }

  // Told, and not yet here: by their ids.
  const made = new Map<string, PlacedPaste>();

  /** Takes the next place, in the draft on screen now. */
  function place(): PlacedPaste {
    let settle!: PlacedPaste["settle"];
    const arrival = new Promise<PastedContent | null>((resolve) => {
      settle = resolve;
    });
    const placed = { draft: host.draft(), endpoint: host.endpoint(), blocked: host.blocked(), settle } as PlacedPaste;
    placed.outcome = queue.then(async (): Promise<PasteOutcome> => {
      const content = await arrival;
      if (!content || !current(placed)) return "stale";
      if (content.files.length) return take(content.files, placed);
      // Blocked while it waited for the paste before it: the disk is not looked at.
      if (host.blocked()) return "text";
      const references = await resolved(pastedPathEntries(content));
      return references.length ? take(references, placed) : "text";
    });
    queue = placed.outcome.catch(() => undefined);
    return placed;
  }

  function end(id: string) {
    made.get(id)?.settle(null);
    made.delete(id);
  }

  /** A paste with files is being made: what the user pastes into is the draft on screen now. */
  function start(id: string) {
    // One whose draft is gone comes to nothing, however long it is read: it holds up no other.
    for (const [earlier, placed] of made) if (!current(placed)) end(earlier);
    if (!made.has(id)) made.set(id, place());
  }

  /** The composer is gone: so is every paste still to come. */
  function close() {
    for (const id of [...made.keys()]) end(id);
  }

  function paste(content: PastedContent): Promise<PasteOutcome> {
    const { files } = content;
    if (files.length === 0 && !(host.pathsAvailable() && pastedPathEntries(content).length)) return Promise.resolve("text");
    // Named and checked as the paste was made. An id that was not told here is of another page's time.
    const placed = content.id ? made.get(content.id) : place();
    if (content.id) made.delete(content.id);
    if (!placed) return Promise.resolve("stale");
    const blocked = current(placed) ? placed.blocked : "";
    placed.settle(blocked || !current(placed) ? null : content);
    if (!blocked) return placed.outcome;
    if (files.length === 0) return Promise.resolve("text");
    host.refuse(blocked, "warning");
    return Promise.resolve("refused");
  }

  return Object.assign(paste, { start, end, close });
}
