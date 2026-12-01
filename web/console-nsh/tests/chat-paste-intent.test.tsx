// FT223: what a paste into the chat composer is meant as, where the field holds a paste's text (the
// desktop app, feature `pasteIntent`). Delivered files and a file manager's copy are taken at once and
// their paths are not put in too; one path that is only text is asked about, with two cards, and its
// text goes in once or never (components/chat/filePaste.ts, heldPaste.ts, PasteIntentDialog.tsx).
//
// Headless: `app.paste` hands the field nsh's paste event and the host is a stand-in; a headless field
// puts text in at its end, wherever its selection is. Where it goes in a real field is in
// tests/web/chat-held-paste.test.tsx (Chrome) and the desktop crate's GPUI window test; what the host
// takes for a file or a directory, in desktop/nsh/src/paste.rs. None is the system's clipboard.
import { expect, open, test } from "nsh/test";
import type { App } from "nsh/test";
import { textNamesFiles, watchPastes } from "../host.js";
import { createComposerPaste, textNamesPasted, type ComposerPasteHost, type PasteAnswer, type PasteChoice } from "../components/chat/filePaste";
import { createHeldPastes, movedRange } from "../components/chat/heldPaste";
import { createPasteQuestions } from "../components/chat/pasteQuestions";
import type { PastedNames, PastedReference } from "../lib/platform";
import { localEndpoint, openConsole, type ApiRequest } from "./harness";

const FIXTURES = "tests/fixtures/paste";
const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }, { id: "topic-2", title: "Other", created_at: NOW, updated_at: NOW }] } };
const FEATURES = ["pickFile", "saveFile", "pickDirectory", "fileDrop", "filePaste", "pasteIntent"];
const REMOTE = { endpoint_ref: "ep_remote", name: "Remote", url: "https://agent.example.com", connected: true, agent_name: "Atlas", mode: "console", can_submit: true, profile_image_url: "" };

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const raw = (name: string, bytes: number[] = [1], type = "application/pdf") => new File([new Uint8Array(bytes)], name, { type });
const reference = (id: string, name: string, type = ""): PastedReference => ({ id, name, size: 4, type, preview: "", head: [1, 2, 3, 4], tail: [1, 2, 3, 4] });
const found = (...files: PastedReference[]): PastedNames => ({ ok: true, files, directory: "" });
const folder = (directory: string, ...files: PastedReference[]): PastedNames => ({ ok: true, files, directory });
const nothing: PastedNames = { ok: false, directories: [] };

/* ---------- where a held paste goes ---------- */

test("the place of a held paste follows what is edited meanwhile", () => {
  const at = (before: string, after: string, start: number, end = start) => {
    const moved = movedRange(before, after, { start, end });
    return [moved.start, moved.end];
  };
  // Typed at its caret, or after it: it stays, before what was typed.
  expect(at("ab", "axb", 1)).toEqual([1, 1]);
  expect(at("ab", "abx", 1)).toEqual([1, 1]);
  // Before it: it moves along.
  expect(at("ab", "xxab", 1)).toEqual([3, 3]);
  expect(at("abcd", "cd", 3)).toEqual([1, 1]);
  // A selection is still the text it was.
  expect(at("one two three", "ONE! two three", 4, 7)).toEqual([5, 8]);
  expect(at("one two", "one two three", 4, 7)).toEqual([4, 7]);
  // Replaced, or partly deleted: a caret where it began, and nothing new is taken for it.
  expect(at("one two three", "one X three", 4, 7)).toEqual([4, 4]);
  expect(at("one two three", "one three", 4, 7)).toEqual([4, 4]);
  expect(at("one two", "", 4, 7)).toEqual([0, 0]);
  expect(at("same", "same", 1, 2)).toEqual([1, 2]);
});

/** A field of text with a selection, as the platforms' are. */
function fakeField(text = "", start = text.length, end = start) {
  const field = { text, selection: { start, end }, composing: false, commands: [] as string[] };
  const held = createHeldPastes({
    value: () => field.text,
    composing: () => field.composing,
    select: (range) => {
      field.commands.push(`select ${range.start} ${range.end}`);
      field.selection = range;
    },
    insertText: (inserted) => {
      field.commands.push(`insert ${inserted}`);
      const { start, end } = field.selection;
      field.text = field.text.slice(0, start) + inserted.replace(/\r\n?/g, "\n") + field.text.slice(end);
      const caret = start + inserted.replace(/\r\n?/g, "\n").length;
      field.selection = { start: caret, end: caret };
    },
  });
  held.selected(field.selection);
  const type = (typed: string) => {
    const { start, end } = field.selection;
    field.text = field.text.slice(0, start) + typed + field.text.slice(end);
    field.selection = { start: start + typed.length, end: start + typed.length };
    held.changed(field.text);
    held.selected(field.selection);
  };
  const move = (from: number, to = from) => {
    field.selection = { start: from, end: to };
    held.selected(field.selection);
  };
  return { field, held, type, move };
}

test("a held text goes in once, where it was pasted, and the user stays where they went on", () => {
  const plain = fakeField("see ");
  const one = plain.held.hold("/tmp/a");
  expect(plain.field.text).toBe("see ");
  one.insert();
  one.insert();
  one.drop();
  // As any paste: nothing is selected for it.
  expect(plain.field.commands).toEqual(["insert /tmp/a"]);
  expect(plain.field.text).toBe("see /tmp/a");

  // Typed on meanwhile: before that, with the caret still after it.
  const ahead = fakeField("see ");
  const path = ahead.held.hold("/tmp/a");
  ahead.type(" now");
  path.insert();
  expect(ahead.field.text).toBe("see /tmp/a now");
  expect(ahead.field.selection).toEqual({ start: 14, end: 14 });
  ahead.type("!");
  expect(ahead.field.text).toBe("see /tmp/a now!");

  // Over a selection, which something else replaced meanwhile: that is kept.
  const over = fakeField("one two three", 4, 7);
  const late = over.held.hold("/tmp/a");
  over.type("X");
  late.insert();
  expect(over.field.text).toBe("one /tmp/aX three");
  // Over a selection that is still there, with the caret moved away from it.
  const kept = fakeField("one two three", 4, 7);
  const replaced = kept.held.hold("/b");
  kept.move(0);
  replaced.insert();
  expect(kept.field.text).toBe("one /b three");
  expect(kept.field.selection).toEqual({ start: 0, end: 0 });

  // Another selection made meanwhile is not overwritten.
  const other = fakeField("one two", 0);
  const first = other.held.hold("/a ");
  other.move(4, 7);
  first.insert();
  expect(other.field.text).toBe("/a one two");
  expect(other.field.selection).toEqual({ start: 7, end: 10 });

  // Dropped: nothing, then or later.
  const none = fakeField("x");
  const gone = none.held.hold("/tmp/a");
  gone.drop();
  gone.insert();
  expect(none.field.commands).toEqual([]);
});

