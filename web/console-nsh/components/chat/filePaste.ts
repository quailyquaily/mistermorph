// What a paste into the chat composer does (FT197, FT205, FT223): it attaches the files the platform
// delivers with their bytes or names as a file manager's copy does; it makes a copied directory the
// workspace of the next message; and for one path that is only text it asks, with an illustrated
// choice (PasteIntentDialog.tsx). The platform reads the clipboard when the user pastes and gives the
// field's `onPaste` what it held; the app never reads the clipboard itself. A paste never sends.
//
// The text. Where the field can hold a paste's text (the desktop app, feature `pasteIntent`:
// ChatComposer's `holdPasteText`) it goes in once, or not at all, as is decided here, and nothing is
// put in to be taken out again (heldPaste.ts). Elsewhere the platform puts it in as it is pasted: a
// browser without the paths of files it delivers with their bytes (host.js `watchPastes`), the phones
// and an older desktop app whole. So there text is never looked at for paths.
//
// Delivered files. An image, by what it says it is or by its bytes (imagePaste.ts `heldAsImage`), is
// checked and named after its bytes. Any other file is attached as it is, an empty one too.
//
// Named files and directories. Only the desktop app's host can look at this device's disk
// (lib/platform.ts `resolvePastedPaths`, feature `filePaste`); a browser, a phone and an older desktop
// app are asked nothing, so there a path is text. A file manager's copy comes as `file:` URLs (macOS,
// Windows): those are the copied things themselves, and are taken without asking. Text (a file
// manager's copy on Linux too) says nothing of what is meant: one whole absolute local path or local
// `file:` URL (`pastedPathEntries`) that names something is asked about; several, or a path among
// other words, are text. No prose is searched, nothing is expanded, nothing is relative to anything.
// The host takes every entry or none. What is not taken is an ordinary paste, without a word.
//
// One source. A paste's delivered files are all it attaches, then its URLs, and only a paste of
// neither has its text looked at. Text that only names the same things (`textNamesPasted`) is not put
// in beside them; any other text is. The host counts a file named twice once; files are never matched
// by their names.
//
// Budgets. A file over 128 MiB is refused before it is uploaded, and a paste attaches at most
// 256 MiB of files in all, images and others together, in its order: one that would pass it is
// refused, a later one that fits is taken.
//
// Order. Pastes are taken one after another as the user made them, each waiting for the one before
// (its question too), and the files of one keep theirs. The draft, its agent and the paste's place are
// taken when the paste is made: in a browser that is before its files' bytes are read (`start`,
// host.js `watchPastes`), elsewhere the paste comes with them. One whose draft is no longer on screen,
// or whose composer is gone, is dropped without a word, its question closed, its text put nowhere and
// its files given back to the host.
import { platform } from "nsh";
import { hasFeature, isDesktop, pasteID, pasteInserted, type PastedNames, type PastedReference, type PickedFile } from "../../lib/platform";
import type { PasteInsertion } from "./heldPaste";
import { checkImage, HEAD, heldAsImage, isUnnamed, pasteRefusalLines, sniffImage, TAIL, type FileEdges, type PasteRefusal } from "./imagePaste";
import { droppedNames } from "./fileDrop";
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
  /** The text went in as the paste was made, though the field holds its pastes: it is no one's to put in. */
  inserted?: boolean;
  /**
   * How many files the platform left unread as too large (`PasteEvent.tooLarge`, nsh 0.10), when
   * any: on the phone app a file past 128 MiB whose size nobody declared before it was read
   * (android/src/com/longbridge/nsh/InputBox.java), elsewhere one past nsh's own 2 GiB.
   */
  tooLarge?: number;
}

