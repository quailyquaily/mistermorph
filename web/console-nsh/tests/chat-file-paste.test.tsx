// FT205: ordinary files, and (in the desktop app) existing local files named by a path, pasted into
// the chat composer (components/chat/filePaste.ts). They become pending attachments through the
// upload every picked file takes, beside FT197's images (tests/chat-image-paste.test.tsx); the paste's
// text goes into the field as before and stays; a paste that names no file to be had is an ordinary
// paste, in silence; nothing is sent.
//
// Headless: `app.paste` hands the field nsh's paste event, and the desktop host is a stand-in. What
// the real host takes for a file is tested on a real disk in desktop/nsh/src/paste.rs; a real browser
// ClipboardEvent is in tests/chat-image-paste-web.test.tsx. None is the operating system's clipboard.
import { expect, open, test } from "nsh/test";
import type { App } from "nsh/test";
import { watchPastes } from "../host.js";
import { checkPastedFiles, createComposerPaste, pastedPathEntries, PASTE_MAX_ENTRIES, type ComposerPasteHost } from "../components/chat/filePaste";
import { uploadFailure } from "../components/chat/uploads";
import type { PastedReference } from "../lib/platform";
import { localEndpoint, openConsole, type ApiRequest } from "./harness";

const FIXTURES = "tests/fixtures/paste";
const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }, { id: "topic-2", title: "Other", created_at: NOW, updated_at: NOW }] } };
const FEATURES = ["pickFile", "saveFile", "pickDirectory", "fileDrop", "filePaste"];
const REMOTE = { endpoint_ref: "ep_remote", name: "Remote", url: "https://agent.example.com", connected: true, agent_name: "Atlas", mode: "console", can_submit: true, avatar_url: "" };

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const ascii = (text: string) => [...text].map((c) => c.charCodeAt(0));
const PNG_HEAD = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 0x49, 0x48, 0x44, 0x52];
const PNG_END = [0, 0, 0, 0, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82];
const raw = (name: string, bytes: number[], type = "") => new File([new Uint8Array(bytes)], name, { type });
const reference = (id: string, name: string, size = 4, head: number[] = [1, 2, 3, 4], tail = head): PastedReference => ({ id, name, size, type: "", preview: "", head, tail });

/* ---------- what text names files ---------- */

test("only text that is nothing but absolute local paths or local file URLs names files", () => {
  const unix = (text: string) => pastedPathEntries({ uris: [], text }, false);
  for (const path of ["/tmp/a.txt", "/tmp/a b/文 📁.txt", "/tmp/100%25.txt", "/tmp/it's here", "/tmp/ends in space ", "file:///tmp/a%20b.txt", "file://localhost/tmp/a", "file:/tmp/a"]) {
    expect(unix(path)).toEqual([path]);
  }
  // One pair of quotes and the lines' ends are framing.
  expect(unix('"/tmp/a b.txt"')).toEqual(["/tmp/a b.txt"]);
  expect(unix("'/tmp/a \"b\".txt'\n")).toEqual(['/tmp/a "b".txt']);
  expect(unix("/tmp/a\r\n\r\n'/tmp/b c'\nfile:///tmp/d\n")).toEqual(["/tmp/a", "/tmp/b c", "file:///tmp/d"]);
  for (const text of [
    "", "  \n", "a.txt", "./a", "../a", "~/a", "~", "$HOME/a", "${HOME}/a", "*.txt", "cat /tmp/a", "see /tmp/a.txt please", "/", "//server/share/a", "\\\\server\\share\\a",
    "C:\\Users\\a.txt", "C:/a.txt", '"/tmp/a', "'/tmp/a\"", "'/tmp/a' '/tmp/b'", "''", '"file:///tmp/a"', '"relative"', " /tmp/a", "/tmp/a\0", "/tmp/a\tb", "/tmp/a\rb", "/tmp/a\u0085",
    "https://example.com/a", "http://localhost/a", "data:text/plain,hi", "javascript:alert(1)", "content://media/1", "smb://server/a", "ftp://server/a",
    "file://server/share/a", "file://127.0.0.1/a", "file:////server/a", "file:\\\\server\\a", "file:///tmp/%zz", "file:///tmp/a%2", "file:///tmp/a b", "file:///tmp/a?x", "file:///tmp/a#x", "file:a", "file:///",
    // One line that names nothing makes the whole of it text.
    "/tmp/a\nand this", "/tmp/a\n./b", "First:\n/tmp/a", "/tmp/a\nfile://server/b",
  ]) {
    expect(unix(text)).toEqual([]);
  }
  const windows = (text: string) => pastedPathEntries({ uris: [], text }, true);
  expect(windows("C:\\Users\\a b.txt")).toEqual(["C:\\Users\\a b.txt"]);
  expect(windows('"d:/a%20b.txt"')).toEqual(["d:/a%20b.txt"]);
  expect(windows("file:///C:/a%20b.txt")).toEqual(["file:///C:/a%20b.txt"]);
  for (const text of ["/tmp/a", "C:a.txt", "C:\\", "\\\\server\\share\\a", "//server/share/a", "\\\\?\\C:\\a", "\\\\.\\pipe\\a", "file://server/share/a", "%USERPROFILE%\\a"]) expect(windows(text)).toEqual([]);

  // A file manager's URLs name the files; the text beside them (the names, the paths) is text.
  expect(pastedPathEntries({ uris: ["file:///tmp/b", "file:///tmp/a"], text: "/tmp/c" }, false)).toEqual(["file:///tmp/b", "file:///tmp/a"]);
  expect(pastedPathEntries({ uris: ["file:///tmp/b", "file://server/a"], text: "/tmp/c" }, false)).toEqual([]);
  // A name's own backslash and percent signs reach the host as the copy wrote them.
  expect(pastedPathEntries({ uris: ["file:///tmp/a%5Cb.txt", "file:///tmp/100%25%2541"], text: "" }, false)).toEqual(["file:///tmp/a%5Cb.txt", "file:///tmp/100%25%2541"]);
  // A copied path without a URL (the desktop app says `file:`) is not left out of the copy, nor is its text looked at instead.
  expect(pastedPathEntries({ uris: ["file:///tmp/b", "file:"], text: "/tmp/c" }, false)).toEqual([]);
  expect(pastedPathEntries({ uris: ["file:"], text: "/tmp/c" }, false)).toEqual([]);
  // As many as the host takes, no more.
  const many = (count: number) => Array.from({ length: count }, (_, n) => `/tmp/${n}`).join("\n");
  expect(unix(many(PASTE_MAX_ENTRIES)).length).toBe(PASTE_MAX_ENTRIES);
  expect(unix(many(PASTE_MAX_ENTRIES + 1))).toEqual([]);
});