test("pastes held at one place go in in their order, whichever is let in first", () => {
  const { field, held, type } = fakeField("a");
  const first = held.hold("1");
  const second = held.hold("2");
  type("z");
  held.hold("3").insert();
  first.insert();
  second.insert();
  expect(field.text).toBe("a12z3");
  // The later one first: the earlier one is still before it.
  const back = fakeField("a");
  const [one, two] = [back.held.hold("1"), back.held.hold("2")];
  two.insert();
  one.insert();
  expect(back.field.text).toBe("a12");
  // Both over one selection: the later one comes after the earlier, as pasted.
  const over = fakeField("xyz", 1, 2);
  const [left, right] = [over.held.hold("1"), over.held.hold("2")];
  left.insert();
  right.insert();
  expect(over.field.text).toBe("x12z");
  // Line breaks count as the field keeps them.
  const lines = fakeField("");
  const wide = lines.held.hold("a\r\nb\r\n");
  lines.type("c");
  wide.insert();
  expect(lines.field.text).toBe("a\nb\nc");
  expect(lines.field.selection).toEqual({ start: 5, end: 5 });
});

test("a held text waits for an input method's composition to end", () => {
  const { field, held, type } = fakeField("a");
  const path = held.hold("/p");
  field.composing = true;
  path.insert();
  expect(field.commands).toEqual([]);
  type("文");
  field.composing = false;
  held.composed();
  expect(field.text).toBe("a/p文");
});

/* ---------- text that names what came with it ---------- */

test("text beside files is theirs only when it names them, and the browser's host says the same", () => {
  const cases: [boolean, string[], string[], string][] = [
    // Delivered files: a path to a file of that name, a line each, or every name.
    [true, ["shot.png"], [], "/home/me/shot.png"],
    [true, ["shot.png"], [], "'/home/me/shot.png'\n"],
    [true, ["shot.png"], [], "file:///home/me/shot.png"],
    [true, ["a b 文.pdf"], [], "file:///home/me/a%20b%20%E6%96%87.pdf"],
    [true, ["shot.png"], [], "C:\\Users\\me\\shot.png"],
    [true, ["a.txt", "b.txt"], [], "/x/b.txt\n/x/a.txt"],
    [true, ["a.txt", "a.txt"], [], "/x/a.txt\n/y/a.txt"],
    [true, ["a.txt", "b.txt"], [], "/x/a.txt"],
    [true, ["a.txt", "b.txt"], [], "a.txt\nb.txt"],
    [true, ["report.pdf"], [], "report.pdf"],
    // Anything else is the user's.
    [false, ["shot.png"], [], ""],
    [false, ["shot.png"], [], "  \n"],
    [false, ["shot.png"], [], "/home/me/other.png"],
    [false, ["shot.png"], [], "see /home/me/shot.png"],
    [false, ["shot.png"], [], "/home/me/shot.png\nand this"],
    [false, ["a.txt"], [], "/x/a.txt\n/y/a.txt"],
    [false, ["a.txt", "b.txt"], [], "a.txt"],
    [false, ["image.png"], [], "image.png"],
    [false, ["shot.png"], [], "./shot.png"],
    [false, ["shot.png"], [], "https://example.com/shot.png"],
    [false, ["shot.png"], [], "file://server/shot.png"],
    [false, [], [], "/home/me/shot.png"],
    // With the URLs a browser lists, the paths are compared.
    [true, ["x"], ["file:///home/me/a%20b.txt"], "/home/me/a b.txt"],
    [false, ["x"], ["file:///home/me/a%20b.txt"], "/home/you/a b.txt"],
  ];
  for (const [named, files, uris, text] of cases) {
    const what = JSON.stringify([files, uris, text]);
    expect([what, textNamesPasted({ files: files.map((name) => raw(name)), uris, text })]).toEqual([what, named]);
    if (files.length) expect([what, textNamesFiles(text, files.map((name) => ({ name })), uris.join("\r\n"))]).toEqual([what, named]);
  }
  // A file manager's copy alone: how GPUI writes several, a folder, names that are no path.
  const copy = (uris: string[], text: string) => textNamesPasted({ files: [], uris, text });
  expect(copy(["file:///a/b%5Cc", "file:///a/d"], "/a/b\\c/a/d")).toBe(true);
  expect(copy(["file:///C:/a/b", "file:///C:/a/c"], "C:\\a\\bC:\\a\\c")).toBe(true);
  expect(copy(["file:///a/b", "file:///a/d"], "b\nd")).toBe(true);
  expect(copy(["file:///a/b"], "/a/b")).toBe(true);
  expect(copy(["file:///a/b"], "/a/c")).toBe(false);
  expect(copy(["file:///a/b"], "a note")).toBe(false);
  expect(copy(["file:"], "\\\\server\\a")).toBe(false);
});

