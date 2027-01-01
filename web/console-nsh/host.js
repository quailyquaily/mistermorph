// The web implementation of the `morph.*` host contract (see lib/platform.ts). It runs in the
// page itself, around the frame the app draws in, so the browser-only parts live here: the
// address bar, localStorage, file inputs, downloads, system notifications and the tab's icon.
const KV_PREFIXES = ["mistermorph", "quail-language"];

function keep(key) {
  return KV_PREFIXES.some((prefix) => key.startsWith(prefix));
}

function readStore(storage) {
  const values = {};
  try {
    for (let i = 0; i < storage.length; i += 1) {
      const key = storage.key(i);
      if (key && keep(key)) values[key] = storage.getItem(key);
    }
  } catch {
    // Storage can be disabled; the app then starts empty.
  }
  return values;
}

// The page's own colours under the app, per theme (lib/core/themes.js `themePageColors`; a test
// keeps them the same): what the page's markup gives it before the app draws (scripts/build-web.sh
// writes the same values), so a switch leaves the page as a reload would.
export const PAGE_COLORS = {
  aojashin: { background: "#eaf0f6", color: "#17182b" },
  spqr: { background: "#f4ecf2", color: "#221a20" },
  zumen: { background: "#f7f8f9", color: "#15171c" },
  midnight: { background: "#121822", color: "#e6e9ef" },
  bunko: { background: "#05060b", color: "#f2f7ff" },
};

// Gives the page (html and body, under the app) the colours of `theme`, in one style of its own
// placed last in the head, over the ones the markup set.
export function setPageColors(theme, doc = document) {
  const colors = PAGE_COLORS[theme];
  if (!colors) return;
  let style = doc.querySelector("style[data-morph-page-colors]");
  if (!style) {
    style = doc.createElement("style");
    style.setAttribute("data-morph-page-colors", "");
  }
  style.textContent = `html, body { background: ${colors.background}; color: ${colors.color}; }`;
  // Appended also when it is there already: it stays the last word.
  doc.head.appendChild(style);
}

// The page's `theme-color`: the colour browsers draw their own chrome in around the page. The
// page's markup sets it for the theme the console opens in; this follows a switch after that.
export function setThemeColor(color, doc = document) {
  const value = String(color || "").trim();
  if (!/^#[0-9a-f]{3,8}$/i.test(value)) return;
  let meta = doc.querySelector('meta[name="theme-color"]');
  if (!meta) {
    meta = doc.createElement("meta");
    meta.setAttribute("name", "theme-color");
    doc.head.appendChild(meta);
  }
  meta.setAttribute("content", value);
}

// The console's mount point on this origin, which the Go server writes into the page.
function basePath() {
  const meta = document.querySelector('meta[name="mistermorph-base-path"]');
  let value = (meta && meta.getAttribute("content")) || "";
  if (!value || value.includes("__MISTERMORPH_BASE_PATH__")) return "/";
  if (!value.startsWith("/")) value = `/${value}`;
  value = value.replace(/\/+/g, "/").replace(/\/+$/, "");
  return value || "/";
}

// Where the app opened, below the base path.
function appLocation() {
  const base = basePath();
  let path = location.pathname;
  if (base !== "/" && (path === base || path.startsWith(`${base}/`))) path = path.slice(base.length) || "/";
  return `${path}${location.search}${location.hash}`;
}

function pageURL(url) {
  const base = basePath();
  return base === "/" ? url : `${base}${url.startsWith("/") ? url : `/${url}`}`;
}

// Files stay here: a File cannot cross the host's JSON channel. An image's preview URL is made
// here and revoked here when the app releases the file (it never revokes it itself).
const files = new Map();
let nextFileID = 1;

// Images the app shows before they are sent (an SVG never shows as an image).
const PREVIEW_TYPES = /^image\/(png|jpe?g|gif|webp|avif|bmp|x-icon|vnd\.microsoft\.icon)$/i;

// The browser's file input. The app asks for its Gallery choice with `accept: "image/*"` (a phone's
// browser offers its photos) and for File with no `accept` (any file: the system's file chooser);
// `source` is the app's name for that choice and changes nothing here. A cancelled input gives [].
/** @typedef {{ createObjectURL(blob: Blob): string; revokeObjectURL(url: string): void }} ObjectURLs */
/** @param {{ accept?: string; multiple?: boolean; source?: string }} [options] @param {{ document: any; URL: ObjectURLs }} [env] */
export function pickFiles({ accept = "", multiple = false } = {}, env = { document, URL }) {
  return new Promise((resolve) => {
    const input = env.document.createElement("input");
    input.type = "file";
    input.accept = accept;
    input.multiple = multiple;
    input.style.display = "none";
    env.document.body.append(input);
    let done = false;
    const finish = (list) => {
      if (done) return;
      done = true;
      input.remove();
      resolve(
        list.map((file) => {
          const id = String(nextFileID++);
          const preview = PREVIEW_TYPES.test(file.type || "") ? env.URL.createObjectURL(file) : "";
          files.set(id, { file, preview });
          return { id, name: file.name, size: file.size, type: file.type, preview };
        }),
      );
    };
    input.addEventListener("change", () => finish([...(input.files || [])]), { once: true });
    input.addEventListener("cancel", () => finish([]), { once: true });
    input.click();
  });
}

// The app is done with a picked file: its bytes go, and its preview URL with them.
/** @param {string} id @param {ObjectURLs} [urls] */
export function releasePickedFile(id, urls = URL) {
  const entry = files.get(id);
  if (entry && entry.preview) urls.revokeObjectURL(entry.preview);
  files.delete(id);
}

// Crops, scales and re-encodes a picked image (a profile image must be image/webp).
async function encodeImage(file, image) {
  const bitmap = await createImageBitmap(file);
  const canvas = document.createElement("canvas");
  canvas.width = image.width;
  canvas.height = image.height;
  const context = canvas.getContext("2d");
  context.imageSmoothingQuality = "high";
  const { sx, sy, sw, sh } = image.crop;
  context.drawImage(bitmap, sx, sy, sw, sh, 0, 0, image.width, image.height);
  bitmap.close();
  const blob = await new Promise((resolve) => canvas.toBlob(resolve, image.type, image.quality));
  if (!blob) throw new Error(`this browser cannot encode ${image.type}`);
  return new File([blob], file.name.replace(/\.[^.]*$/, "") + extensionOf(image.type), { type: image.type });
}

function extensionOf(type) {
  const sub = String(type || "").split("/")[1] || "bin";
  return `.${sub === "jpeg" ? "jpg" : sub}`;
}

// XMLHttpRequest, as fetch reports no upload progress.
async function uploadFile(player, { id, url, method = "POST", headers = {}, field = "", fields = {}, image = null }) {
  const entry = files.get(id);
  if (!entry) throw new Error("the file is gone");
  const body = image ? await encodeImage(entry.file, image) : entry.file;
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    request.open(method, url);
    for (const [name, value] of Object.entries(headers)) request.setRequestHeader(name, value);
    request.upload.addEventListener("progress", (event) => {
      player.hostEvent("morph.file.progress", { id, loaded: event.loaded, total: event.total });
    });
    request.addEventListener("load", () =>
      resolve({
        ok: request.status >= 200 && request.status < 300,
        status: request.status,
        statusText: request.statusText,
        body: request.responseText,
      }),
    );
    request.addEventListener("error", () => reject(new Error("upload failed")));
    request.addEventListener("abort", () => reject(new Error("upload aborted")));
    if (field) {
      const form = new FormData();
      for (const [name, value] of Object.entries(fields)) form.append(name, value);
      form.append(field, body, body.name);
      request.send(form);
    } else {
      request.send(body);
    }
  });
}