/* ---------- what the files are attached as ---------- */

test("ordinary files keep their names, types and order beside the images; an image is never let through as one", async () => {
  const pngBytes = [...PNG_HEAD, ...new Array(60).fill(0), ...PNG_END];
  const checked = await checkPastedFiles([
    raw("report.pdf", ascii("%PDF-1.4"), "application/pdf"),
    raw("shot.bin", pngBytes, "application/octet-stream"), // a bare image under a binary's name
    raw("Makefile", ascii("all:"), ""),
    raw("data.bin", [1, 2, 3], "application/octet-stream"),
    raw("notes.txt", [], "text/plain"), // an empty ordinary file is a file
    raw("page.html", ascii("<html><script>x</script>"), "text/html"),
    raw("feed", ascii("<rss>"), ""),
    raw("BMW.dat", ascii("BMW model list, long enough"), "application/octet-stream"), // two letters are no BMP
    raw("raw.dng", [0x49, 0x49, 42, 0, 8, 0, 0, 0], "application/octet-stream"),
    raw("image.png", ascii("%PDF-1.4"), "application/pdf"), // the web runtime's name for a file without one
    raw("", ascii("PK"), "application/zip"),
    raw("a.zip", ascii("PK"), "application/zip"),
    raw("a.zip", ascii("PK"), "application/zip"), // two files of one name are two files
  ]);
  expect(checked.refused).toEqual([]);
  expect(checked.accepted.map((file) => `${file.name}|${file.type}`)).toEqual([
    "report.pdf|application/pdf",
    "shot.png|image/png",
    "Makefile|",
    "data.bin|application/octet-stream",
    "notes.txt|text/plain",
    "page.html|text/html",
    "feed|",
    "BMW.dat|application/octet-stream",
    "raw.dng|application/octet-stream",
    "clipboard-file-1.pdf|application/pdf",
    "clipboard-file-2.zip|application/zip",
    "a.zip|application/zip",
    "a.zip|application/zip",
  ]);
  const refused = await checkPastedFiles([
    raw("fake.png", ascii("not an image"), "text/plain"), // an image's extension is a claim, whatever the type
    raw("image.png", ascii("noise"), ""), // neither a name nor a type
    raw("", ascii("noise"), "application/octet-stream"),
    raw("empty.png", [], "application/octet-stream"),
    raw("cut.bin", [...PNG_HEAD, 0, 0, 0], ""),
    raw("drawing.svg", ascii("<svg onload=x>"), ""),
    raw("anim", ascii("GIF89a\0\0\0\0\0\0"), ""),
    raw("drawing.txt", ascii("<svg>"), "image/svg+xml"),
  ]);
  expect(refused.accepted).toEqual([]);
  expect(refused.refused.map((r) => `${r.name}|${r.reason}${r.format ? `|${r.format}` : ""}`)).toEqual([
    "fake.png|corrupt",
    "image.png|corrupt",
    "|corrupt",
    "empty.png|empty",
    "cut.bin|corrupt",
    "drawing.svg|unsupported|SVG",
    "anim|unsupported|GIF",
    "drawing.txt|unsupported|SVG",
  ]);
});

test("a file of this device is what its name says; an image among them is checked and uploaded under the name of its bytes", async () => {
  const pngBytes = [...PNG_HEAD, ...new Array(48).fill(0)];
  const checked = await checkPastedFiles([
    reference("1", "untitled"),
    reference("2", "image.png", 120, pngBytes, PNG_END),
    reference("3", "photo.JPEG", 200, [0xff, 0xd8, 0xff, 0xe0]),
    reference("4", "holiday.png", 200, [0xff, 0xd8, 0xff, 0xe0]),
    reference("5", "cut.png", 120, pngBytes, pngBytes.slice(-12)),
    reference("6", "anim.gif", 20, ascii("GIF89a")),
    reference("7", "thumbs.dat", 200, [0xff, 0xd8, 0xff, 0xe0]),
    reference("8", "empty", 0, []),
    reference("9", "empty.png", 0, []),
  ]);
  expect(checked.accepted.map((file: any) => [file.id, file.name, file.uploadName ?? "", "head" in file])).toEqual([
    ["1", "untitled", "", false],
    ["2", "image.png", "", false],
    ["3", "photo.JPEG", "", false],
    ["4", "holiday.jpg", "holiday.jpg", false],
    ["7", "thumbs.dat", "", false],
    ["8", "empty", "", false],
  ]);
  expect(checked.refused.map((r) => `${r.name}|${r.reason}`)).toEqual(["cut.png|corrupt", "anim.gif|unsupported", "empty.png|empty"]);
});

/** An ordinary or image file that says it holds `size` bytes without holding them. */
function ofSize(name: string, size: number, type: string): File {
  const head = new Uint8Array(64);
  if (type === "image/png") head.set(PNG_HEAD, 0);
  const tail = new Uint8Array(64);
  if (type === "image/png") tail.set(PNG_END, 64 - PNG_END.length);
  return { name, size, type, slice: (start = 0, end = size) => new Blob([start === 0 ? head.slice(0, end - start) : tail.slice(64 - (end - start))]) } as unknown as File;
}

test("the budgets are one for ordinary files and images together: 128 MiB a file, 256 MiB a paste, in its order", async () => {
  const max = 134_217_728;
  const single = await checkPastedFiles([ofSize("max.iso", max, "application/zip"), ofSize("over.iso", max + 1, "application/zip"), reference("1", "huge.bin", max + 1)]);
  expect(single.accepted.map((file) => file.name)).toEqual(["max.iso"]);
  expect(single.refused).toEqual([{ name: "over.iso", reason: "too_large" }, { name: "huge.bin", reason: "too_large" }]);
  const exact = await checkPastedFiles([ofSize("a.zip", max, "application/zip"), ofSize("b.png", max, "image/png"), ofSize("empty.txt", 0, "text/plain")]);
  expect(exact.accepted.map((file) => file.name)).toEqual(["a.zip", "b.png", "empty.txt"]);
  const over = await checkPastedFiles([ofSize("a.zip", max, "application/zip"), ofSize("b.png", max - 100, "image/png"), ofSize("c.pdf", 101, "application/pdf"), ofSize("d.png", 100, "image/png"), ofSize("e.txt", 1, "text/plain")]);
  expect(over.accepted.map((file) => file.name)).toEqual(["a.zip", "b.png", "d.png"]);
  expect(over.refused).toEqual([{ name: "c.pdf", reason: "batch_too_large" }, { name: "e.txt", reason: "batch_too_large" }]);
  const references = await checkPastedFiles([reference("1", "a", max), reference("2", "b", max), reference("3", "c", 1)]);
  expect(references.accepted.map((file) => file.name)).toEqual(["a", "b"]);
});