test("in a browser the composer that takes the files is not given their paths too; every other paste is the browser's", () => {
  let listener: ((event: any) => void) | null = null;
  watchPastes({ hostEvent: () => {} } as any, { addEventListener: (_type: string, added: any) => void (listener = added), removeEventListener: () => {} } as any);
  const paste = (composer: boolean, text: string, names: string[], uris = "") => {
    let prevented = false;
    const asked: string[] = [];
    listener!({
      target: { closest: (selector: string) => (asked.push(selector), composer && selector.includes("chat-composer-takes-files") ? {} : null) },
      preventDefault: () => void (prevented = true),
      clipboardData: { files: names.map((name) => ({ name, arrayBuffer: async () => new ArrayBuffer(0) })), getData: (type: string) => (type === "text/plain" ? text : type === "text/uri-list" ? uris : "") },
    });
    return prevented;
  };
  expect(paste(true, "/home/me/shot.png", ["shot.png"])).toBe(true);
  expect(paste(false, "/home/me/shot.png", ["shot.png"])).toBe(false);
  expect(paste(true, "my words", ["shot.png"])).toBe(false);
  expect(paste(true, "", ["shot.png"])).toBe(false);
  expect(paste(true, "/home/me/shot.png", [])).toBe(false);
});

/* ---------- a composer's pastes, with a stand-in host ---------- */

function pasteHost(overrides: Partial<ComposerPasteHost> = {}) {
  const seen = { asked: [] as string[][], released: [] as string[], taken: [] as string[][], refused: [] as string[], workspaces: [] as string[], questions: [] as PasteChoice[], closed: 0, text: [] as string[] };
  const state = { draft: "d1", workspace: "", endpoint: "a", blocked: "", refusal: "" };
  const looks: ((named: PastedNames) => void)[] = [];
  let reply: ((answer: PasteAnswer) => void) | null = null;
  const paste = createComposerPaste({
    draft: () => (state.draft ? `${state.draft}:${state.workspace}` : ""),
    endpoint: () => state.endpoint,
    blocked: () => state.blocked,
    pathsAvailable: () => true,
    resolve: (entries) => {
      seen.asked.push(entries);
      return new Promise((settle) => looks.push(settle));
    },
    release: (file) => void seen.released.push(file.id),
    takeFiles: (files) => void seen.taken.push(files.map((file) => file.name)),
    workspaceRefusal: () => state.refusal,
    takeWorkspace: (dir) => {
      seen.workspaces.push(dir);
      state.workspace = dir;
    },
    choose: (request, answer) => {
      seen.questions.push(request);
      reply = answer;
      return () => void (seen.closed += 1);
    },
    refuse: (text, type) => void seen.refused.push(`${type}: ${text}`),
    text: (key, values) => `${key}(${values.names ?? values.name ?? ""})`,
    ...overrides,
  });
  /** A paste whose text the field holds. */
  const held = (content: { files?: File[]; uris?: string[]; text?: string }) => {
    const text = content.text ?? "";
    return paste(
      { files: content.files ?? [], uris: content.uris ?? [], text },
      { insert: () => void seen.text.push(`insert ${text}`), drop: () => void seen.text.push(`drop ${text}`) },
    );
  };
  const tick = () => sleep(5);
  const look = async (named: PastedNames) => {
    await tick();
    looks.shift()!(named);
    await tick();
  };
  const answer = (value: PasteAnswer) => reply!(value);
  return { paste, held, seen, state, look, answer, tick };
}

test("a path that is only text asks first, and does one of the two, once", async () => {
  const file = pasteHost();
  const upload = file.held({ text: '"/home/me/a b 文.png"\n' });
  await file.look(found(reference("1", "a b 文.png", "image/png")));
  // Before the answer nothing is done.
  expect([file.seen.taken, file.seen.text, file.seen.released]).toEqual([[], [], []]);
  expect(file.seen.questions).toEqual([{ kind: "file", name: "a b 文.png", image: true, path: "/home/me/a b 文.png" }]);
  file.answer("take");
  file.answer("text");
  // (The stand-in's bytes are no image: refused as any upload is, by the existing check.)
  expect(await upload).toBe("refused");
  expect(file.seen.text).toEqual(['drop "/home/me/a b 文.png"\n']);

  const plain = pasteHost();
  const taken = plain.held({ text: "/home/me/a.pdf" });
  await plain.look(found(reference("1", "a.pdf")));
  plain.answer("take");
  plain.answer("take");
  expect(await taken).toBe("taken");
  expect([plain.seen.taken, plain.seen.text, plain.seen.released]).toEqual([[["a.pdf"]], ["drop /home/me/a.pdf"], []]);

  const words = pasteHost();
  const text = words.held({ text: "'/home/me/a.pdf'\r\n" });
  await words.look(found(reference("1", "a.pdf")));
  words.answer("text");
  words.answer("take");
  expect(await text).toBe("text");
  // The text exactly as pasted; the file goes back.
  expect([words.seen.taken, words.seen.text, words.seen.released]).toEqual([[], ["insert '/home/me/a.pdf'\r\n"], ["1"]]);

  const closed = pasteHost();
  const cancelled = closed.held({ text: "/home/me/a.pdf" });
  await closed.look(found(reference("1", "a.pdf")));
  closed.answer("cancel");
  closed.answer("take");
  expect(await cancelled).toBe("cancelled");
  expect([closed.seen.taken, closed.seen.text, closed.seen.released, closed.seen.refused]).toEqual([[], ["drop /home/me/a.pdf"], ["1"], []]);
});

test("a directory that is only text asks first; chosen, it is looked at again and becomes the workspace", async () => {
  const { held, seen, look, answer, state, tick } = pasteHost();
  const added = held({ text: "/home/me/work" });
  await look(folder("/home/me/work"));
  expect(seen.questions).toEqual([{ kind: "directory", name: "work", image: false, path: "/home/me/work" }]);
  expect(seen.workspaces).toEqual([]);
  answer("take");
  await look(folder("/home/me/work"));
  expect(await added).toBe("taken");
  expect([seen.workspaces, seen.taken, seen.text]).toEqual([["/home/me/work"], [], ["drop /home/me/work"]]);
  // As text: no workspace.
  const text = held({ text: "/home/me/other" });
  await look(folder("/home/me/other"));
  answer("text");
  expect(await text).toBe("text");
  // Gone by then, or a file now: the reason, and no text instead.
  for (const now of [nothing, found(reference("9", "other"))]) {
    const gone = held({ text: "/home/me/other" });
    await look(folder("/home/me/other"));
    answer("take");
    await look(now);
    expect(await gone).toBe("refused");
    expect(seen.refused.pop()).toBe("error: chat_paste_workspace_gone(other)");
    expect(seen.text.pop()).toBe("drop /home/me/other");
  }
  expect(seen.released).toEqual(["9"]);
  // Not to be had here: the reason, and no text instead.
  const refused = held({ text: "/home/me/other" });
  await look(folder("/home/me/other"));
  state.refusal = "remote";
  answer("take");
  await look(folder("/home/me/other"));
  expect(await refused).toBe("refused");
  expect(seen.refused).toEqual(["error: remote"]);
  expect(seen.workspaces).toEqual(["/home/me/work"]);
  // The draft is another one as it is looked at again.
  state.refusal = "";
  const late = held({ text: "/home/me/other" });
  await look(folder("/home/me/other"));
  answer("take");
  await tick();
  state.draft = "d2";
  await look(folder("/home/me/other"));
  expect(await late).toBe("stale");
  expect(seen.workspaces).toEqual(["/home/me/work"]);
});