function base64Bytes(base64) {
  const raw = atob(base64);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i += 1) bytes[i] = raw.charCodeAt(i);
  return bytes;
}

// `morph.file.save`: the browser downloads the file (a link to its bytes, clicked). `env` is the
// page's, or a test's fakes.
export async function saveFile(
  { name, url, headers = {}, text, base64, type = "application/octet-stream" },
  env = { fetch: (...args) => fetch(...args), document, URL, setTimeout: (...args) => setTimeout(...args) },
) {
  let blob;
  if (typeof text === "string") blob = new Blob([text], { type });
  else if (typeof base64 === "string") blob = new Blob([base64Bytes(base64)], { type });
  else if (url) {
    const response = await env.fetch(url, { headers, cache: "no-store" });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    blob = await response.blob();
  } else {
    throw new Error("nothing to save");
  }
  const href = env.URL.createObjectURL(blob);
  const link = env.document.createElement("a");
  link.href = href;
  link.download = name || "download";
  link.style.display = "none";
  env.document.body.append(link);
  link.click();
  link.remove();
  env.setTimeout(() => env.URL.revokeObjectURL(href), 60_000);
  return "saved";
}

function notificationState() {
  if (typeof Notification === "undefined") return "unsupported";
  return Notification.permission;
}

// Voice input. nsh records no audio on the web, so the page does it: the microphone through
// MediaRecorder, kept as a file the app uploads to the agent's /voice/transcribe (the Vue
// console's useVoiceInput), and, where the browser has speech recognition, a live preview of the
// words sent as morph.voice.preview events. Calls answer with results rather than throwing, so the
// app gets the browser's error name (NotAllowedError, NotFoundError, ...) to explain.

// Formats the transcription APIs read, in order of preference.
const RECORDING_TYPES = ["audio/webm;codecs=opus", "audio/webm", "audio/ogg;codecs=opus", "audio/mp4"];
// Speech recognition errors that will not go away by restarting it.
const PREVIEW_FATAL_ERRORS = new Set(["not-allowed", "service-not-allowed", "audio-capture", "language-not-supported", "network"]);
// Speech recognition stops by itself after a pause; it restarts this many times in a row without
// hearing anything before the preview gives up.
const PREVIEW_MAX_IDLE_RESTARTS = 3;

// Why this page cannot record: "" when it can, "insecure" (browsers only open the microphone on
// HTTPS or localhost) or "unsupported".
function voiceSupport() {
  if (window.isSecureContext === false) return "insecure";
  if (typeof MediaRecorder === "undefined" || !navigator.mediaDevices?.getUserMedia) return "unsupported";
  return "";
}

function recordingType() {
  return RECORDING_TYPES.find((type) => MediaRecorder.isTypeSupported?.(type)) || "";
}

function recordingExtension(type) {
  const base = String(type || "").split(";")[0];
  if (base === "audio/mp4") return "m4a";
  if (base === "audio/ogg") return "ogg";
  return "webm";
}

// One audio context for the page: it measures the microphone for a voice conversation and plays
// the agent's spoken replies.
let audioContext = null;
function pageAudio() {
  const Context = window.AudioContext || window.webkitAudioContext;
  if (!Context) return null;
  if (!audioContext || audioContext.state === "closed") audioContext = new Context();
  // A context made outside a click starts suspended; the conversation's own start is a click.
  if (audioContext.state === "suspended") void audioContext.resume().catch(() => {});
  return audioContext;
}

// How loud the microphone is, sent as morph.voice.level about ten times a second: the largest
// sample since the last one, 0 to 1. The app hears from it when the person began and stopped
// speaking (components/chat/voiceConversation.ts).
const LEVEL_SAMPLE_MS = 50;
const LEVEL_EVERY = 2;

// The pitch of a voice in `samples` (one channel, -1 to 1, at `sampleRate`), in Hz, or 0 where no
// voiced sound is: silence, breath, a consonant, noise. The normalized square difference of the
// window against itself, moved by every lag from the highest pitch looked for to the lowest: a
// periodic sound is like itself again one period on. The first peak near the best one is the
// period (a later one is a multiple of it, an octave low), set between the lags by the parabola
// through its neighbours. (McLeod and Wyvill, "A smarter way to find pitch".)
const PITCH_MIN_HZ = 60;
const PITCH_MAX_HZ = 800;
const PITCH_QUIET = 0.01;
const PITCH_CLARITY = 0.6;