export function pastedContent(event: unknown): PastedContent {
  const { files, uris, text, tooLarge } = (event ?? {}) as { files?: unknown; uris?: unknown; text?: unknown; tooLarge?: unknown };
  const content: PastedContent = {
    files: [...new Set(Array.isArray(files) ? (files as File[]).filter((file) => !!file && typeof file.size === "number") : [])],
    uris: Array.isArray(uris) ? uris.map((uri) => String(uri ?? "")).filter((uri) => uri !== "") : [],
    text: typeof text === "string" ? text : "",
  };
  if (Array.isArray(tooLarge) && tooLarge.length > 0) content.tooLarge = tooLarge.length;
  if (pasteInserted(content.uris)) return { ...content, uris: content.uris.slice(1), inserted: true };
  const id = content.files.length ? pasteID(content.uris) : "";
  return id ? { ...content, uris: content.uris.slice(1), id } : content;
}

/** Whether a paste's paths can be looked at: the desktop app, with a host that does. */
export const filePasteAvailable = () => isDesktop() && hasFeature("filePaste");

/** Whether the composer's field can hold a paste's text until it is known what is meant: the desktop app, with a host that also tells directories. */
export const pasteIntentAvailable = () => filePasteAvailable() && hasFeature("pasteIntent");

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

/* ---------- the text beside a paste's files ---------- */