test("a file manager's copy is taken without asking, and its paths are not put in", async () => {
  const { held, seen, look, state } = pasteHost();
  const files = held({ uris: ["file:///x/a.pdf", "file:///x/b.txt"], text: "/x/a.pdf/x/b.txt" });
  await look(found(reference("1", "a.pdf"), reference("2", "b.txt")));
  expect(await files).toBe("taken");
  expect([seen.taken, seen.text]).toEqual([[["a.pdf", "b.txt"]], ["drop /x/a.pdf/x/b.txt"]]);
  // Other text with it is the user's, at once.
  const noted = held({ uris: ["file:///x/a.pdf"], text: "my note" });
  expect(seen.text.pop()).toBe("insert my note");
  await look(found(reference("3", "a.pdf")));
  expect(await noted).toBe("taken");
  // A folder is the workspace, its files never read; with files, they go into it.
  const dir = held({ uris: ["file:///x/work"], text: "work" });
  await look(folder("/x/work"));
  expect(await dir).toBe("taken");
  const both = held({ uris: ["file:///x/more", "file:///x/c.txt"] });
  await look(folder("/x/more", reference("4", "c.txt")));
  expect(await both).toBe("taken");
  expect([seen.workspaces, seen.taken.at(-1)]).toEqual([["/x/work", "/x/more"], ["c.txt"]]);
  // One that cannot be had says why, and puts nothing in instead.
  state.refusal = "remote";
  const refused = held({ uris: ["file:///x/work", "file:///x/c.txt"], text: "/x/work\n/x/c.txt" });
  await look(folder("/x/work", reference("5", "c.txt")));
  expect(await refused).toBe("refused");
  const several = held({ uris: ["file:///x/work", "file:///x/more"], text: "work\nmore" });
  await look({ ok: false, directories: ["work", "more"] });
  expect(await several).toBe("refused");
  expect(seen.refused).toEqual(["error: remote", "error: chat_paste_multiple_directories(work, more)"]);
  expect([seen.released, seen.text.slice(-2)]).toEqual([["5"], ["drop /x/work\n/x/c.txt", "drop work\nmore"]]);
  // One the host cannot have is the text it came with.
  const gone = held({ uris: ["file:///x/gone"], text: "/x/gone" });
  await look(nothing);
  expect(await gone).toBe("text");
  expect(seen.text.at(-1)).toBe("insert /x/gone");
  expect(await held({ uris: ["file:"], text: "\\\\server\\a" })).toBe("text");
  expect(seen.text.at(-1)).toBe("insert \\\\server\\a");
  expect(seen.questions).toEqual([]);
});

test("delivered files are attached once: their paths are dropped, other text goes in at once", async () => {
  const { held, seen, state } = pasteHost();
  expect(await held({ files: [raw("a.pdf")], uris: ["file:///x/a.pdf"], text: "/x/a.pdf" })).toBe("taken");
  expect(await held({ files: [raw("a.pdf"), raw("a.pdf", [2])], text: "look at these" })).toBe("taken");
  expect(await held({ files: [raw("a.pdf")], text: "/x/other.pdf" })).toBe("taken");
  expect(seen.taken).toEqual([["a.pdf"], ["a.pdf", "a.pdf"], ["a.pdf"]]);
  expect(seen.text).toEqual(["drop /x/a.pdf", "insert look at these", "insert /x/other.pdf"]);
  expect([seen.asked, seen.questions]).toEqual([[], []]);
  // Not to be had now: the reason for the file, and still no path of it.
  state.blocked = "editing";
  expect(await held({ files: [raw("a.pdf")], text: "/x/a.pdf" })).toBe("refused");
  expect(seen.refused).toEqual(["warning: editing"]);
  expect(seen.text.at(-1)).toBe("drop /x/a.pdf");
});

test("everything else is ordinary text, at once, without a question", async () => {
  const { held, seen, state } = pasteHost();
  const texts = ["", "words", "see /x/a.pdf", "/x/a.pdf\n/x/b.pdf", "/x/a.pdf and more\nlines", "./a", "~/a", "//server/a", "https://example.com/a", "file://server/a", "/x/a\tb"];
  for (const text of texts) expect(await held({ text })).toBe("text");
  expect(seen.text).toEqual(texts.map((text) => `insert ${text}`));
  expect(seen.asked).toEqual([]);
  state.blocked = "editing";
  expect(await held({ text: "/x/a.pdf" })).toBe("text");
  expect(seen.text.at(-1)).toBe("insert /x/a.pdf");
  // No host to ask, or no field that holds text.
  const none = pasteHost({ pathsAvailable: () => false });
  expect(await none.held({ text: "/x/a.pdf" })).toBe("text");
  const inserted = pasteHost();
  expect(await inserted.paste({ files: [], uris: [], text: "/x/a.pdf" })).toBe("text");
  expect([seen.asked, none.seen.asked, inserted.seen.asked]).toEqual([[], [], []]);
});