export function detectPitch(samples, sampleRate, minHz = PITCH_MIN_HZ, maxHz = PITCH_MAX_HZ) {
  const n = samples.length;
  if (!(sampleRate > 0) || n < 64) return 0;
  let energy = 0;
  for (let i = 0; i < n; i += 1) energy += samples[i] * samples[i];
  if (Math.sqrt(energy / n) < PITCH_QUIET) return 0;
  const minLag = Math.max(2, Math.floor(sampleRate / maxHz));
  const maxLag = Math.min(Math.floor(sampleRate / minHz), (n >> 1) - 1);
  if (maxLag <= minLag) return 0;
  const nsdf = new Float32Array(maxLag + 2);
  let best = 0;
  for (let lag = minLag - 1; lag <= maxLag + 1; lag += 1) {
    let both = 0;
    let squares = 0;
    for (let i = 0, end = n - lag; i < end; i += 1) {
      const a = samples[i];
      const b = samples[i + lag];
      both += a * b;
      squares += a * a + b * b;
    }
    const value = squares > 0 ? (2 * both) / squares : 0;
    nsdf[lag] = value;
    if (lag >= minLag && lag <= maxLag && value > best) best = value;
  }
  if (best < PITCH_CLARITY) return 0;
  const enough = best * 0.9;
  for (let lag = minLag; lag <= maxLag; lag += 1) {
    const value = nsdf[lag];
    if (value < enough || value < nsdf[lag - 1] || value < nsdf[lag + 1]) continue;
    const left = nsdf[lag - 1];
    const right = nsdf[lag + 1];
    const bend = left - 2 * value + right;
    const period = bend < 0 ? lag + (0.5 * (left - right)) / bend : lag;
    return period > 0 ? sampleRate / period : 0;
  }
  return 0;
}

// With `pitch`, each level comes twice as often and with the pitch of the voice in it (0: none),
// for a page that draws the line a voice sings (feature "voicePitch").
function startLevelMeter(player, stream, stillRecording, pitch = false) {
  const context = pageAudio();
  if (!context) return () => {};
  let source;
  let analyser;
  try {
    source = context.createMediaStreamSource(stream);
    analyser = context.createAnalyser();
    analyser.fftSize = 2048;
    source.connect(analyser);
  } catch {
    return () => {};
  }
  const samples = new Float32Array(analyser.fftSize);
  let peak = 0;
  let ticks = 0;
  const timer = setInterval(() => {
    analyser.getFloatTimeDomainData(samples);
    for (let i = 0; i < samples.length; i += 1) {
      const value = Math.abs(samples[i]);
      if (value > peak) peak = value;
    }
    ticks += 1;
    if (ticks < (pitch ? 1 : LEVEL_EVERY)) return;
    if (stillRecording()) {
      const level = Math.min(peak, 1);
      player.hostEvent("morph.voice.level", pitch ? { level, pitch: detectPitch(samples, context.sampleRate) } : { level });
    }
    peak = 0;
    ticks = 0;
  }, LEVEL_SAMPLE_MS);
  return () => {
    clearInterval(timer);
    try {
      source.disconnect();
    } catch {
      // Already gone with its stream.
    }
  };
}

// The speaker, for a voice conversation's replies (morph.audio.play, morph.audio.stop): one clip
// at a time, answered when it ended or was stopped.
function createAudioPlayer() {
  // The clip that plays: { source, done }.
  let current = null;
  function end(clip, answer) {
    if (current === clip) current = null;
    clip.done(answer);
  }
  return {
    async play({ data = "" } = {}) {
      const context = pageAudio();
      if (!context) return { ok: false, error: "unsupported" };
      if (current) this.stop();
      let buffer;
      try {
        const binary = atob(String(data));
        const bytes = new Uint8Array(binary.length);
        for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
        buffer = await context.decodeAudioData(bytes.buffer);
      } catch (error) {
        return { ok: false, error: String(error?.message || "the clip cannot be decoded") };
      }
      // Stopped, or another clip came, while this one was decoded.
      if (current) this.stop();
      return new Promise((resolve) => {
        const source = context.createBufferSource();
        const clip = { source, done: resolve };
        source.buffer = buffer;
        source.connect(context.destination);
        source.onended = () => end(clip, { ok: true });
        current = clip;
        try {
          source.start();
        } catch (error) {
          end(clip, { ok: false, error: String(error?.message || "failed") });
        }
      });
    },
    stop() {
      const clip = current;
      if (!clip) return;
      current = null;
      clip.source.onended = null;
      try {
        clip.source.stop();
      } catch {
        // Never started.
      }
      clip.done({ ok: false, error: "stopped" });
    },
  };
}