test("a pasted file that is gone at its upload is said so with no Retry; a network failure keeps it", () => {
  const words = (key: string) => key;
  expect(uploadFailure(new Error("pasted_file_unavailable"), words, "failed")).toEqual({ message: "chat_composer_paste_file_gone", retryable: false });
  expect(uploadFailure(new Error("upload failed: connection refused"), words, "failed").retryable).toBe(true);
});

/* ---------- a composer's pastes, with a stand-in host ---------- */

function pasteHost(overrides: Partial<ComposerPasteHost> = {}) {
  const seen = { asked: [] as string[][], released: [] as string[], taken: [] as string[][], refused: [] as string[] };
  const state = { draft: "d1", endpoint: "a", blocked: "", available: true };
  const held: { settle: (files: PastedReference[]) => void; fail: (error: Error) => void }[] = [];
  const paste = createComposerPaste({
    draft: () => state.draft,
    endpoint: () => state.endpoint,
    blocked: () => state.blocked,
    pathsAvailable: () => state.available,
    resolve: (entries) => {
      seen.asked.push(entries);
      return new Promise((settle, fail) => held.push({ settle, fail }));
    },
    release: (file) => void seen.released.push(file.id),
    takeFiles: (files) => void seen.taken.push(files.map((file) => file.name)),
    refuse: (text, type) => void seen.refused.push(`${type}: ${text}`),
    text: (key, values) => `${key}(${values.names})`,
    ...overrides,
  });
  const text = (value: string) => paste({ files: [], uris: [], text: value });
  return { paste, text, seen, state, held };
}

test("pastes keep their order whatever is answered first, files and paths alike; the same paste again is its own", async () => {
  const { paste, text, seen, held } = pasteHost();
  const first = text("/tmp/a\n/tmp/b");
  const second = paste({ files: [raw("c.pdf", [1], "application/pdf")], uris: [], text: "" });
  const third = text("/tmp/a\n/tmp/b");
  await sleep(20);
  // The host is asked for one paste at a time; the delivered file waits for the paste before it.
  expect(seen.asked.length).toBe(1);
  expect(seen.taken).toEqual([]);
  held[0].settle([reference("1", "a"), reference("2", "b")]);
  expect(await first).toBe("taken");
  expect(await second).toBe("taken");
  await sleep(10);
  held[1].settle([reference("3", "a"), reference("4", "b")]);
  expect(await third).toBe("taken");
  expect(seen.taken).toEqual([["a", "b"], ["c.pdf"], ["a", "b"]]);
  expect(seen.released).toEqual([]);
});

test("delivered files are all a paste attaches: its URLs and its text are not looked at beside them", async () => {
  const { paste, seen, held } = pasteHost();
  expect(await paste({ files: [raw("a.pdf", [1], "application/pdf")], uris: ["file:///tmp/a.pdf"], text: "/tmp/a.pdf" })).toBe("taken");
  // Not even when they are refused.
  expect(await paste({ files: [raw("a.png", [1], "image/png")], uris: ["file:///tmp/a.png"], text: "/tmp/a.png" })).toBe("refused");
  expect(seen.asked).toEqual([]);
  expect(seen.taken).toEqual([["a.pdf"]]);
  // Without files, the URLs are asked for once, not the text again.
  const urls = paste({ files: [], uris: ["file:///tmp/a.pdf"], text: "/tmp/a.pdf" });
  await sleep(0);
  held[0].settle([reference("1", "a.pdf")]);
  expect(await urls).toBe("taken");
  expect(seen.asked).toEqual([["file:///tmp/a.pdf"]]);
});

test("what cannot be had is an ordinary paste, in silence: no host, no files, a failing host, a blocked composer, one that hangs", async () => {
  const none = pasteHost();
  none.state.available = false;
  expect(await none.text("/tmp/a")).toBe("text");
  expect(await none.paste({ files: [], uris: ["file:///tmp/a"], text: "" })).toBe("text");
  expect(none.seen.asked).toEqual([]);

  const { text, seen, state, held } = pasteHost();
  expect(await text("words about /tmp/a")).toBe("text");
  state.blocked = "editing";
  expect(await text("/tmp/a")).toBe("text");
  expect(seen.asked).toEqual([]);
  state.blocked = "";
  const missing = text("/tmp/gone");
  await sleep(0);
  held[0].settle([]);
  expect(await missing).toBe("text");
  const failing = text("/tmp/a");
  await sleep(0);
  held[1].fail(new Error("no such handler"));
  expect(await failing).toBe("text");
  // Blocked while the host looked: the files go back, and nothing is said of a path.
  const late = text("/tmp/a");
  await sleep(0);
  state.blocked = "sending";
  held[2].settle([reference("7", "a")]);
  expect(await late).toBe("text");
  expect(seen.released).toEqual(["7"]);
  expect(seen.refused).toEqual([]);
  expect(seen.taken).toEqual([]);

  const hanging = pasteHost({ resolveTimeoutMs: 30 });
  const stuck = hanging.text("/mnt/stuck/a");
  expect(await stuck).toBe("text");
  // The next paste is not held up, and the late answer goes back.
  hanging.held[0].settle([reference("9", "a")]);
  expect(await hanging.paste({ files: [raw("b.pdf", [1], "application/pdf")], uris: [], text: "" })).toBe("taken");
  expect(hanging.seen.released).toEqual(["9"]);
  expect(hanging.seen.taken).toEqual([["b.pdf"]]);
});

