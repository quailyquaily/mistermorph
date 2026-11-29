// Images pasted into the chat composer (FT197): a screenshot or an image copied in another app,
// pasted with Ctrl/Cmd+V, the edit menu's Paste, Android's long-press Paste or a keyboard's image
// (Gboard's clipboard), or the iPhone's edit menu. This is the image's part of a paste: what its
// bytes are and what it is attached as; filePaste.ts takes the paste itself (its order, the other
// files, the paths, the budgets).
//
// What the platform says of a pasted file is not trusted: nsh names an image of unknown bytes
// `image.png` (nsh-core `PastedFile::image`), a browser may give no name or a wrong type. The bytes
// decide: PNG, JPEG and WebP (what the agent shows the model, internal/imagemime) are taken, named
// with their own extension; GIF, BMP, TIFF, HEIC, AVIF and SVG are refused with the formats that
// work (no conversion here; the desktop app turns BMP and TIFF into PNG before they get here); bytes
// that are no image, an empty file or a truncated PNG/WebP are refused as unreadable.
//
// What the model is shown is another matter: a large original is attached all the same. The
// console's agent shows the model at most three images of a message, each at most 5 MiB, and fails
// a task with a larger one (cmd/mistermorph/consolecmd console_file_references.go), so the send
// refuses such a draft (draftImageLimitMessage) and the pill says why (modelImageNote).
import { droppedNames } from "./fileDrop";
import { formatLimit, PASTE_BATCH_MAX_BYTES, UPLOAD_MAX_FILE_BYTES } from "./uploads";

/** The console agent's limits for the images a message shows the model (consolecmd consoleLLMMaxImage*). */
export const MODEL_IMAGE_MAX_BYTES = 5 * 1024 * 1024;
export const MODEL_IMAGE_MAX_COUNT = 3;

/** What the bytes of a pasted file are. */
export type ImageKind = "png" | "jpeg" | "webp" | "gif" | "bmp" | "tiff" | "heic" | "avif" | "svg" | "";

/** The formats the model is shown, with the type and extension a pasted one is given. */
const MODEL_FORMATS: Partial<Record<ImageKind, { mime: string; extension: string }>> = {
  png: { mime: "image/png", extension: "png" },
  jpeg: { mime: "image/jpeg", extension: "jpg" },
  webp: { mime: "image/webp", extension: "webp" },
};

/** Names of the formats refused, as the refusal says them. */
const FORMAT_NAMES: Record<string, string> = {
  gif: "GIF",
  bmp: "BMP",
  tiff: "TIFF",
  heic: "HEIC",
  avif: "AVIF",
  svg: "SVG",
};

/** How many bytes of a file's start and end the check reads. */
export const HEAD = 64;
export const TAIL = 64;

const ascii = (bytes: Uint8Array, at: number, text: string) => {
  if (bytes.length < at + text.length) return false;
  for (let i = 0; i < text.length; i++) if (bytes[at + i] !== text.charCodeAt(i)) return false;
  return true;
};

/** The image format of a file's first bytes, or "" for bytes that are none of them. */
export function sniffImage(head: Uint8Array): ImageKind {
  const b = head;
  if (b.length >= 8 && b[0] === 0x89 && ascii(b, 1, "PNG\r\n\x1a\n")) return "png";
  if (b.length >= 3 && b[0] === 0xff && b[1] === 0xd8 && b[2] === 0xff) return "jpeg";
  if (ascii(b, 0, "RIFF") && ascii(b, 8, "WEBP")) return "webp";
  if (ascii(b, 0, "GIF87a") || ascii(b, 0, "GIF89a")) return "gif";
  if (ascii(b, 0, "BM") && b.length >= 14) return "bmp";
  if ((ascii(b, 0, "II") && b[2] === 42 && b[3] === 0) || (ascii(b, 0, "MM") && b[2] === 0 && b[3] === 42)) return "tiff";
  if (ascii(b, 4, "ftyp")) {
    const brand = String.fromCharCode(...b.slice(8, 12));
    if (brand === "avif" || brand === "avis") return "avif";
    if (["heic", "heix", "heim", "heis", "hevc", "hevx", "mif1", "msf1"].includes(brand)) return "heic";
  }
  // Markup: an SVG or HTML (never shown as an image, never run).
  let at = 0;
  if (b[0] === 0xef && b[1] === 0xbb && b[2] === 0xbf) at = 3;
  while (at < b.length && (b[at] === 0x20 || b[at] === 0x09 || b[at] === 0x0a || b[at] === 0x0d)) at++;
  if (b[at] === 0x3c /* < */) return "svg";
  return "";
}