function createVoiceRecorder(player) {
  // The recording under way: { stream, recorder, chunks, type, recognition }.
  let current = null;
  // Set while the browser asks for the microphone, so a second start does not open another stream.
  let starting = false;

  function startPreview(rec, lang) {
    const Recognition = window.SpeechRecognition || window.webkitSpeechRecognition;
    if (!Recognition) return;
    const separator = /^(ja|zh|ko|th)\b/i.test(lang) ? "" : " ";
    let done = "";
    let session = "";
    let idleRestarts = 0;
    let failed = false;
    const recognition = new Recognition();
    recognition.continuous = true;
    recognition.interimResults = true;
    if (lang) recognition.lang = lang;
    recognition.onresult = (event) => {
      idleRestarts = 0;
      let text = "";
      for (let i = 0; i < event.results.length; i += 1) text += event.results[i]?.[0]?.transcript || "";
      session = text.trim();
      if (current === rec) player.hostEvent("morph.voice.preview", { text: [done, session].filter(Boolean).join(separator) });
    };
    recognition.onerror = (event) => {
      if (PREVIEW_FATAL_ERRORS.has(event?.error)) failed = true;
    };
    recognition.onend = () => {
      done = [done, session].filter(Boolean).join(separator);
      session = "";
      if (current !== rec || failed || idleRestarts >= PREVIEW_MAX_IDLE_RESTARTS) return;
      idleRestarts += 1;
      try {
        recognition.start();
      } catch {
        // The preview is a convenience; the recording goes on without it.
      }
    };
    rec.recognition = recognition;
    try {
      recognition.start();
    } catch {
      rec.recognition = null;
    }
  }

  function release(rec) {
    try {
      rec.recognition?.abort();
    } catch {
      // Already stopped.
    }
    rec.recognition = null;
    rec.stopMeter?.();
    rec.stopMeter = null;
    for (const track of rec.stream.getTracks()) track.stop();
  }

  return {
    support: () => voiceSupport(),
    async start({ preview = true, lang = "", level = false, pitch = false } = {}) {
      const reason = voiceSupport();
      if (reason) return { ok: false, error: reason };
      if (current || starting) return { ok: false, error: "busy" };
      starting = true;
      let stream;
      try {
        // In a voice conversation the microphone is open while the agent speaks (voiceConversation.ts).
        stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true } });
      } catch (error) {
        return { ok: false, error: error?.name || "failed", message: String(error?.message || "") };
      } finally {
        starting = false;
      }
      const type = recordingType();
      let recorder;
      try {
        recorder = new MediaRecorder(stream, type ? { mimeType: type } : undefined);
      } catch (error) {
        for (const track of stream.getTracks()) track.stop();
        return { ok: false, error: error?.name || "NotSupportedError", message: String(error?.message || "") };
      }
      const rec = { stream, recorder, chunks: [], type: recorder.mimeType || type, recognition: null, stopMeter: null };
      recorder.addEventListener("dataavailable", (event) => {
        if (event.data?.size) rec.chunks.push(event.data);
      });
      current = rec;
      recorder.start();
      if (preview) startPreview(rec, lang || navigator.language || "");
      if (level) rec.stopMeter = startLevelMeter(player, stream, () => current === rec, pitch === true);
      // It is a wish: where the browser cannot take the page's own sound out, the track says so.
      return { ok: true, echoCancelled: stream.getAudioTracks()[0]?.getSettings?.().echoCancellation !== false };
    },
    // Stops and keeps the recording as a file for morph.file.upload; null when nothing was recorded.
    stop() {
      const rec = current;
      if (!rec) return null;
      current = null;
      return new Promise((resolve) => {
        rec.recorder.addEventListener(
          "stop",
          () => {
            release(rec);
            const blob = new Blob(rec.chunks, { type: rec.type || "audio/webm" });
            if (!blob.size) {
              resolve(null);
              return;
            }
            const file = new File([blob], `voice.${recordingExtension(rec.type)}`, { type: blob.type });
            const id = String(nextFileID++);
            files.set(id, { file, preview: "" });
            resolve({ id, name: file.name, size: file.size, type: file.type, preview: "" });
          },
          { once: true },
        );
        try {
          rec.recorder.stop();
        } catch {
          release(rec);
          resolve(null);
        }
      });
    },
    cancel() {
      const rec = current;
      if (!rec) return;
      current = null;
      try {
        rec.recorder.stop();
      } catch {
        // Already stopped.
      }
      release(rec);
    },
  };
}

// The tab's icon (morph.favicon): the selected agent's profile image, drawn round on a small square, or
// the app icon the build wrote into index.html. The app runs in a same-origin frame, so the page
// loads the `blob:` URLs it makes (and the server's `data:` URLs) as they are; the drawn icon is a
// `data:` URL, so the page makes no object URLs of its own to release.
const FAVICON_SIZE = 32;

/** The link elements that give the page's icon (`rel="icon"`, not `apple-touch-icon`). */
function iconLinks(head) {
  return [...head.querySelectorAll("link")].filter((link) =>
    String(link.getAttribute("rel") || "").toLowerCase().split(/\s+/).includes("icon"),
  );
}

/** "anonymous" for an image on another origin (a canvas can only read it with CORS), else null. */
function crossOriginFor(url, pageOrigin) {
  try {
    const parsed = new URL(url, pageOrigin);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
    return parsed.origin === pageOrigin ? null : "anonymous";
  } catch {
    return null;
  }
}

function loadFaviconImage(url, crossOrigin) {
  return new Promise((resolve, reject) => {
    const image = new Image();
    if (crossOrigin) image.crossOrigin = crossOrigin;
    image.decoding = "async";
    image.onload = () => resolve(image);
    image.onerror = () => reject(new Error(`could not load ${url.slice(0, 64)}`));
    image.src = url;
  });
}

/**
 * The image cropped to its centre square, scaled to `size` and cut round: a PNG `data:` URL, or ""
 * when it leaves the canvas empty (a browser loads a damaged PNG as if it were whole).
 */
export function drawFavicon(image, size = FAVICON_SIZE, makeCanvas = () => document.createElement("canvas")) {
  const canvas = makeCanvas();
  canvas.width = size;
  canvas.height = size;
  const context = canvas.getContext("2d");
  if (!context) throw new Error("no 2d canvas");
  context.imageSmoothingEnabled = true;
  context.imageSmoothingQuality = "high";
  context.beginPath();
  context.arc(size / 2, size / 2, size / 2, 0, Math.PI * 2);
  context.closePath();
  context.clip();
  const width = Number(image.naturalWidth || image.width) || 0;
  const height = Number(image.naturalHeight || image.height) || 0;
  if (width > 0 && height > 0) {
    const side = Math.min(width, height);
    context.drawImage(image, (width - side) / 2, (height - side) / 2, side, side, 0, 0, size, size);
  } else {
    // An SVG without a size of its own: it scales to fit.
    context.drawImage(image, 0, 0, size, size);
  }
  // Both throw on a canvas the image tainted (another origin without CORS).
  const { data } = context.getImageData(0, 0, size, size);
  let drawn = false;
  for (let i = 3; i < data.length && !drawn; i += 4) drawn = data[i] > 0;
  if (!drawn) return "";
  return canvas.toDataURL("image/png");
}