test("a paste lands only in the draft it was made in, its files go back; refused ones go back too", async () => {
  const { text, seen, state, held } = pasteHost();
  const first = text("/tmp/a");
  const second = text("/tmp/b");
  await sleep(0);
  state.draft = "d2";
  held[0].settle([reference("1", "a")]);
  expect(await first).toBe("stale");
  // The second was waiting: the disk is not looked at for a draft that is gone.
  expect(await second).toBe("stale");
  expect(seen.asked).toEqual([["/tmp/a"]]);
  expect(seen.released).toEqual(["1"]);
  expect(seen.refused).toEqual([]);
  const mixed = text("/tmp/c\n/tmp/d.png");
  await sleep(0);
  held[1].settle([reference("2", "c"), reference("3", "d.png")]);
  expect(await mixed).toBe("partial");
  expect(seen.taken).toEqual([["c"]]);
  expect(seen.released).toEqual(["1", "3"]);
  expect(seen.refused).toEqual(["error: chat_composer_paste_corrupt(d.png)"]);
});

/* ---------- a browser's paste, told before its bytes are read ---------- */

const read = (id: string, ...names: string[]) => ({ id, files: names.map((name) => raw(name, [1], "application/pdf")), uris: [], text: "" });

test("pastes told as they were made are attached in that order, whatever the browser reads first", async () => {
  const { paste, seen } = pasteHost();
  paste.start("1");
  paste.start("2");
  paste.start("3");
  const third = paste(read("3", "e.pdf"));
  const second = paste(read("2", "c.pdf", "d.pdf"));
  await sleep(20);
  expect(seen.taken).toEqual([]);
  const first = paste(read("1", "a.pdf", "b.pdf"));
  paste.end("1");
  expect(await Promise.all([first, second, third])).toEqual(["taken", "taken", "taken"]);
  expect(seen.taken).toEqual([["a.pdf", "b.pdf"], ["c.pdf", "d.pdf"], ["e.pdf"]]);
  // Once each: the same id again is no paste of this composer's.
  expect(await paste(read("1", "a.pdf"))).toBe("stale");
  expect(seen.taken.length).toBe(3);
});

test("a paste that never comes (its read failed, or it was another field's) holds up none once it ended", async () => {
  const { paste, seen } = pasteHost();
  paste.start("1");
  paste.start("2");
  const second = paste(read("2", "b.pdf"));
  await sleep(20);
  expect(seen.taken).toEqual([]);
  paste.end("1");
  expect(await second).toBe("taken");
  expect(await paste(read("1", "late.pdf"))).toBe("stale");
  // One that was never told here is of another page.
  seen.taken.length = 0;
  expect(await paste(read("4", "never-told.pdf"))).toBe("stale");
  expect(seen).toEqual({ asked: [], released: [], taken: [], refused: [] });
});

for (const [what, move] of [
  ["draft", (state: { draft: string }) => void (state.draft = "d2")],
  ["agent", (state: { endpoint: string }) => void (state.endpoint = "b")],
  ["page", (state: { draft: string }) => void (state.draft = "")],
] as const) {
  test(`a paste is dropped in silence when its ${what} changed while it was read, and a later one is its own`, async () => {
    const { paste, seen, state } = pasteHost();
    paste.start("1");
    paste.start("2");
    move(state as any);
    expect(await Promise.all([paste(read("2", "b.pdf")), paste(read("1", "a.pdf"))])).toEqual(["stale", "stale"]);
    paste.start("3");
    expect(await paste(read("3", "c.pdf"))).toBe(what === "page" ? "stale" : "taken");
    expect(seen.taken).toEqual(what === "page" ? [] : [["c.pdf"]]);
    expect(seen.refused).toEqual([]);
  });
}

test("a paste read for a draft that is gone holds up none of the next draft's; what blocked a paste as it was made is said once", async () => {
  const { paste, seen, state } = pasteHost();
  paste.start("1");
  state.draft = "d2";
  paste.start("2");
  expect(await paste(read("2", "b.pdf"))).toBe("taken");
  expect(await paste(read("1", "a.pdf"))).toBe("stale");
  state.blocked = "editing";
  paste.start("3");
  state.blocked = "";
  expect(await paste(read("3", "c.pdf"))).toBe("refused");
  paste.start("4");
  state.blocked = "sending";
  expect(await paste(read("4", "d.pdf"))).toBe("refused");
  state.blocked = "";
  expect(seen.refused).toEqual(["warning: editing", "warning: sending"]);
  // Blocked in a draft that is gone: nothing is said of it.
  state.blocked = "editing";
  paste.start("5");
  state.draft = "d3";
  expect(await paste(read("5", "e.pdf"))).toBe("stale");
  state.blocked = "";
  // The composer goes: what is still read, and whatever comes later, comes to nothing.
  paste.start("6");
  paste.start("7");
  const waiting = paste(read("7", "g.pdf"));
  state.draft = "";
  paste.close();
  expect(await waiting).toBe("stale");
  expect(await paste(read("6", "f.pdf"))).toBe("stale");
  expect(await paste({ files: [raw("h.pdf", [1], "application/pdf")], uris: [], text: "" })).toBe("stale");
  expect(seen.taken).toEqual([["b.pdf"]]);
  expect(seen.refused.length).toBe(2);
});

async function until(ready: () => boolean) {
  for (let i = 0; i < 500 && !ready(); i++) await sleep(10);
}

/** A page's paste event and its files, read when the test says. */
function pasteEvent(files: { name: string }[], data: Record<string, string> = {}) {
  return { clipboardData: { files, types: ["Files"], getData: (type: string) => data[type] ?? "" } } as any;
}

function heldFile(name: string) {
  let settle!: (bytes: ArrayBuffer) => void;
  let fail!: (error: Error) => void;
  const bytes = new Promise<ArrayBuffer>((resolve, reject) => {
    settle = resolve;
    fail = reject;
  });
  return { file: { name, arrayBuffer: () => bytes }, settle: () => settle(new ArrayBuffer(1)), fail: () => fail(new Error("NotReadableError")) };
}

function pastePage() {
  const events: [string, any][] = [];
  let listener: ((event: any) => void) | null = null;
  const stop = watchPastes({ hostEvent: (name: string, data: any) => void events.push([name, data.id]) } as any, {
    addEventListener: (_type: string, added: any, capture: boolean) => {
      expect(capture).toBe(true);
      listener = added;
    },
    removeEventListener: () => void (listener = null),
  } as any);
  return { events, make: (event: any) => listener?.(event), stop, listening: () => listener !== null };
}