/**
 * Whether the bytes of a file that starts as a `kind` image hold together as far as can be seen
 * without decoding it: a PNG starts with its header chunk and ends with its end chunk, a WebP's
 * RIFF size fits the file. A JPEG has no end that can be relied on (cameras append data after it).
 */
export function imageIntact(kind: ImageKind, head: Uint8Array, tail: Uint8Array, size: number): boolean {
  if (kind === "png") {
    if (size < 57 || !ascii(head, 12, "IHDR")) return false;
    for (let i = tail.length - 8; i >= 0; i--) if (ascii(tail, i, "IEND")) return true;
    return false;
  }
  if (kind === "webp") {
    if (head.length < 16) return false;
    const riff = (head[4] | (head[5] << 8) | (head[6] << 16) | (head[7] << 24)) >>> 0;
    if (riff + 8 > size) return false;
    return ascii(head, 12, "VP8 ") || ascii(head, 12, "VP8L") || ascii(head, 12, "VP8X");
  }
  if (kind === "jpeg") return size >= 125;
  return true;
}

/** Whether an attachment of this name is an image the agent shows the model (imagemime: by extension). */
export function isModelImageName(name: unknown): boolean {
  return /\.(png|jpe?g|webp)$/i.test(String(name || "").trim());
}

/** Names nsh and browsers give an image that had none: they say nothing of the image. */
const GENERIC_NAME = /^(image|clipboard|unknown|untitled|blob)(\.[a-z0-9]+)?$/i;
/** Those of them that stand for a payload without a name: no extension of another kind of file. */
const UNNAMED = /^((image|clipboard|blob)(\.(png|jpe?g|webp|gif|bmp|tiff?|heic|heif|avif|svg))?)?$/i;
const IMAGE_EXTENSION = /\.(png|jpe?g|webp|gif|bmp|tiff?|heic|heif|avif|svg)$/i;

const GENERIC_TYPES = new Set(["", "application/octet-stream", "binary/octet-stream"]);

/**
 * Whether a pasted file is held to be an image (and so must be one the model can be shown), by what
 * it says it is and, for one that says nothing, by its bytes; else it is an ordinary file, attached
 * as it is. An image's type or extension is a claim the bytes must keep; so is having neither a name
 * nor a type (a clipboard's bare image). A named file of no known type is an image only when its
 * first bytes are unmistakably one: two letters (BMP), a TIFF header (camera raws) or markup are not.
 * `onDisk`: a file of this device, which is what its own name says.
 */
export function heldAsImage(file: { name: string; type: string; kind: ImageKind; onDisk?: boolean }): boolean {
  const name = String(file.name || "").trim();
  const type = String(file.type || "").split(";")[0].trim().toLowerCase();
  if (file.onDisk) return IMAGE_EXTENSION.test(name);
  const unnamed = UNNAMED.test(name);
  if (type.startsWith("image/")) return true;
  // `image.png` of a PDF's type is a file that came without a name (the web runtime's word for it).
  if (unnamed) return GENERIC_TYPES.has(type);
  if (IMAGE_EXTENSION.test(name)) return true;
  return GENERIC_TYPES.has(type) && ["png", "jpeg", "webp", "gif"].includes(file.kind);
}

/** Whether a pasted file came without a name of its own. */
export const isUnnamed = (name: unknown) => UNNAMED.test(String(name || "").trim());

export type PasteRefusalReason = "empty" | "unreadable" | "unsupported" | "corrupt" | "too_large" | "batch_too_large";

export interface PasteRefusal {
  name: string;
  reason: PasteRefusalReason;
  /** The format of an unsupported image ("GIF"). */
  format?: string;
}

/** The name an accepted image is attached as: its own stem with the extension of its bytes. */
function imageName(name: string, extension: string, onDisk: boolean, nextNumber: () => number): string {
  const trimmed = String(name || "").trim().replace(/[\\/]/g, "_");
  if (!trimmed || (!onDisk && GENERIC_NAME.test(trimmed))) return `clipboard-image-${nextNumber()}.${extension}`;
  const own = extension === "jpg" ? /\.jpe?g$/i : new RegExp(`\\.${extension}$`, "i");
  if (onDisk && own.test(trimmed)) return trimmed;
  const dot = trimmed.lastIndexOf(".");
  const stem = dot > 0 ? trimmed.slice(0, dot) : trimmed;
  return `${stem}.${extension}`;
}