test("a path that cannot be had is text when that is known: missing, failing, hanging, blocked meanwhile", async () => {
  const { held, seen, look, state, tick } = pasteHost();
  const missing = held({ text: "/x/gone" });
  expect(seen.text).toEqual([]);
  await look(nothing);
  expect(await missing).toBe("text");
  const blocked = held({ text: "/x/a" });
  await tick();
  state.blocked = "sending";
  await look(found(reference("1", "a")));
  expect(await blocked).toBe("text");
  expect([seen.text, seen.released, seen.questions]).toEqual([["insert /x/gone", "insert /x/a"], ["1"], []]);

  const failing = pasteHost({ resolve: () => Promise.reject(new Error("no such handler")) });
  expect(await failing.held({ text: "/x/a" })).toBe("text");
  let late!: (named: PastedNames) => void;
  const hanging = pasteHost({ resolve: () => new Promise((settle) => (late = settle)), resolveTimeoutMs: 20 });
  expect(await hanging.held({ text: "/mnt/stuck/a" })).toBe("text");
  late(found(reference("9", "a")));
  await hanging.tick();
  expect([failing.seen.text, hanging.seen.text, hanging.seen.released, hanging.seen.questions]).toEqual([["insert /x/a"], ["insert /mnt/stuck/a"], ["9"], []]);
});

test("a look or a question whose draft is gone comes to nothing: no text, no file, no workspace, no words", async () => {
  for (const change of ["draft", "endpoint", "page"] as const) {
    const { paste, held, seen, state, look } = pasteHost();
    const leave = () => {
      if (change === "endpoint") state.endpoint = "b";
      else state.draft = change === "draft" ? "d2" : "";
    };
    const looking = held({ text: "/x/a" });
    const waiting = held({ text: "/x/b" });
    await sleep(5);
    leave();
    await look(found(reference("1", "a")));
    expect([await looking, await waiting]).toEqual(["stale", "stale"]);
    expect([seen.asked, seen.released, seen.text]).toEqual([[["/x/a"]], ["1"], ["drop /x/a", "drop /x/b"]]);

    state.draft = "d1";
    state.endpoint = "a";
    const asked = held({ text: "/x/c" });
    await look(found(reference("2", "c")));
    paste.recheck();
    expect(seen.closed).toBe(0);
    leave();
    if (change === "page") paste.close();
    else paste.recheck();
    expect(await asked).toBe("stale");
    expect([seen.closed, seen.released, seen.text.at(-1)]).toEqual([1, ["1", "2"], "drop /x/c"]);
    expect([seen.taken, seen.workspaces, seen.refused]).toEqual([[], [], []]);
  }
  // A send or an edit that begins under a question ends it, in the same draft too.
  const { paste, held, seen, state, look } = pasteHost();
  const asked = held({ text: "/x/a" });
  await look(found(reference("1", "a")));
  state.blocked = "sending";
  paste.recheck();
  expect(await asked).toBe("cancelled");
  expect([seen.released, seen.text]).toEqual([["1"], ["drop /x/a"]]);
});

test("quick pastes are asked about one after another, in their order, and a workspace taken by one keeps the next", async () => {
  const { held, seen, look, answer, tick } = pasteHost();
  const first = held({ text: "/x/work" });
  const second = held({ text: "/x/a" });
  const third = held({ files: [raw("c.pdf")], text: "" });
  await look(folder("/x/work"));
  expect(seen.asked.length).toBe(1);
  answer("take");
  await look(folder("/x/work"));
  expect(await first).toBe("taken");
  await look(found(reference("1", "a")));
  expect(seen.questions.map((each) => each.name)).toEqual(["work", "a"]);
  // The delivered file waits for the question before it.
  await tick();
  expect(seen.taken).toEqual([]);
  answer("take");
  expect([await second, await third]).toEqual(["taken", "taken"]);
  expect(seen.taken).toEqual([["a"], ["c.pdf"]]);
  // The same path pasted again is its own paste.
  const again = held({ text: "/x/a" });
  await look(found(reference("2", "a")));
  answer("take");
  expect(await again).toBe("taken");
  expect(seen.taken.length).toBe(3);
});

test("questions are asked one at a time: a card's second press, a refused workspace and a dialog still going out answer nothing", async () => {
  const state = { now: 1000, unavailable: "", gone: 0 };
  const questions = createPasteQuestions({ unavailable: () => state.unavailable, onGone: () => void (state.gone += 1), now: () => state.now });
  const answers: string[] = [];
  const choice = (name: string, kind: "file" | "directory" = "file"): PasteChoice => ({ kind, name, image: false, path: `/x/${name}` });
  const ask = (name: string, kind?: "file" | "directory") => questions.choose(choice(name, kind), (answer) => answers.push(`${name} ${answer}`));
  const on = () => questions.question()?.choice.name ?? "";
  ask("a");
  expect(on()).toBe("a");
  questions.answer("take");
  questions.answer("text");
  expect([answers, on()]).toEqual([["a take"], ""]);
  // The next one waits for the dialog, and then for a press of its own.
  ask("b");
  questions.answer("text");
  expect(on()).toBe("");
  questions.gone();
  expect(on()).toBe("b");
  state.now += 399;
  questions.answer("take");
  expect(answers).toEqual(["a take"]);
  state.now += 1;
  questions.answer("text");
  expect(answers).toEqual(["a take", "b text"]);
  questions.gone();
  expect(state.gone).toBe(1);
  // Closing is never too soon.
  ask("c");
  questions.answer("cancel");
  questions.gone();
  expect(answers.at(-1)).toBe("c cancel");
  // A workspace that cannot be had is not taken, whatever pressed it.
  state.now += 1000;
  ask("d", "directory");
  state.unavailable = "remote";
  questions.answer("take");
  expect(on()).toBe("d");
  state.unavailable = "";
  questions.answer("take");
  expect(answers.at(-1)).toBe("d take");
  // Closed unanswered, on screen or still waiting.
  questions.gone();
  const close = ask("e");
  close();
  ask("f")();
  questions.gone();
  expect([on(), answers.length]).toEqual(["", 4]);
  // A dialog that never said it was gone holds up nothing for long.
  ask("g")();
  ask("h");
  expect(on()).toBe("");
  await sleep(1100);
  expect(on()).toBe("h");
});

/* ---------- the field and the question, while the host looks ---------- */