/** The path a line of text is, on any system, with `/`s: an absolute path, plain or in one pair of quotes, or a `file:` URL; "" for anything else. */
function writtenPath(line: string): string {
  const quoted = /^(["'])(.*)\1$/.exec(line);
  let path = quoted ? quoted[2] : line;
  if (/^file:/i.test(path)) {
    if (!isLocalFileURL(path)) return "";
    try {
      path = decodeURIComponent(path.replace(/^file:(\/\/(localhost)?)?/i, ""));
    } catch {
      return "";
    }
    if (/^\/[a-z]:\//i.test(path)) path = path.slice(1);
  }
  if (isLocalPath(path, true)) path = path.replace(/\\/g, "/");
  else if (!isLocalPath(path, false)) return "";
  return path.normalize("NFC");
}

const baseName = (path: string) => path.slice(path.lastIndexOf("/") + 1);

/**
 * Whether the text of a paste only names the files or directories that came with it, as a clipboard
 * says them again for a text field: each line the path of another one of them, or every one's bare
 * name, or the paths one after another (how the desktop app's platform writes several). Delivered
 * files have no path to compare: there a path's last part is the file's name. Any other text is the
 * user's own. (host.js `textNamesFiles` is the browser's, where this cannot be asked in time.)
 */
export function textNamesPasted(content: Pick<PastedContent, "files" | "uris" | "text">): boolean {
  const lines = content.text.split(/\r?\n/).filter((line) => line.trim() !== "");
  const paths = content.uris.map(writtenPath);
  const files = content.files.map((file) => String(file.name || "").normalize("NFC"));
  if (lines.length === 0 || (paths.length === 0 && files.length === 0)) return false;
  const whole = content.text.normalize("NFC");
  if (paths.length && !paths.includes("") && (whole === paths.join("") || whole.replace(/\\/g, "/") === paths.join(""))) return true;
  const named = [...files, ...paths.map(baseName)].filter((name) => name !== "");
  const left = { paths: paths.filter((path) => path !== ""), files: [...files], names: named };
  const takes = (list: string[], item: string) => {
    const at = list.indexOf(item);
    if (at < 0) return false;
    list.splice(at, 1);
    return true;
  };
  if (lines.every((line) => writtenPath(line) !== "")) {
    return lines.map(writtenPath).every((path) => takes(left.paths, path) || takes(left.files, baseName(path)));
  }
  // An image without a name of its own is called by its platform (`image.png`): no word of the user's is that.
  return lines.length === Math.max(files.length, paths.length) && lines.every((line) => !isUnnamed(line) && takes(left.names, line.normalize("NFC")));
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
  /** Asks the host what the entries name (`resolvePastedPaths`): all of them, or nothing. */
  resolve: (entries: string[]) => Promise<PastedNames>;
  /** Gives a file the host holds back to it (`releaseFile`). */
  release: (file: PickedFile) => void;
  /** Adds the files to the draft and uploads them to the paste's agent, as picked files are; adds them before it returns. */
  takeFiles: (files: (File | PickedFile)[], endpoint: string) => void;
  /** Why a directory of this machine cannot be the next message's workspace here, or "" (the drop's rule). */
  workspaceRefusal?: () => string;
  /** Makes `dir` the workspace of the next message, as choosing one by hand does. */
  takeWorkspace?: (dir: string) => void;
  /**
   * Asks the user what a path that is only text is meant as, and answers once; the returned function
   * closes the question unanswered. Without it such a path is text.
   */
  choose?: (request: PasteChoice, answer: (answer: PasteAnswer) => void) => () => void;
  /** Tells the user why files were not taken. */
  refuse: (text: string, type: "error" | "warning") => void;
  /** The words of a refusal (`pasteRefusalKey`). */
  text: (key: string, values: Record<string, string>) => string;
  /** How long the host may take to look at a paste's paths before it is an ordinary one. */
  resolveTimeoutMs?: number;
}

/** A path that is only text, and what it names. */
export interface PasteChoice {
  kind: "file" | "directory";
  /** The file's or directory's name. */
  name: string;
  /** Whether a file is named as an image (what its bytes are is checked when it is uploaded). */
  image: boolean;
  /** The path as it was pasted, without its frame (blank lines, quotes). */
  path: string;
}

/** `take`: upload the file, or add the workspace; `text`: put the pasted text in; `cancel`: neither. */
export type PasteAnswer = "take" | "text" | "cancel";

/** `text`: an ordinary paste, which attached nothing and said nothing. */
export type PasteOutcome = "taken" | "partial" | "refused" | "stale" | "text" | "cancelled";

const RESOLVE_TIMEOUT_MS = 10_000;

/** A paste's place among the composer's, taken as it is made: what it was made in, then what it held. */
interface PlacedPaste {
  draft: string;
  endpoint: string;
  blocked: string;
  /** What the paste held, or null when nothing of it comes; with its text, where the field holds it. */
  settle: (content: PastedContent | null, insertion?: PasteInsertion) => void;
  outcome: Promise<PasteOutcome>;
}

const NOTHING: PastedNames = { ok: false, directories: [] };

/**
 * A composer's handling of pastes: checked one after another, attached in the order of the pastes.
 * Delivered files that are not taken are refused with a reason; a paste that only names files is an
 * ordinary paste, in silence, unless everything it names can be had. Never sent. The returned
 * function resolves once the paste is handled; `insertion` is the paste's text where the field holds
 * it, which is put in or dropped here, once. A browser's paste with files is told by its id before
 * its bytes are read (`start`), and once nothing more comes of it (`end`); `recheck` closes a question
 * whose draft is no longer the one on screen, `close` ends them all.
 */
export function createComposerPaste(host: ComposerPasteHost) {
  let queue: Promise<unknown> = Promise.resolve();
  let numbered = 0;
  const nextNumber = () => ++numbered;

  const giveBack = (files: PastedReference[]) => {
    for (const file of files) host.release(file);
  };
  const giveBackAll = (named: PastedNames) => giveBack(named.ok ? named.files : []);

  /** The host's answer, or none once it takes too long (a disk that hangs); a later one goes back. */
  function resolved(entries: string[]): Promise<PastedNames> {
    return new Promise((settle) => {
      let late = false;
      const timer = setTimeout(() => {
        late = true;
        settle(NOTHING);
      }, host.resolveTimeoutMs ?? RESOLVE_TIMEOUT_MS);
      Promise.resolve()
        .then(() => host.resolve(entries))
        .catch(() => NOTHING)
        .then((named) => {
          clearTimeout(timer);
          if (late) giveBackAll(named);
          else settle(named);
        });
    });
  }

  const current = (placed: PlacedPaste) => placed.draft !== "" && placed.draft === host.draft() && placed.endpoint === host.endpoint();

  /** Attaches files. `asText`: what a paste that only named them is where files are not taken now; without it they are owed a reason. */
  async function take(files: PastedFile[], placed: PlacedPaste, asText?: () => void): Promise<PasteOutcome> {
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
      if (asText) {
        asText();
        return "text";
      }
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

  // Every paste that is not done.
  const waiting = new Set<PlacedPaste>();

  /** The workspace of the next message is part of what a draft is: the pastes that wait were made in this one, and stay its own. */
  function takeWorkspace(dir: string) {
    const before = host.draft();
    host.takeWorkspace?.(dir);
    const after = host.draft();
    for (const placed of waiting) if (placed.draft === before) placed.draft = after;
  }

  /** Why a directory cannot be taken now, said; or false. */
  function directoryRefused(): boolean {
    const refusal = host.takeWorkspace ? (host.workspaceRefusal?.() ?? "") : host.text("chat_paste_workspace_unavailable", {});
    if (refusal) host.refuse(refusal, "error");
    return refusal !== "";
  }

  // The question on screen.
  let asking: { placed: PlacedPaste; cancel: () => void } | null = null;

  function ask(request: PasteChoice, placed: PlacedPaste): Promise<PasteAnswer> {
    const choose = host.choose;
    if (!choose) return Promise.resolve("text");
    return new Promise((settle) => {
      let close: (() => void) | undefined;
      const question = { placed, cancel: () => close?.() };
      const answered = (answer: PasteAnswer) => {
        if (asking === question) asking = null;
        settle(answer);
      };
      question.cancel = () => {
        close?.();
        answered("cancel");
      };
      asking = question;
      close = choose(request, answered);
    });
  }

  /** A file manager's copy: what it names is meant. Only text that says the same again waits for it. */
  async function takeCopied(named: PastedNames, placed: PlacedPaste, insertion?: PasteInsertion): Promise<PasteOutcome> {
    if (!named.ok) {
      if (named.directories.length === 0) {
        insertion?.insert();
        return "text";
      }
      insertion?.drop();
      host.refuse(host.text("chat_paste_multiple_directories", { names: droppedNames(named.directories) }), "error");
      return "refused";
    }
    if (named.directory) {
      insertion?.drop();
      if (directoryRefused()) {
        giveBackAll(named);
        return "refused";
      }
      // The workspace first: the files are uploaded into the workspace the message will use.
      takeWorkspace(named.directory);
      return named.files.length ? take(named.files, placed) : "taken";
    }
    const outcome = await take(named.files, placed, () => insertion?.insert());
    if (outcome !== "text") insertion?.drop();
    return outcome;
  }

  /** A path that is only text, and names something: the user says what is meant. */
  async function takeAsked(entry: string, named: PastedNames & { ok: true }, placed: PlacedPaste, insertion: PasteInsertion): Promise<PasteOutcome> {
    const [file] = named.files;
    const name = file ? String(file.name || "") : baseName(named.directory.replace(/\\/g, "/"));
    const request: PasteChoice = { kind: file ? "file" : "directory", name, image: !!file && /^image\//i.test(String(file.type || "")), path: entry };
    const answer = await ask(request, placed);
    if (answer === "take" && file && current(placed)) {
      insertion.drop();
      return take(named.files, placed);
    }
    giveBackAll(named);
    if (!current(placed)) {
      insertion.drop();
      return "stale";
    }
    if (answer === "text") {
      insertion.insert();
      return "text";
    }
    insertion.drop();
    if (answer === "cancel") return "cancelled";
    // As it is now: the question may have stood for a while.
    const now = await resolved([entry]);
    giveBackAll(now);
    if (!current(placed)) return "stale";
    const blocked = host.blocked();
    if (blocked) {
      host.refuse(blocked, "warning");
      return "refused";
    }
    if (!now.ok || now.directory !== named.directory) {
      host.refuse(host.text("chat_paste_workspace_gone", { name }), "error");
      return "refused";
    }
    if (directoryRefused()) return "refused";
    takeWorkspace(named.directory);
    return "taken";
  }

  async function handle(content: PastedContent, placed: PlacedPaste, insertion?: PasteInsertion): Promise<PasteOutcome> {
    if (!current(placed)) {
      insertion?.drop();
      return "stale";
    }
    if (content.files.length) return take(content.files, placed);
    // Blocked while it waited for the paste before it: the disk is not looked at.
    if (host.blocked()) {
      insertion?.insert();
      return "text";
    }
    const entries = pastedPathEntries(content);
    const named = await resolved(entries);
    if (!current(placed)) {
      giveBackAll(named);
      insertion?.drop();
      return "stale";
    }
    if (host.blocked() || (named.ok && named.files.length === 0 && !named.directory)) {
      giveBackAll(named);
      insertion?.insert();
      return "text";
    }
    if (content.uris.length) return takeCopied(named, placed, insertion);
    if (!insertion) {
      giveBackAll(named);
      return "text";
    }
    if (!named.ok) {
      insertion.insert();
      return "text";
    }
    return takeAsked(entries[0], named, placed, insertion);
  }

  // Told, and not yet here: by their ids.
  const made = new Map<string, PlacedPaste>();

  /** Takes the next place, in the draft on screen now. */
  function place(): PlacedPaste {
    let settle!: PlacedPaste["settle"];
    const arrival = new Promise<{ content: PastedContent | null; insertion?: PasteInsertion }>((resolve) => {
      settle = (content, insertion) => resolve({ content, insertion });
    });
    const placed = { draft: host.draft(), endpoint: host.endpoint(), blocked: host.blocked(), settle } as PlacedPaste;
    waiting.add(placed);
    placed.outcome = queue.then(async (): Promise<PasteOutcome> => {
      try {
        const { content, insertion } = await arrival;
        return content ? await handle(content, placed, insertion) : "stale";
      } finally {
        waiting.delete(placed);
      }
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

  /** The draft, the agent or what the composer takes may have changed: a question of before is closed. */
  function recheck() {
    if (asking && (!current(asking.placed) || host.blocked())) asking.cancel();
  }

  /** The composer is gone: so is every paste still to come, and the question on screen. */
  function close() {
    for (const id of [...made.keys()]) end(id);
    asking?.cancel();
  }

  function paste(content: PastedContent, insertion?: PasteInsertion): Promise<PasteOutcome> {
    const { files, uris, text } = content;
    const namesFiles = !!(files.length || uris.length);
    // Text that says nothing of the files beside it is the user's own, whatever comes of them.
    if (namesFiles && insertion && text !== "" && !textNamesPasted(content)) {
      insertion.insert();
      insertion = undefined;
    }
    if (files.length) insertion?.drop();
    // Only the field that holds a paste's text can ask about it, and only about one path.
    const entries = files.length || !host.pathsAvailable() ? [] : pastedPathEntries(content);
    if (!files.length && !(uris.length ? entries.length : insertion && entries.length === 1)) {
      insertion?.insert();
      return Promise.resolve("text");
    }
    // Named and checked as the paste was made. An id that was not told here is of another page's time.
    const placed = content.id ? made.get(content.id) : place();
    if (content.id) made.delete(content.id);
    if (!placed) return Promise.resolve("stale");
    const blocked = current(placed) ? placed.blocked : "";
    placed.settle(blocked || !current(placed) ? null : content, insertion);
    if (!blocked) {
      if (!current(placed)) insertion?.drop();
      return placed.outcome;
    }
    if (files.length === 0) {
      insertion?.insert();
      return Promise.resolve("text");
    }
    host.refuse(blocked, "warning");
    return Promise.resolve("refused");
  }

  return Object.assign(paste, { start, end, recheck, close });
}