test("host.js tells of a paste with files before they are read, marks it, and tells its reads' end", async () => {
  const { events, make, stop, listening } = pastePage();
  const [slow, quick] = [heldFile("a.pdf"), heldFile("b.pdf")];
  const first = pasteEvent([slow.file], { "text/plain": "words", "text/uri-list": "file:#morph-paste-9\r\nfile:///a" });
  make(first);
  expect(events).toEqual([["morph.paste.start", "1"]]);
  // As the runtime's own listener finds the event.
  expect(first.clipboardData.getData("text/plain")).toBe("words");
  expect(first.clipboardData.getData("text/uri-list").split(/\r?\n/)[0]).toBe("file:#morph-paste-1");
  expect(first.clipboardData.types).toEqual(["Files"]);
  expect([...first.clipboardData.files]).toEqual([slow.file]);
  const order: string[] = [];
  const reading = first.clipboardData.files[0].arrayBuffer().then(() => order.push("read 1"));
  const second = pasteEvent([quick.file]);
  make(second);
  const other = second.clipboardData.files[0].arrayBuffer().then(() => order.push("read 2"));
  quick.settle();
  await other;
  await until(() => events.length === 3);
  expect(events).toEqual([["morph.paste.start", "1"], ["morph.paste.start", "2"], ["morph.paste.end", "2"]]);
  slow.settle();
  await reading;
  expect(events.length).toBe(3);
  await until(() => events.length === 4);
  expect(events[3]).toEqual(["morph.paste.end", "1"]);
  expect(order).toEqual(["read 2", "read 1"]);
  // A read that fails ends it too, and fails for the one who reads; without a reader it ends at once.
  const broken = heldFile("c.pdf");
  const third = pasteEvent([broken.file]);
  make(third);
  const failed = third.clipboardData.files[0].arrayBuffer().catch((error: Error) => error.message);
  broken.fail();
  expect(await failed).toBe("NotReadableError");
  make(pasteEvent([heldFile("d.pdf").file]));
  await until(() => events.length === 8);
  expect(events.slice(4).filter(([name]) => name === "morph.paste.end").map(([, id]) => id).sort()).toEqual(["3", "4"]);
  // Text alone is left as it is.
  const words = pasteEvent([], { "text/uri-list": "file:///a" });
  make(words);
  expect(words.clipboardData.getData("text/uri-list")).toBe("file:///a");
  expect(events.length).toBe(8);
  stop();
  expect(listening()).toBe(false);
});

/* ---------- the field, while the host looks ---------- */

const shown = (app: App, name: string) => JSON.parse((app.texts().find((text) => text.startsWith(`${name}=`)) ?? `${name}=null`).slice(name.length + 1));

test("a path's text goes in at once and stays as the user goes on typing; its file is added when the host answers", async () => {
  const app = await open("./fixtures/composer-paste-app.tsx", { width: 800, height: 600, locale: "en-US" });
  await app.waitFor("id:chat-composer-input");
  await app.press("id:desktop");
  await app.type("id:chat-composer-input", "see ");
  await app.paste("id:chat-composer-input", { text: "/tmp/a b.txt" });
  await app.waitUntil(() => shown(app, "asked").length === 1);
  expect(shown(app, "draft")).toBe("see /tmp/a b.txt");
  await app.type("id:chat-composer-input", " and tell me");
  expect(shown(app, "attached")).toEqual([]);
  const typed = shown(app, "draft");
  expect(typed).toContain("/tmp/a b.txt");
  expect(typed).toContain(" and tell me");
  await app.press("id:answer");
  await app.waitUntil(() => shown(app, "attached").length === 1);
  expect(shown(app, "attached")).toEqual(["a b.txt|text/plain|4"]);
  expect(shown(app, "draft")).toBe(typed);
  // The next one is for a draft that is gone when it is answered.
  await app.paste("id:chat-composer-input", { text: "/tmp/late.txt" });
  await app.waitUntil(() => shown(app, "asked").length === 2);
  await app.press("id:next-draft");
  await app.press("id:answer");
  await app.waitUntil(() => shown(app, "released").length === 1);
  expect(shown(app, "attached").length).toBe(1);
  expect(shown(app, "sent")).toBe(0);
  expect(shown(app, "refusals")).toEqual([]);
});

/* ---------- the real console ---------- */

interface Upload {
  endpoint: string;
  name: string;
  type: string;
  body: string;
}

function uploadOf(request: ApiRequest): Upload {
  const body = String(request.body ?? "");
  return {
    endpoint: String(request.endpoint),
    name: /filename="([^"]+)"/.exec(body)?.[1] ?? "",
    type: /filename="[^"]+"\r?\nContent-Type: ([^\r\n]+)/i.exec(body)?.[1] ?? "",
    body,
  };
}

interface DesktopOptions {
  runtime?: "web" | "desktop";
  features?: string[];
  location?: string;
  /** The files the stand-in host takes, by entry; a paste with another entry is none. */
  disk?: Record<string, Partial<PastedReference>>;
  hostUpload?: (data: any) => any;
  api?: Record<string, any>;
}

async function openChat(options: DesktopOptions = {}) {
  const uploads: Upload[] = [];
  const posts: any[] = [];
  const asked: string[][] = [];
  const hostUploads: any[] = [];
  const released: string[] = [];
  const held = new Map<string, string>();
  let next = 0;
  const { app, calls } = await openConsole({
    runtime: options.runtime,
    features: options.features,
    location: options.location ?? "/e/default/chat/topic-1",
    endpoints: [localEndpoint(), REMOTE],
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "see", status: "running", topic_id: "topic-1", created_at: NOW } },
      "POST /proxy:/files/upload": (request: ApiRequest) => {
        const upload = uploadOf(request);
        uploads.push(upload);
        return { body: { files: [{ name: upload.name, dir_name: "file_cache_dir", path: `${uploads.length}-${upload.name}`, size_bytes: 12 }] } };
      },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        posts.push(request.json);
        return { body: { id: "task-1", status: "queued", topic_id: "topic-1" } };
      },
      ...(options.api || {}),
    },
    host: {
      "morph.file.paste": ({ entries }: { entries: string[] }) => {
        asked.push(entries);
        const files = entries.map((entry) => options.disk?.[entry]);
        if (files.some((file) => !file)) return { ok: false };
        return {
          ok: true,
          files: files.map((file) => {
            const id = `p${++next}`;
            held.set(id, String(file!.name));
            return { id, size: 12, type: "", preview: "", head: [1, 2], tail: [1, 2], ...file };
          }),
        };
      },
      "morph.file.upload": (data: any) => {
        hostUploads.push(data);
        const name = data.name || held.get(data.id);
        return options.hostUpload?.(data) ?? { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ files: [{ name, dir_name: "file_cache_dir", path: `host-${name}`, size_bytes: 12 }] }) };
      },
      "morph.file.release": ({ id }: { id: string }) => {
        released.push(id);
        return null;
      },
    },
  });
  await app.waitFor("id:chat-composer-input");
  return { app, calls, uploads, posts, asked, hostUploads, released };
}