const shown = (app: App, name: string) => JSON.parse((app.texts().find((text) => text.startsWith(`${name}=`)) ?? `${name}=null`).slice(name.length + 1));

test("the composer's field holds a path until it is answered, and ordinary text goes in as it is pasted", async () => {
  const app = await open("./fixtures/composer-paste-app.tsx", { width: 800, height: 600, locale: "en-US" });
  await app.waitFor("id:chat-composer-input");
  await app.press("id:desktop");
  await app.press("id:hold");
  await app.type("id:chat-composer-input", "see ");
  await app.paste("id:chat-composer-input", { text: "words\n" });
  expect(shown(app, "draft")).toBe("see words\n");
  await app.paste("id:chat-composer-input", { text: "/tmp/gone" });
  await app.waitUntil(() => shown(app, "asked").length === 1);
  expect(shown(app, "draft")).toBe("see words\n");
  await app.press("id:none");
  await app.waitUntil(() => shown(app, "draft") === "see words\n/tmp/gone");
  // Found: asked, then in as text, or attached without it, or neither.
  for (const [press, draft, attached] of [
    ["id:text", "see words\n/tmp/gone'/tmp/a b.txt'\n", 0],
    ["id:take", "see words\n/tmp/gone'/tmp/a b.txt'\n", 1],
    ["id:cancel", "see words\n/tmp/gone'/tmp/a b.txt'\n", 1],
  ] as const) {
    const before = shown(app, "draft");
    await app.paste("id:chat-composer-input", { text: "'/tmp/a b.txt'\n" });
    await app.press("id:answer");
    await app.waitUntil(() => shown(app, "question") === "/tmp/a b.txt");
    expect(shown(app, "draft")).toBe(before);
    await app.press(press);
    await app.waitUntil(() => shown(app, "draft") === draft && shown(app, "attached").length === attached);
  }
  expect(shown(app, "released").length).toBe(2);
  expect([shown(app, "sent"), shown(app, "refusals")]).toEqual([0, []]);
});

test("what is typed while the host looks stays; a look whose draft is gone puts nothing in the next one", async () => {
  const app = await open("./fixtures/composer-paste-app.tsx", { width: 800, height: 600, locale: "en-US" });
  await app.waitFor("id:chat-composer-input");
  await app.press("id:desktop");
  await app.press("id:hold");
  await app.paste("id:chat-composer-input", { text: "/tmp/a.txt" });
  await app.waitUntil(() => shown(app, "asked").length === 1);
  await app.type("id:chat-composer-input", "typed");
  expect(shown(app, "draft")).toBe("typed");
  await app.press("id:none");
  // (A headless field puts text in at its end: where it goes is in tests/web/chat-held-paste.test.tsx.)
  await app.waitUntil(() => shown(app, "draft").includes("/tmp/a.txt"));
  expect(shown(app, "draft")).toContain("typed");
  const draft = shown(app, "draft");
  await app.paste("id:chat-composer-input", { text: "/tmp/b.txt" });
  await app.waitUntil(() => shown(app, "asked").length === 2);
  await app.press("id:next-draft");
  await app.press("id:answer");
  await app.waitUntil(() => shown(app, "released").length === 1);
  expect([shown(app, "draft"), shown(app, "question"), shown(app, "attached"), shown(app, "refusals")]).toEqual([draft, "", [], []]);
});

/* ---------- the real console ---------- */

interface DesktopOptions {
  location?: string;
  features?: string[];
  /** What the stand-in host finds, by entry; "dir" is a directory. A function may answer later, or another way the next time. */
  disk?: Record<string, "dir" | Partial<PastedReference> | (() => unknown)>;
  api?: Record<string, any>;
  hostUpload?: () => any;
  width?: number;
}

async function openChat(options: DesktopOptions = {}) {
  const asked: any[] = [];
  const uploads: any[] = [];
  const released: string[] = [];
  const posts: any[] = [];
  let next = 0;
  const { app, calls } = await openConsole({
    runtime: "desktop",
    features: options.features ?? FEATURES,
    location: options.location ?? "/e/default/chat/topic-1",
    endpoints: [localEndpoint(), REMOTE],
    ...(options.width ? { width: options.width } : {}),
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "see", status: "running", topic_id: "topic-1", created_at: NOW } },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        posts.push(request.json);
        return { body: { id: "task-1", status: "queued", topic_id: "topic-1" } };
      },
      ...(options.api || {}),
    },
    host: {
      "morph.file.paste": async (data: any) => {
        asked.push(data);
        const files: any[] = [];
        const directories: string[] = [];
        for (const entry of data.entries as string[]) {
          let item: any = options.disk?.[entry];
          if (typeof item === "function") item = await item();
          if (!item) return { ok: false };
          if (item !== "dir") files.push({ id: `p${++next}`, name: entry.split("/").pop(), size: 12, type: "", preview: "", head: [1, 2], tail: [1, 2], ...item });
          else if (!data.directories) return { ok: false };
          else directories.push(entry.replace("file://", ""));
        }
        if (directories.length > 1) return { ok: false, reason: "multiple_directories", names: directories.map((dir) => dir.split("/").pop()) };
        return { ok: true, files, directory: directories[0] ?? "" };
      },
      "morph.file.upload": (data: any) => {
        uploads.push(data);
        return options.hostUpload?.() ?? { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ files: [{ name: `up-${data.id}.pdf`, dir_name: "file_cache_dir", path: `host-${data.id}`, size_bytes: 12 }] }) };
      },
      "morph.file.release": ({ id }: { id: string }) => {
        released.push(id);
        return null;
      },
    },
  });
  await app.waitFor("id:chat-composer-input");
  return { app, calls, asked, uploads, released, posts };
}

const INPUT = "id:chat-composer-input";
const TAKE = "id:chat-paste-intent-take";
const TEXT = "id:chat-paste-intent-text";
const asks = (app: App) => app.waitFor(TEXT);
const closed = (app: App) => app.waitFor("id:chat-paste-intent-path", { state: "gone" });
const workspace = (app: App, dir: string) => app.count("id:chat-composer-workspace") === 1 && app.count(`label:Workspace for the next message: ${dir}`) === 1;
const quiet = (app: App) => expect(app.count("role:button[Dismiss]")).toBe(0);