/**
 * Keeps the page's icon. `show(url)` loads the profile image at `url` and puts it in place of the app
 * icon; "" puts the app icon back, as do a load in progress and an image that fails. Only the
 * latest call counts: an older load that ends later changes nothing. The app icon's own link
 * elements are kept and put back as they were.
 */
export function createFavicon({
  document: doc = globalThis.document,
  pageOrigin = globalThis.location?.origin || "",
  loadImage = loadFaviconImage,
  draw = (image) => drawFavicon(image),
} = {}) {
  let originals = null;
  let placeholder = null;
  let profileImageLink = null;
  let seq = 0;

  function capture() {
    if (originals) return;
    originals = iconLinks(doc.head);
    // Marks where the app icon's links were, to put them back in the same place.
    placeholder = doc.createComment("morph.favicon");
    if (originals[0]) originals[0].before(placeholder);
    else doc.head.append(placeholder);
  }

  function restore() {
    if (!profileImageLink) return;
    for (const link of originals) placeholder.before(link);
    profileImageLink.remove();
    profileImageLink = null;
  }

  function put(href) {
    if (!profileImageLink) {
      profileImageLink = doc.createElement("link");
      profileImageLink.setAttribute("rel", "icon");
      profileImageLink.setAttribute("data-morph-favicon", "");
      placeholder.before(profileImageLink);
      for (const link of originals) link.remove();
    }
    // A link of its own every time: browsers notice a new element more reliably than a new href.
    const next = profileImageLink.cloneNode(false);
    const drawn = href.startsWith("data:image/png");
    if (drawn) {
      next.setAttribute("type", "image/png");
      next.setAttribute("sizes", `${FAVICON_SIZE}x${FAVICON_SIZE}`);
    } else {
      next.removeAttribute("type");
      next.removeAttribute("sizes");
    }
    next.setAttribute("href", href);
    profileImageLink.replaceWith(next);
    profileImageLink = next;
  }

  async function iconFor(url) {
    const crossOrigin = crossOriginFor(url, pageOrigin);
    let image;
    try {
      image = await loadImage(url, crossOrigin);
    } catch (error) {
      if (!crossOrigin) throw error;
      // Another origin without CORS: the browser can still show it, unround.
      await loadImage(url, null);
      return url;
    }
    let icon;
    try {
      icon = draw(image);
    } catch {
      // The image loads but cannot be drawn here: the browser shows it as it is.
      return url;
    }
    if (!icon) throw new Error(`${url.slice(0, 64)} draws nothing`);
    return icon;
  }

  return {
    /** What the tab shows now: "app" or the profile image link's href. */
    current: () => (profileImageLink ? String(profileImageLink.getAttribute("href") || "") : "app"),
    async show(url) {
      capture();
      const id = (seq += 1);
      const source = String(url || "").trim();
      // The app icon while the profile image loads, never the previous agent's.
      restore();
      if (!source) return "app";
      try {
        const href = await iconFor(source);
        if (id !== seq) return "stale";
        put(href);
        return "profile_image";
      } catch (error) {
        if (id !== seq) return "stale";
        restore();
        console.warn("favicon:", error?.message || error);
        return "app";
      }
    },
  };
}

/**
 * What the browser says about the machine, for the Updates card's download (lib/downloadTarget.ts
 * reads it): the user agent, `navigator.platform`, and where the browser has client hints, its
 * platform and processor. Nothing is guessed here.
 */
export async function clientPlatform(nav = globalThis.navigator) {
  const hints = nav?.userAgentData;
  const info = {
    userAgent: String(nav?.userAgent || ""),
    platform: String(nav?.platform || ""),
    uaPlatform: String(hints?.platform || ""),
    maxTouchPoints: Number(nav?.maxTouchPoints || 0),
    architecture: "",
    bitness: "",
  };
  if (typeof hints?.getHighEntropyValues === "function") {
    try {
      const values = await hints.getHighEntropyValues(["architecture", "bitness"]);
      info.architecture = String(values?.architecture || "");
      info.bitness = String(values?.bitness || "");
    } catch {
      // The browser keeps them to itself: the architecture stays unknown.
    }
  }
  return info;
}

/** What marks a paste among its `file:` URLs (lib/platform.ts `PASTE_MARK`). */
const PASTE_MARK = "file:#morph-paste-";

/** What a platform calls an image without a name of its own (imagePaste.ts). */
const UNNAMED = /^((image|clipboard|blob)(\.(png|jpe?g|webp|gif|bmp|tiff?|heic|heif|avif|svg))?)?$/i;

/** The message field whose pasted files are attached (ChatComposer's row). */
const TAKES_FILES = '[data-testid="chat-composer-takes-files"]';