const DESKTOP = { runtime: "desktop" as const, features: FEATURES };
const pills = (app: App, names: string[]) => app.texts().filter((text) => names.includes(text));
const quiet = (app: App) => expect(app.count("role:button[Dismiss]")).toBe(0);

for (const location of ["/e/default/chat/topic-1", "/e/default/chat"]) {
  test(`ordinary files and an image pasted at ${location} are uploaded in their order and sent with the message`, async () => {
    const { app, uploads, posts } = await openChat({ location });
    await app.type("id:chat-composer-input", "what are these");
    await app.paste("id:chat-composer-input", { files: ["report.pdf", "notes.txt", "red.png", "archive.zip", "Makefile", "empty.txt", "page.html"].map((name) => `${FIXTURES}/${name}`) });
    const names = ["report.pdf", "notes.txt", "red.png", "archive.zip", "Makefile", "empty.txt", "page.html"];
    await app.waitUntil(() => uploads.length === 7);
    expect(uploads.map((upload) => upload.name)).toEqual(names);
    expect(uploads[0].body).toContain("%PDF-1.4\n%%EOF\n");
    expect(uploads[1].body).toContain("\r\n\r\nplain notes\n\r\n--");
    expect(uploads.map((upload) => upload.type).slice(0, 3)).toEqual(["application/pdf", "text/plain", "image/png"]);
    await app.waitUntil(() => pills(app, names).length === 7);
    expect(pills(app, names)).toEqual(names);
    quiet(app);
    await sleep(100);
    expect(posts).toEqual([]);
    await app.waitUntil(() => app.enabled("id:chat-composer-send"));
    await app.press("role:button[Remove from task: archive.zip]");
    await app.press("id:chat-composer-send");
    await app.waitUntil(() => posts.length === 1);
    expect(posts[0].task).toBe("what are these");
    expect(posts[0].file_references.map((file: any) => file.path)).toEqual(["1-report.pdf", "2-notes.txt", "3-red.png", "5-Makefile", "6-empty.txt", "7-page.html"]);
  });
}

/** The page's word of a paste being made, and the paste with its files read. */
const made = (app: App, id: string) => app.host.send("morph.paste.start", { id });
const arrives = (app: App, id: string, ...names: string[]) =>
  app.paste("id:chat-composer-input", { uris: [`file:#morph-paste-${id}`], files: names.map((name) => `${FIXTURES}/${name}`) });

test("in a browser a paste is the draft's it was made in: pastes of one draft keep their order, read in any", async () => {
  const { app, uploads } = await openChat();
  await app.type("id:chat-composer-input", "both");
  await made(app, "1");
  await made(app, "2");
  await arrives(app, "2", "notes.txt");
  await sleep(150);
  expect(uploads).toEqual([]);
  await arrives(app, "1", "report.pdf", "archive.zip");
  await app.waitUntil(() => uploads.length === 3);
  expect(uploads.map((upload) => [upload.endpoint, upload.name])).toEqual([["ep_console_local", "report.pdf"], ["ep_console_local", "archive.zip"], ["ep_console_local", "notes.txt"]]);
  expect(uploads.every((upload) => upload.body.includes("topic-1"))).toBe(true);
  expect(app.value("id:chat-composer-input")).toBe("both");
  quiet(app);
});

test("in a browser a paste read while the topic changed is in neither topic, and the next is the new topic's", async () => {
  const { app, uploads } = await openChat();
  await made(app, "1");
  await app.press("Other");
  await app.waitUntil(() => app.count("id:chat-composer-input") === 1);
  await sleep(100);
  await made(app, "2");
  await arrives(app, "1", "report.pdf");
  await sleep(200);
  expect(uploads).toEqual([]);
  await arrives(app, "2", "notes.txt");
  await app.waitUntil(() => uploads.length === 1);
  expect(uploads[0].name).toBe("notes.txt");
  expect(uploads[0].body).toContain("topic-2");
  expect(app.count("report.pdf")).toBe(0);
  // Back at the first topic it is not there either.
  await app.press("Ops");
  await sleep(150);
  expect(app.count("report.pdf")).toBe(0);
  quiet(app);
});

test("in a browser a paste read while the message was sent is not in the next draft", async () => {
  const { app, uploads, posts } = await openChat();
  await app.type("id:chat-composer-input", "go");
  await made(app, "1");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => posts.length === 1 && app.value("id:chat-composer-input") === "");
  await arrives(app, "1", "report.pdf");
  await sleep(200);
  expect(uploads).toEqual([]);
  expect(posts[0].file_references ?? []).toEqual([]);
  expect(app.count("report.pdf")).toBe(0);
  await made(app, "2");
  await arrives(app, "2", "notes.txt");
  await app.waitUntil(() => uploads.length === 1);
  expect(uploads[0].name).toBe("notes.txt");
  quiet(app);
});

test("in a browser a paste told to the composer of another agent's page is not this one's", async () => {
  const { app, uploads } = await openChat();
  await made(app, "1");
  await app.host.send("morph.pop", { location: "/e/ep_remote/chat" });
  await sleep(300);
  await app.waitFor("id:chat-composer-input");
  await arrives(app, "1", "report.pdf");
  await sleep(200);
  expect(uploads).toEqual([]);
  expect(app.count("report.pdf")).toBe(0);
  await made(app, "2");
  await arrives(app, "2", "notes.txt");
  await app.waitUntil(() => uploads.length === 1);
  expect([uploads[0].endpoint, uploads[0].name]).toEqual(["ep_remote", "notes.txt"]);
  quiet(app);
});

test("the mark is the browser's alone: beside it another app's paste is its own", async () => {
  const { app, uploads } = await openChat(DESKTOP);
  await arrives(app, "1", "report.pdf");
  await app.waitUntil(() => uploads.length === 1);
});