test("a pasted path to a file asks on two cards: Upload file attaches it without its text", async () => {
  const { app, asked, uploads, posts } = await openChat({ disk: { "/home/me/a b 文.pdf": {} } });
  await app.type(INPUT, "read ");
  await app.paste(INPUT, { text: "'/home/me/a b 文.pdf'\n" });
  await asks(app);
  expect(asked).toEqual([{ entries: ["/home/me/a b 文.pdf"], directories: true }]);
  expect([app.value(INPUT), uploads.length]).toEqual(["read ", 0]);
  expect(app.count("role:button[Upload file]") + app.count("label:Upload file")).toBeGreaterThan(0);
  expect(app.shows("Insert text")).toBe(true);
  expect(app.shows("/home/me/a b 文.pdf")).toBe(true);
  // The cards are the whole answer: no row of buttons.
  expect(app.count("id:chat-paste-intent-footer")).toBe(0);
  await app.press(TAKE);
  await app.waitUntil(() => uploads.length === 1);
  await closed(app);
  expect(uploads[0].id).toBe("p1");
  expect(app.value(INPUT)).toBe("read ");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  quiet(app);
  expect(posts).toEqual([]);
  // The field has the focus again: typing goes on in it.
  await app.keyboard.press("x");
  await app.waitUntil(() => app.value(INPUT) === "read x");
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => posts.length === 1);
  expect(posts[0].file_references.map((file: any) => file.path)).toEqual(["host-p1"]);
  expect(JSON.stringify([uploads, posts])).not.toContain("/home/me");
  expect(uploads.length).toBe(1);
});

test("Insert text puts in what was pasted, once, and gives the file back; closing does neither", async () => {
  const { app, uploads, released } = await openChat({ disk: { "/home/me/a.pdf": {}, "/home/me/b.pdf": {} } });
  await app.paste(INPUT, { text: '"/home/me/a.pdf"\n' });
  await asks(app);
  await app.press(TEXT);
  await app.waitUntil(() => app.value(INPUT) === '"/home/me/a.pdf"\n');
  await closed(app);
  await app.waitUntil(() => released.includes("p1"));
  for (const close of [() => app.keyboard.press("escape"), () => app.press("id:chat-paste-intent-close")]) {
    await app.paste(INPUT, { text: "/home/me/b.pdf" });
    await asks(app);
    await close();
    await closed(app);
    expect(app.value(INPUT)).toBe('"/home/me/a.pdf"\n');
  }
  await app.waitUntil(() => released.length === 3);
  await app.keyboard.press("x");
  await app.waitUntil(() => app.value(INPUT) === '"/home/me/a.pdf"\nx');
  expect(uploads).toEqual([]);
  quiet(app);
});

test("a pasted path to a directory offers the workspace; it is the next message's, and nothing is uploaded", async () => {
  const { app, uploads, posts, asked, calls } = await openChat({ disk: { "/home/me/work": "dir", "file:///home/me/other": "dir" } });
  await app.paste(INPUT, { text: "/home/me/work" });
  await asks(app);
  expect(app.shows("Add workspace")).toBe(true);
  expect(workspace(app, "/home/me/work")).toBe(false);
  await app.press(TAKE);
  await app.waitUntil(() => workspace(app, "/home/me/work"));
  await closed(app);
  // Asked again as it was taken.
  expect(asked.length).toBe(2);
  expect(app.value(INPUT)).toBe("");
  // A copied folder is taken without asking, in place of the one chosen before.
  await app.paste(INPUT, { uris: ["file:///home/me/other"], text: "/home/me/other" });
  await app.waitUntil(() => workspace(app, "/home/me/other"));
  expect([app.value(INPUT), app.count(TEXT)]).toEqual(["", 0]);
  await app.type(INPUT, "go");
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => posts.length === 1);
  expect(posts[0].workspace_dir).toBe("/home/me/other");
  expect(uploads).toEqual([]);
  // Not the list of known workspaces: that is not this.
  expect(calls.some((call) => call.method === "POST" && call.uri?.startsWith("/workspace/known"))).toBe(false);
});

test("an agent on another machine takes no directory of this one: the card says why, the text can still go in", async () => {
  const { app, uploads } = await openChat({ location: "/e/ep_remote/chat", disk: { "/home/me/work": "dir", "file:///home/me/work": "dir", "/home/me/a.pdf": {} } });
  await app.paste(INPUT, { text: "/home/me/work" });
  await asks(app);
  expect(app.enabled(TAKE)).toBe(false);
  expect(app.shows("Remote runs on another machine and cannot work in a folder of this computer. Use Attach Workspace to choose a folder on its machine.")).toBe(true);
  await app.press(TEXT);
  await app.waitUntil(() => app.value(INPUT) === "/home/me/work");
  await closed(app);
  expect(app.count("id:chat-composer-workspace")).toBe(0);
  // Copied, it is refused with the reason, and no path is put in instead.
  await app.paste(INPUT, { uris: ["file:///home/me/work"], text: "/home/me/work" });
  await app.waitFor("Remote runs on another machine and cannot work in a folder of this computer. Use Attach Workspace to choose a folder on its machine.");
  expect(app.value(INPUT)).toBe("/home/me/work");
  expect([app.count("id:chat-composer-workspace"), uploads.length]).toEqual([0, 0]);
});

test("copied files and delivered ones are attached without asking and without their paths; other text stays", async () => {
  const { app, uploads } = await openChat({ disk: { "file:///home/me/a.pdf": {}, "file:///home/me/b.pdf": {} } , api: { "POST /proxy:/files/upload": { body: { files: [{ name: "report.pdf", dir_name: "file_cache_dir", path: "r", size_bytes: 12 }] } } } });
  await app.paste(INPUT, { uris: ["file:///home/me/a.pdf"], text: "/home/me/a.pdf" });
  await app.waitUntil(() => uploads.length === 1);
  await app.paste(INPUT, { files: [`${FIXTURES}/report.pdf`], text: "/home/me/report.pdf" });
  await app.waitFor("report.pdf");
  expect(app.value(INPUT)).toBe("");
  await app.paste(INPUT, { uris: ["file:///home/me/b.pdf"], text: "my note" });
  await app.waitUntil(() => uploads.length === 2);
  expect(app.value(INPUT)).toBe("my note");
  expect(app.count(TEXT)).toBe(0);
});