/** The bytes at a file's ends. */
export interface FileEdges {
  head: Uint8Array;
  tail: Uint8Array;
}

/** What an image is attached as (its name, given once it is attached, and its type), or why it is not. */
export type CheckedImage = { name: (nextNumber: () => number) => string; type: string } | { refusal: PasteRefusal };

/** Looks at the first and last bytes of a file held to be an image. */
export function checkImage(file: { name: string; size: number; edges: FileEdges; onDisk: boolean }): CheckedImage {
  const { name, size, edges } = file;
  if (size <= 0) return { refusal: { name, reason: "empty" } };
  const kind = sniffImage(edges.head);
  const format = MODEL_FORMATS[kind];
  if (!format) {
    return { refusal: kind && FORMAT_NAMES[kind] ? { name, reason: "unsupported", format: FORMAT_NAMES[kind] } : { name, reason: "corrupt" } };
  }
  if (!imageIntact(kind, edges.head, edges.tail, size)) return { refusal: { name, reason: "corrupt" } };
  return { name: (nextNumber) => imageName(name, format.extension, file.onDisk, nextNumber), type: format.mime };
}

/** The message key of a refusal reason (with `{names}`, and `{format}` for unsupported ones). */
export function pasteRefusalKey(reason: PasteRefusalReason): string {
  switch (reason) {
    case "unsupported":
      return "chat_composer_paste_unsupported";
    case "too_large":
      return "chat_composer_paste_too_large";
    case "batch_too_large":
      return "chat_composer_paste_batch_too_large";
    case "unreadable":
      return "chat_composer_paste_file_unreadable";
    default:
      return "chat_composer_paste_corrupt";
  }
}

/** One line per reason, in the order the reasons first came, naming the files (unnamed: "file"). */
export function pasteRefusalLines(refused: PasteRefusal[], text: (key: string, values: Record<string, string>) => string): string[] {
  const groups = new Map<string, { names: string[]; formats: string[] }>();
  for (const refusal of refused) {
    const key = pasteRefusalKey(refusal.reason);
    const group = groups.get(key) ?? { names: [], formats: [] };
    group.names.push(refusal.name || "file");
    if (refusal.format && !group.formats.includes(refusal.format)) group.formats.push(refusal.format);
    groups.set(key, group);
  }
  return [...groups.entries()].map(([key, group]) =>
    text(key, {
      names: droppedNames(group.names),
      format: group.formats.join(", "),
      limit: formatLimit(UPLOAD_MAX_FILE_BYTES),
      batch: formatLimit(PASTE_BATCH_MAX_BYTES),
    }),
  );
}

/** What an attachment's pill says of the model: an image over its size is stored, not shown to it. */
export function modelImageNote(name: unknown, sizeBytes: unknown, text: (key: string, values?: Record<string, string>) => string): string {
  return isModelImageName(name) && Number(sizeBytes) > MODEL_IMAGE_MAX_BYTES
    ? text("chat_composer_file_model_too_large", { limit: formatLimit(MODEL_IMAGE_MAX_BYTES) })
    : "";
}

/** The draft's images over the model's limits, as the send refuses them: why, or "". */
export function draftImageLimitMessage(
  items: { name?: unknown; status?: unknown; sizeBytes?: unknown }[],
  text: (key: string, values: Record<string, string>) => string,
): string {
  const images = (Array.isArray(items) ? items : []).filter((item) => isModelImageName(item?.name));
  const large = images.filter((item) => Number(item?.sizeBytes) > MODEL_IMAGE_MAX_BYTES).map((item) => String(item?.name || ""));
  if (large.length) return text("chat_composer_images_too_large", { names: droppedNames(large), limit: formatLimit(MODEL_IMAGE_MAX_BYTES) });
  if (images.length > MODEL_IMAGE_MAX_COUNT) {
    return text("chat_composer_images_too_many", { count: String(images.length), max: String(MODEL_IMAGE_MAX_COUNT), extra: String(images.length - MODEL_IMAGE_MAX_COUNT) });
  }
  return "";
}