test("a pasted ordinary file whose upload fails is retried with the same bytes", async () => {
  let fail = true;
  const uploads: Upload[] = [];
  const { app } = await openChat({
    api: {
      "POST /proxy:/files/upload": (request: ApiRequest) => {
        uploads.push(uploadOf(request));
        if (fail) return { status: 503, body: { error: "busy", code: "upload_busy" } };
        return { body: { files: [{ name: "report.pdf", dir_name: "file_cache_dir", path: "report.pdf", size_bytes: 15 }] } };
      },
    },
  });
  await app.type("id:chat-composer-input", "keep");
  await app.paste("id:chat-composer-input", { files: [`${FIXTURES}/report.pdf`] });
  await app.waitFor("role:button[Retry upload]");
  fail = false;
  await app.press("role:button[Retry upload]");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  expect(uploads.length).toBe(2);
  expect(uploads.every((upload) => upload.body.includes("%PDF-1.4\n%%EOF\n"))).toBe(true);
  expect(app.value("id:chat-composer-input")).toBe("keep");
});

test("in the desktop app a pasted path to a file there attaches the file through the host and keeps the text", async () => {
  const { app, calls, posts, asked, hostUploads, released } = await openChat({
    ...DESKTOP,
    disk: { "/home/me/a b 文.pdf": { name: "a b 文.pdf", type: "application/pdf" }, "file:///home/me/100%25.txt": { name: "100%.txt" }, "/home/me/pic.png": { name: "pic.png", head: [0xff, 0xd8, 0xff, 0xe0], tail: [0], size: 200, type: "image/png" } },
  });
  await app.type("id:chat-composer-input", "read ");
  await app.paste("id:chat-composer-input", { text: "'/home/me/a b 文.pdf'\nfile:///home/me/100%25.txt\n/home/me/pic.png\n" });
  await app.waitUntil(() => hostUploads.length === 3);
  expect(asked).toEqual([["/home/me/a b 文.pdf", "file:///home/me/100%25.txt", "/home/me/pic.png"]]);
  expect(app.value("id:chat-composer-input")).toBe("read '/home/me/a b 文.pdf'\nfile:///home/me/100%25.txt\n/home/me/pic.png\n");
  // Uploaded as bytes by the host, with the session; the image under the name of its bytes; no path is sent.
  expect(hostUploads.map((upload) => [upload.id, upload.name ?? "", upload.field])).toEqual([["p1", "", "files"], ["p2", "", "files"], ["p3", "pic.jpg", "files"]]);
  expect(hostUploads[0].headers.Authorization ?? hostUploads[0].headers.authorization).toBe("Bearer token-1");
  expect(JSON.stringify(hostUploads)).not.toContain("/home/me");
  expect(JSON.stringify(calls.map((call) => [call.uri, call.body]))).not.toContain("/home/me");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  expect(pills(app, ["a b 文.pdf", "100%.txt", "pic.jpg"])).toEqual(["a b 文.pdf", "100%.txt", "pic.jpg"]);
  // Uploaded, the ordinary ones go back to the host.
  await app.waitUntil(() => released.includes("p1") && released.includes("p2"));
  quiet(app);
  expect(posts).toEqual([]);
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => posts.length === 1);
  expect(posts[0].file_references.map((file: any) => file.path)).toEqual(["host-a b 文.pdf", "host-100%.txt", "host-pic.jpg"]);
  // No path became a workspace.
  expect(posts[0].workspace_dir ?? "").toBe("");
});

test("in the desktop app a file manager's copy attaches through its URLs, to a remote agent as bytes", async () => {
  const { app, asked, hostUploads } = await openChat({ ...DESKTOP, location: "/e/ep_remote/chat", disk: { "file:///home/me/a%20b.pdf": { name: "a b.pdf" } } });
  await app.paste("id:chat-composer-input", { text: "a b.pdf", uris: ["file:///home/me/a%20b.pdf"] });
  await app.waitUntil(() => hostUploads.length === 1);
  expect(asked).toEqual([["file:///home/me/a%20b.pdf"]]);
  expect(hostUploads[0].url).toContain("ep_remote");
  expect(JSON.stringify(hostUploads)).not.toContain("/home/me");
  expect(app.value("id:chat-composer-input")).toBe("a b.pdf");
  await app.waitFor("a b.pdf");
});

test("in the desktop app a copied file whose name holds a backslash is asked for by that name, and no other file", async () => {
  const { app, asked, hostUploads } = await openChat({ ...DESKTOP, disk: { "file:///home/me/a%5Cb.txt": { name: "a\\b.txt" }, "file:///home/me/a/b.txt": { name: "b.txt" }, "/home/me/a/b.txt": { name: "b.txt" } } });
  await app.paste("id:chat-composer-input", { text: "a\\b.txt", uris: ["file:///home/me/a%5Cb.txt"] });
  await app.waitUntil(() => hostUploads.length === 1);
  expect(asked).toEqual([["file:///home/me/a%5Cb.txt"]]);
  await app.waitFor("a\\b.txt");
  // Beside a path the copy has no URL for, nothing is asked: not the rest, not the text.
  await app.paste("id:chat-composer-input", { text: "/home/me/a/b.txt", uris: ["file:///home/me/a/b.txt", "file:"] });
  await sleep(150);
  expect(asked.length).toBe(1);
  expect(hostUploads.length).toBe(1);
  quiet(app);
});

test("in the desktop app everything else stays an ordinary paste: nothing is asked, uploaded, chosen or said", async () => {
  const { app, asked, hostUploads, uploads, calls } = await openChat({ ...DESKTOP, disk: { "/home/me/real.txt": { name: "real.txt" } } });
  const before = calls.filter((call) => call.method === "POST").length;
  // Words: the host is not asked at all.
  for (const text of ["see /home/me/real.txt", "~/real.txt", "./real.txt", "*.txt", "\\\\server\\a", "file://server/share/a", "https://example.com/a", "/home/me/real.txt\nand words"]) {
    await app.clear("id:chat-composer-input");
    await app.paste("id:chat-composer-input", { text });
    expect(app.value("id:chat-composer-input")).toBe(text);
  }
  expect(asked).toEqual([]);
  // Paths the host cannot have: it answers none, for the whole paste.
  for (const text of ["/home/me/gone.txt", "/home/me", "/home/me/real.txt\n/home/me/gone.txt"]) {
    await app.clear("id:chat-composer-input");
    await app.paste("id:chat-composer-input", { text });
    expect(app.value("id:chat-composer-input")).toBe(text);
  }
  await app.waitUntil(() => asked.length === 3);
  await app.paste("id:chat-composer-input", { uris: ["file:///home/me/folder", "file:///home/me/real.txt"] });
  await app.waitUntil(() => asked.length === 4);
  await sleep(200);
  expect(hostUploads).toEqual([]);
  expect(uploads).toEqual([]);
  expect(calls.filter((call) => call.method === "POST").length).toBe(before);
  expect(app.count("role:button[Retry upload]")).toBe(0);
  quiet(app);
});