/** The path a line of text is, on any system, with `/`s; "" for anything else (filePaste.ts `writtenPath`). */
function writtenPath(line) {
  const quoted = /^(["'])(.*)\1$/.exec(line);
  let path = quoted ? quoted[2] : line;
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f]/.test(path)) return "";
  if (/^file:/i.test(path)) {
    if (!/^file:(\/\/(localhost)?)?\/[^/]/i.test(path) || /[\s?#\\]/.test(path)) return "";
    try {
      path = decodeURIComponent(path.replace(/^file:(\/\/(localhost)?)?/i, ""));
    } catch {
      return "";
    }
    if (/^\/[a-z]:\//i.test(path)) path = path.slice(1);
  }
  if (/^[a-z]:[\\/][^\\/]/i.test(path)) path = path.replace(/\\/g, "/");
  else if (!/^\/[^/]/.test(path)) return "";
  return path.normalize("NFC");
}

/**
 * Whether the text pasted beside `files` only names them: each line the path of another one of them,
 * or every one's bare name (filePaste.ts `textNamesPasted`, the app's; tests hold them to the same
 * answers). `uriList` is the paste's `text/uri-list`.
 */
export function textNamesFiles(text, files, uriList = "") {
  const lines = String(text ?? "").split(/\r?\n/).filter((line) => line.trim() !== "");
  if (lines.length === 0 || files.length === 0) return false;
  const uris = String(uriList ?? "").split(/\r?\n/).filter((uri) => /^file:/i.test(uri));
  const baseName = (path) => path.slice(path.lastIndexOf("/") + 1);
  const takes = (list, item) => {
    const at = list.indexOf(item);
    if (at >= 0) list.splice(at, 1);
    return at >= 0;
  };
  const names = () => files.map((file) => String(file.name || "").normalize("NFC")).filter((name) => name !== "");
  const paths = uris.map(writtenPath).filter((path) => path !== "");
  if (lines.every((line) => writtenPath(line) !== "")) {
    const left = names();
    const uriPaths = [...paths];
    return lines.map(writtenPath).every((path) => takes(uriPaths, path) || takes(left, baseName(path)));
  }
  const left = [...names(), ...paths.map(baseName)];
  return lines.length === Math.max(files.length, uris.length) && lines.every((line) => !UNNAMED.test(line.trim()) && takes(left, line.normalize("NFC")));
}

/**
 * Tells the app of a paste with files as the user makes it (`morph.paste.start`, an id). The app's
 * runtime reads the files' bytes before it hands the paste over (`onPaste`), and by then the app may
 * show another draft, or have had a later paste. The id goes with the paste, as the first of its
 * `file:` URLs: the runtime takes what `clipboardData` gives, which is the event's own but for that
 * list and the reads of its files, known here to their end (`morph.paste.end`: the paste was handed
 * over, or never will be). Nothing of the clipboard is told or kept here. The browser's own insertion
 * of the text is as it was, but in the composer that attaches the files, where text that only names
 * them (`textNamesFiles`) is not inserted too: this is the one moment that can be prevented.
 */
export function watchPastes(player, target = window) {
  let seq = 0;
  const onPaste = (event) => {
    const data = event.clipboardData;
    const files = [...(data?.files ?? [])];
    if (files.length === 0) return;
    if (event.target?.closest?.(TAKES_FILES) && textNamesFiles(data.getData("text/plain"), files, data.getData("text/uri-list"))) event.preventDefault();
    const id = String((seq += 1));
    const reads = [];
    for (const file of files) {
      const read = file.arrayBuffer;
      Object.defineProperty(file, "arrayBuffer", {
        configurable: true,
        value: () => {
          const bytes = read.call(file);
          // To its end alone: the bytes are not held.
          reads.push(bytes.then(() => undefined, () => undefined));
          return bytes;
        },
      });
    }
    const marked = new Proxy(data, {
      get(from, key) {
        if (key === "files") return files;
        if (key === "getData") {
          return (type) => {
            const held = from.getData(type);
            return String(type).toLowerCase() === "text/uri-list" ? `${PASTE_MARK}${id}\r\n${held}` : held;
          };
        }
        const value = Reflect.get(from, key, from);
        return typeof value === "function" ? value.bind(from) : value;
      },
    });
    Object.defineProperty(event, "clipboardData", { configurable: true, value: marked });
    player.hostEvent("morph.paste.start", { id });
    // After the event: what listens has begun its reads (none: nothing takes this paste's files). The
    // runtime hands the paste over as they end, before the next task.
    setTimeout(async () => {
      await Promise.all(reads);
      setTimeout(() => player.hostEvent("morph.paste.end", { id }));
    });
  };
  // Before the field's own listener.
  target.addEventListener("paste", onPaste, true);
  return () => target.removeEventListener("paste", onPaste, true);
}

/**
 * Tells the app of a key press that is already someone else's, before nsh matches the app's
 * shortcuts to it (the window's own listener, after this one): one whose default was prevented (a
 * browser extension, another script), or one the input method took (`keyCode` 229: Safari reports
 * the Escape that ends a composition so, after the composition's end). nsh passes over a press that
 * says it composes, and never sees one that stopped going up; these two it would match. Which key
 * it was is not told, and nothing is listened to otherwise (lib/platform.ts `onKeyTaken`).
 */
export function watchTakenKeys(player, target = document) {
  const onKeyDown = (event) => {
    if (event.defaultPrevented || event.keyCode === 229) player.hostEvent("morph.key.taken", {});
  };
  target.addEventListener("keydown", onKeyDown);
  return () => target.removeEventListener("keydown", onKeyDown);
}

/** The buttons whose tap leaves the focus where it is: a message being typed keeps its field and keyboard. */
const QUIET_TAPS = '[data-testid="chat-jump-latest"]';

/**
 * A tap on one of them goes no further than its press. The browser follows a tap with a mouse press
 * and a click of its own, and the button may be gone by then (it hides as it is pressed): they would
 * land on what is under it, and take the focus, and a phone's keyboard, from the message field.
 */
export function watchQuietTaps(target = document) {
  let quiet = false;
  const onPointerDown = (event) => {
    quiet = event.pointerType === "touch" && Boolean(event.target?.closest?.(QUIET_TAPS));
  };
  const onMouse = (event) => {
    if (quiet) event.preventDefault();
    if (event.type === "click") quiet = false;
  };
  target.addEventListener("pointerdown", onPointerDown, true);
  target.addEventListener("mousedown", onMouse, true);
  target.addEventListener("click", onMouse, true);
  return () => {
    target.removeEventListener("pointerdown", onPointerDown, true);
    target.removeEventListener("mousedown", onMouse, true);
    target.removeEventListener("click", onMouse, true);
  };
}

function historyDepth(entries = history) {
  const depth = entries.state && typeof entries.state === "object" ? entries.state.morphDepth : 0;
  return typeof depth === "number" && Number.isInteger(depth) && depth > 0 ? depth : 0;
}

/**
 * Writes the app's address to the tab's history, as a new entry or over the current one. nsh's
 * player notes its own place in the entries' state (`nsh`, how many dialogs deep; `nshSession`;
 * `nshIndex`) and goes by it when the user goes back from an open dialog's entry: an entry without
 * it looks like an address the user typed, where the dialogs stay open. So a rewritten entry keeps
 * its state, and a new one takes over the place of the one it follows, with no dialog over it.
 *
 * Each pushed entry also bumps `morphDepth` (kept across replaces and browser reloads) so
 * `stepHistoryBack` only steps when the Console wrote the entry before this one (`morphDepth > 0`).
 */
export function writeHistoryEntry(op, target, entries = history) {
  const kept = entries.state && typeof entries.state === "object" ? entries.state : {};
  if (op === "replace") {
    entries.replaceState({ ...kept }, "", target);
  } else {
    const next = "nsh" in kept ? { ...kept, nsh: 0 } : { ...kept };
    entries.pushState({ ...next, morphDepth: historyDepth(entries) + 1 }, "", target);
  }
}

/**
 * Steps the tab's history back only when the Console pushed the current entry (`morphDepth > 0`),
 * so a directly opened page never leaves the Console for an earlier entry in the tab.
 */
export function stepHistoryBack(entries = history) {
  if (historyDepth(entries) <= 0) return false;
  entries.back();
  return true;
}

/**
 * The JS VM the Console runs in, for Settings › Status (`morph.vm`, `VmStats` in lib/platform.ts): the
 * heap of the page, which the app's own realm shares, against the browser's limit for it, read from
 * `performance.memory`. Only Chromium browsers have it, and they may round the figures or renew them
 * late (the card's hint says so). A browser counts no live objects and
 * no nodes, and sets a call no budget the page can read: those are null (unknown), never 0. null
 * where the browser tells nothing: then the host has no `vmStats` feature and the app shows no card.
 */
export function browserVm(memory = globalThis.performance?.memory) {
  const whole = (value) => typeof value === "number" && Number.isInteger(value) && value >= 0;
  if (!memory || !whole(memory.usedJSHeapSize) || !whole(memory.jsHeapSizeLimit) || memory.jsHeapSizeLimit === 0) return null;
  return {
    limits: { memoryBytes: memory.jsHeapSizeLimit, callBudgetMs: null, maxNodes: null },
    usage: { jsHeapBytes: memory.usedJSHeapSize, jsObjects: null, nodes: null, nodeIds: null },
  };
}

const USER_ACTIVITY_THROTTLE_MS = 5000;

/**
 * Forwards explicit browser interactions (clicks/taps, key presses including inside native inputs,
 * and wheel scrolling) to the Console as throttled `morph.activity` events so active sessions renew.
 * Passive cursor movement (`mousemove`) and hidden tabs are ignored.
 */
function watchUserActivity(player) {
  let lastSent = 0;
  const onActivity = () => {
    if (document.visibilityState !== "visible") return;
    const now = Date.now();
    if (now - lastSent < USER_ACTIVITY_THROTTLE_MS) return;
    lastSent = now;
    player.hostEvent("morph.activity", {});
  };
  for (const type of ["pointerdown", "keydown", "wheel"]) {
    addEventListener(type, onActivity, { capture: true, passive: true });
  }
}

// Runs inside an opaque-origin iframe. Only the packaged runtime is linked here.
// The plugin module travels as data over a private port, never in the document.
function bootCanvasFrame() {
  window.addEventListener("message", async function start(event) {
    if (event.source !== parent || !event.ports.length) return;
    window.removeEventListener("message", start);
    const { modules, wasm, source } = event.data;
    const port = event.ports[0];
    const urls = new Map();
    function link(file) {
      if (urls.has(file)) return urls.get(file);
      const code = modules[file].replace(/\.\/(?:browser(?:\.[\da-f]+)?\/)?([\w.-]+\.js)\b/g,
        (path, name) => Object.hasOwn(modules, name) ? link(name) : path);
      const url = URL.createObjectURL(new Blob([code], { type: "text/javascript" }));
      urls.set(file, url);
      return url;
    }
    const { createPlayer } = await import(link("player"));
    const child = await createPlayer(document.querySelector("main"), {
      wasm: Promise.resolve(new Response(wasm, { headers: { "Content-Type": "application/wasm" } })),
      baseURL: "https://canvas.invalid/",
      host: {
        call(name, data) {
          if (name === "canvas.message" && typeof data === "string") port.postMessage(data);
        },
      },
    });
    await child.runSource(source, { capabilities: JSON.stringify({ host: ["canvas.message"] }) });
    port.onmessage = ({ data }) => child.hostEvent("canvas.message", data);
  });
}

function registerCanvas(player) {
  if (!player.registerComponent) return false;
  // The dev server serves the same player and its dependencies without hashes
  // and does not run build-web.sh to add the packaged asset list.
  const manifest = document.querySelector('meta[name="canvas-runtime"]')?.content;
  const dev = new URL(import.meta.url).pathname.endsWith("/nsh-host.js");
  if (!manifest && !dev) return false;
  const assets = manifest ? manifest.split(",") : [
    "nsh.js", "nsh.wasm", "browser/runtime.js", "browser/page.js",
    "browser/web-bridge.js", "browser/bootstrap.js", "browser/realm.js", "browser/loader.js",
  ];
  let runtime;
  async function loadRuntime() {
    const modules = {};
    let wasm;
    await Promise.all(assets.map(async path => {
      const response = await fetch(new URL(path, import.meta.url));
      if (!response.ok) throw new Error("Canvas runtime unavailable");
      if (path.endsWith(".wasm")) wasm = await response.arrayBuffer();
      else modules[path.includes("/") ? path.split("/").pop() : "player"] = await response.text();
    }));
    return { modules, wasm };
  }
  player.registerComponent("morph/Canvas", ctx => {
    const element = document.createElement("iframe");
    element.setAttribute("sandbox", "allow-scripts");
    element.referrerPolicy = "no-referrer";
    element.style.border = "0";
    let port;
    return {
      element,
      setProp(name, source) {
        if (name !== "source") return;
        port?.close();
        port = null;
        element.onload = null;
        if (!source) {
          element.srcdoc = "";
          return;
        }
        element.onload = async () => {
          element.onload = null;
          const channel = new MessageChannel();
          port = channel.port1;
          port.onmessage = ({ data }) => {
            if (port === channel.port1 && typeof data === "string" && data.length <= 65536) ctx.emit("message", data);
          };
          try {
            const files = await (runtime ??= loadRuntime().catch(error => {
              runtime = null;
              throw error;
            }));
            if (port !== channel.port1) return;
            element.onload = () => channel.port1.close();
            element.contentWindow.postMessage({ ...files, source }, "*", [channel.port2]);
          } catch (error) {
            channel.port1.close();
            console.warn("Canvas runtime failed to start", error);
          }
        };
        element.srcdoc = `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline' blob: 'wasm-unsafe-eval'; style-src 'unsafe-inline'; img-src data: blob:; connect-src blob:; base-uri 'none'; form-action 'none'"><body style="margin:0"><main style="width:100vw;height:100vh"></main><script>(${bootCanvasFrame.toString()})()</script>`;
      },
      command(name, data) {
        if (name === "message") port?.postMessage(data);
      },
      destroy() {
        element.onload = null;
        port?.close();
        port = null;
      },
    };
  });
  return true;
}

export function createHost(player) {
  const canvas = registerCanvas(player);
  const notifications = new Map();
  const voice = createVoiceRecorder(player);
  const speaker = createAudioPlayer();
  const favicon = createFavicon();
  const sendVisibility = () =>
    player.hostEvent("morph.visibility", { visible: document.visibilityState === "visible", focused: document.hasFocus() });

  addEventListener("popstate", () => player.hostEvent("morph.pop", { location: appLocation() }));
  addEventListener("storage", (event) => {
    if (event.storageArea === localStorage && event.key && keep(event.key)) {
      player.hostEvent("morph.kv", { key: event.key, value: event.newValue });
    }
  });
  document.addEventListener("visibilitychange", sendVisibility);
  addEventListener("focus", sendVisibility);
  addEventListener("blur", sendVisibility);
  watchPastes(player);
  watchTakenKeys(player);
  watchQuietTaps();
  watchUserActivity(player);

  const functions = new Map([
    [
      "morph.boot",
      () => ({
        runtime: "web",
        origin: location.origin,
        basePath: basePath(),
        location: appLocation(),
        kv: readStore(localStorage),
        session: readStore(sessionStorage),
        languages: [...(navigator.languages || [navigator.language || "en"])],
        desktopVersion: "",
        secureContext: window.isSecureContext,
        features: [...(canvas ? ["nativeCanvas"] : []), "pickFile", "saveFile", "voiceRecord", "voicePreview", ...(window.AudioContext || window.webkitAudioContext ? ["voiceLevel", "voicePitch", "audioPlay"] : []), ...(typeof Notification === "undefined" ? [] : ["notifications"]), ...(browserVm() ? ["vmStats"] : [])],
      }),
    ],
    [
      "morph.kv.set",
      ({ area, key, value }) => {
        const storage = area === "session" ? sessionStorage : localStorage;
        try {
          if (value === null || value === undefined) storage.removeItem(key);
          else storage.setItem(key, value);
        } catch {
          // The value stays in the app's memory for this load.
        }
      },
    ],
    [
      "morph.history",
      ({ op, url }) => {
        const target = pageURL(url);
        if (target === `${location.pathname}${location.search}${location.hash}`) return;
        writeHistoryEntry(op, target);
      },
    ],
    // The tab's own step back: the app hears where it came to as of the browser's button (morph.pop).
    // Only steps when the Console wrote the entry before this one (morphDepth > 0).
    ["morph.history.back", () => stepHistoryBack()],
    ["morph.title", ({ title }) => void (document.title = title)],
    // A pane on its way out keeps no focus (lib/platform.ts `dropHiddenFocus`).
    [
      "morph.dropHiddenFocus",
      () => {
        const active = document.activeElement;
        if (active?.closest?.('[aria-hidden="true"]')) active.blur();
      },
    ],
    // The browser's own chrome around the page follows the theme shown (lib/platform.ts).
    ["morph.themeColor", ({ color, theme }) => {
      setThemeColor(color);
      setPageColors(theme);
    }],
    ["morph.favicon", ({ url }) => favicon.show(url)],
    ["morph.language", ({ language }) => void (document.documentElement.lang = language)],
    ["morph.notify.state", () => notificationState()],
    [
      "morph.notify.request",
      async () => {
        if (typeof Notification === "undefined") return "unsupported";
        return await Notification.requestPermission();
      },
    ],
    [
      "morph.notify.show",
      ({ id, title, body, tag }) => {
        if (notificationState() !== "granted") return false;
        const notification = new Notification(title, { body, tag: tag || id });
        notifications.set(id, notification);
        notification.addEventListener("click", () => {
          focus();
          player.hostEvent("morph.notify.press", { id });
          notification.close();
        });
        notification.addEventListener("close", () => notifications.delete(id));
        return true;
      },
    ],
    ["morph.client.platform", () => clientPlatform()],
    // The page's heap is read when asked: there is no sampling to start or to stop.
    ["morph.vm.watch", () => null],
    ["morph.vm", () => browserVm()],
    ["morph.file.pick", (args) => pickFiles(args)],
    ["morph.file.upload", (args) => uploadFile(player, args)],
    ["morph.file.release", ({ id }) => releasePickedFile(id)],
    ["morph.file.save", (args) => saveFile(args)],
    ["morph.voice.support", () => voice.support()],
    ["morph.voice.start", (args) => voice.start(args)],
    ["morph.voice.stop", () => voice.stop()],
    ["morph.voice.cancel", () => voice.cancel()],
    ["morph.audio.play", (args) => speaker.play(args)],
    ["morph.audio.stop", () => speaker.stop()],
  ]);

  queueMicrotask(sendVisibility);

  return {
    call(name, args) {
      const handler = functions.get(name);
      if (!handler) throw new Error(`no host function ${name}`);
      return handler(args || {});
    },
  };
}