test("a path the host cannot have, several paths and words are text, without a question", async () => {
  const { app, asked, uploads } = await openChat({ disk: { "/home/me/a.pdf": {} } });
  let value = "";
  for (const text of ["/home/me/gone.pdf", "see /home/me/a.pdf", "/home/me/a.pdf\n/home/me/a.pdf", "~/a.pdf", "/home/me/"]) {
    await app.paste(INPUT, { text: `${text}\n` });
    value += `${text}\n`;
    await app.waitUntil(() => app.value(INPUT) === value);
  }
  expect(asked.map((each) => each.entries)).toEqual([["/home/me/gone.pdf"], ["/home/me/"]]);
  expect([uploads.length, app.count(TEXT)]).toEqual([0, 0]);
  quiet(app);
  // What the platform put in by itself is not put in again, nor asked about.
  await app.paste(INPUT, { text: "/home/me/a.pdf", uris: ["file:#morph-inserted"] });
  await sleep(150);
  expect([app.value(INPUT), app.count(TEXT), asked.length]).toEqual([value, 0, 2]);
});

for (const [what, location] of [
  ["another conversation", "/e/default/chat/topic-2"],
  ["another agent", "/e/ep_remote/chat"],
  ["another page", "/e/default/settings"],
] as const) {
  test(`a question goes with its draft when the way leads to ${what}: no file, no text, in either`, async () => {
    const { app, uploads, released } = await openChat({ disk: { "/home/me/a.pdf": {} } });
    await app.type(INPUT, "draft");
    await app.paste(INPUT, { text: "/home/me/a.pdf" });
    await asks(app);
    await app.host.send("morph.pop", { location });
    await closed(app);
    await app.waitUntil(() => released.includes("p1"));
    if (what !== "another page") {
      await app.waitFor(INPUT);
      expect(app.value(INPUT)).toBe("");
    }
    await app.host.send("morph.pop", { location: "/e/default/chat/topic-1" });
    await app.waitFor(INPUT);
    await app.waitUntil(() => app.value(INPUT) === "draft");
    expect([uploads.length, app.count(TEXT)]).toEqual([0, 0]);
    quiet(app);
  });
}

test("a double press of a card answers one question, and the next one waits for its own", async () => {
  const { app, uploads, released } = await openChat({ disk: { "/home/me/a.pdf": {}, "/home/me/b.pdf": {} } });
  await app.paste(INPUT, { text: "/home/me/a.pdf" });
  await app.paste(INPUT, { text: "/home/me/b.pdf" });
  await app.waitFor("/home/me/a.pdf");
  await app.press(TAKE);
  await app.press(TAKE).catch(() => {});
  await app.waitUntil(() => uploads.length === 1);
  await app.waitFor("/home/me/b.pdf");
  expect(uploads.length).toBe(1);
  await sleep(450);
  await app.press(TEXT);
  await app.waitUntil(() => app.value(INPUT) === "/home/me/b.pdf");
  await closed(app);
  expect(uploads.map((upload) => upload.id)).toEqual(["p1"]);
  await app.waitUntil(() => released.includes("p2"));
});

test("a file that is gone at its upload says so on its pill, and no path is put in instead", async () => {
  const { app } = await openChat({
    disk: { "/home/me/a.pdf": {} },
    hostUpload: () => {
      throw new Error("pasted_file_unavailable");
    },
  });
  await app.paste(INPUT, { text: "/home/me/a.pdf" });
  await asks(app);
  await app.press(TAKE);
  await app.waitFor("Not uploaded: the file is no longer there, or can no longer be read. Copy it again, then paste.");
  expect(app.value(INPUT)).toBe("");
  // And a directory, by the time its card is pressed.
  let there = true;
  const gone = await openChat({ disk: { "/home/me/work": () => (there ? "dir" : null) } });
  await gone.app.paste(INPUT, { text: "/home/me/work" });
  await asks(gone.app);
  there = false;
  await gone.app.press(TAKE);
  await gone.app.waitFor("Nothing was added: work could not be read. Check that it still exists and that this app may open it, then paste again.");
  expect([gone.app.value(INPUT), gone.app.count("id:chat-composer-workspace")]).toEqual(["", 0]);
});

test("while a message is edited a path is text in silence, and the host is not asked", async () => {
  const task = { id: "t1", task: "Where?", topic_id: "topic-1", status: "done", created_at: NOW, started_at: NOW, finished_at: NOW, result: { final: { output: "Woods." } } };
  const { app, asked } = await openChat({
    disk: { "/home/me/a.pdf": {} },
    api: { "GET /proxy:/tasks": (request: ApiRequest) => ({ body: { items: request.uri?.includes("topic_id=topic-1") ? [task] : [] } }) },
  });
  await app.waitFor("Woods.");
  await app.press("id:chat-edit");
  await app.waitUntil(() => app.value(INPUT) === "Where?");
  await app.paste(INPUT, { text: "/home/me/a.pdf", uris: ["file:///home/me/a.pdf"] });
  await app.waitUntil(() => app.value(INPUT) === "Where?/home/me/a.pdf");
  expect([asked.length, app.count(TEXT)]).toEqual([0, 0]);
  quiet(app);
});

test("the TODO list's field keeps its pastes: no question there", async () => {
  const asked: unknown[] = [];
  const { app } = await openConsole({
    runtime: "desktop",
    features: FEATURES,
    location: "/e/default/todo",
    api: { "GET /proxy:/todo/tasks": { body: { items: [] } } },
    host: { "morph.file.paste": (data: unknown) => (asked.push(data), { ok: false }) },
  });
  await app.waitFor(INPUT);
  await app.paste(INPUT, { text: "/home/me/a.pdf" });
  await sleep(150);
  expect([app.value(INPUT), asked.length, app.count(TEXT)]).toEqual(["/home/me/a.pdf", 0, 0]);
});