for (const [what, options] of [
  ["in a browser", { runtime: "web", features: FEATURES }],
  ["in an older desktop app", { runtime: "desktop", features: FEATURES.filter((feature) => feature !== "filePaste") }],
] as const) {
  test(`${what} a path is text and nothing looks at it, though its file may be there`, async () => {
    const { app, asked, uploads, hostUploads } = await openChat({ runtime: options.runtime, features: [...options.features], disk: { "/home/me/real.txt": { name: "real.txt" } } });
    await app.paste("id:chat-composer-input", { text: "/home/me/real.txt", uris: ["file:///home/me/real.txt"] });
    await sleep(200);
    expect(app.value("id:chat-composer-input")).toBe("/home/me/real.txt");
    expect([asked, uploads, hostUploads]).toEqual([[], [], []]);
    quiet(app);
  });
}

for (const platform of ["android", "ios"] as const) {
  test(`in the ${platform} app a delivered file is attached and a path stays text`, async () => {
    const uploads: Upload[] = [];
    const { app } = await openConsole({
      platform,
      location: "/e/default/chat/topic-1",
      api: {
        "GET /proxy:/todo/tasks": { body: { items: [] } },
        "GET /proxy:/topics": TOPICS,
        "GET /proxy:/tasks": { body: { items: [] } },
        "POST /proxy:/files/upload": (request: ApiRequest) => {
          uploads.push(uploadOf(request));
          return { body: { files: [{ name: "report.pdf", dir_name: "file_cache_dir", path: "report.pdf", size_bytes: 15 }] } };
        },
      },
    });
    await app.waitFor("id:chat-composer-input");
    await app.paste("id:chat-composer-input", { text: "/sdcard/a.txt", uris: ["file:///sdcard/a.txt"] });
    await app.paste("id:chat-composer-input", { files: [`${FIXTURES}/report.pdf`] });
    await app.waitUntil(() => uploads.length === 1);
    expect(uploads[0].name).toBe("report.pdf");
    expect(app.value("id:chat-composer-input")).toBe("/sdcard/a.txt");
  });
}

test("a pasted file that is gone when it is uploaded says so, without Retry, and the draft stays", async () => {
  const { app, released } = await openChat({
    ...DESKTOP,
    disk: { "/home/me/real.txt": { name: "real.txt" } },
    hostUpload: () => {
      throw new Error("pasted_file_unavailable");
    },
  });
  await app.paste("id:chat-composer-input", { text: "/home/me/real.txt" });
  await app.waitFor("Not uploaded: the file is no longer there, or can no longer be read. Copy it again, then paste.");
  expect(app.count("role:button[Retry upload]")).toBe(0);
  expect(app.value("id:chat-composer-input")).toBe("/home/me/real.txt");
  await app.press("role:button[Remove from task: real.txt]");
  await app.waitUntil(() => released.includes("p1"));
});

test("leaving the conversation keeps a path's file with its draft; removed, it goes back to the host", async () => {
  const { app, released } = await openChat({ ...DESKTOP, disk: { "/home/me/real.png": { name: "real.png", head: [...PNG_HEAD, ...new Array(48).fill(0)], tail: PNG_END, size: 120, type: "image/png", preview: "data:image/png;base64,AAAA" } } });
  await app.paste("id:chat-composer-input", { text: "/home/me/real.png" });
  await app.waitUntil(() => app.count("label:Preview file: real.png") === 1);
  await app.press("Other");
  await app.waitFor("label:Preview file: real.png", { state: "gone" });
  expect(released).toEqual([]);
  await app.press("Ops");
  await app.waitFor("label:Preview file: real.png");
  await app.press("role:button[Remove from task: real.png]");
  await app.waitUntil(() => released.includes("p1"));
});

test("while a message is edited a path is text in silence, and the host is not asked; a file is refused with the reason", async () => {
  const task = { id: "t1", task: "Where?", topic_id: "topic-1", status: "done", created_at: NOW, started_at: NOW, finished_at: NOW, result: { final: { output: "Woods." } } };
  const { app, asked, uploads } = await openChat({
    ...DESKTOP,
    disk: { "/home/me/real.txt": { name: "real.txt" } },
    api: { "GET /proxy:/tasks": (request: ApiRequest) => ({ body: { items: request.uri?.includes("topic_id=topic-1") ? [task] : [] } }) },
  });
  await app.waitFor("Woods.");
  await app.press("id:chat-edit");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "Where?");
  await app.clear("id:chat-composer-input");
  await app.paste("id:chat-composer-input", { text: "/home/me/real.txt" });
  await sleep(150);
  expect(app.value("id:chat-composer-input")).toBe("/home/me/real.txt");
  expect(asked).toEqual([]);
  quiet(app);
  await app.paste("id:chat-composer-input", { files: [`${FIXTURES}/report.pdf`] });
  await app.waitFor("Finish or cancel the edit before pasting files: an edit sends text only.");
  expect(uploads).toEqual([]);
});

test("the TODO list's composer takes words only: a pasted file is refused with the reason, a path is words", async () => {
  const asked: unknown[] = [];
  const { app, calls } = await openConsole({
    ...DESKTOP,
    location: "/e/default/todo",
    api: { "GET /proxy:/todo/tasks": { body: { items: [] } } },
    host: { "morph.file.paste": (data: unknown) => (asked.push(data), { ok: false }) },
  });
  await app.waitFor("id:chat-composer-input");
  await app.paste("id:chat-composer-input", { text: "/home/me/real.txt" });
  await sleep(150);
  expect(app.value("id:chat-composer-input")).toBe("/home/me/real.txt");
  quiet(app);
  await app.paste("id:chat-composer-input", { files: [`${FIXTURES}/report.pdf`] });
  await app.waitFor("A job is written in words: pasted files are not added.");
  expect(asked).toEqual([]);
  expect(calls.some((call) => call.uri === "/files/upload")).toBe(false);
});
