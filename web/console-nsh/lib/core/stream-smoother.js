// Adaptive stream pacer for live assistant replies.
//
// Upstream LLM streams and WebSocket snapshots arrive in uneven bursts (for example, 15-150
// characters every 40-150 ms). Rendering an entire burst in one commit makes multi-word blocks and
// wrapped lines jump at 8-10 Hz. `nextStreamPrefix` advances the displayed prefix in small,
// Unicode-safe, Markdown-aware slices at ~45 Hz (`STREAM_TICK_MS = 22` via `setTimeout`, never
// `requestAnimationFrame`, which is 0 Hz inside nsh's hidden `<iframe>` in Gecko/Firefox).
//
// Velocity scales proportionally with the remaining backlog (~95 ms horizon while running, ~110 ms
// fast drain after `done: true`), so slow streams flow character-by-character while fast code
// generation never falls behind.

export const STREAM_TICK_MS = 22;

const MARKER_CHARS = "`*_~";
const FENCE_LINE_RE = /^ {0,3}(`{3,}|~{3,})[^\n]*$/;

/**
 * Computes the next prefix of `target` to display after `shown`.
 *
 * @param {string} shown - Prefix currently rendered on screen.
 * @param {string} target - Latest full text snapshot received from the stream.
 * @param {{ first?: boolean; finishing?: boolean }} [options]
 * @returns {string}
 */
export function nextStreamPrefix(shown, target, options = {}) {
  const current = String(shown ?? "");
  const full = String(target ?? "");
  if (!full || current === full) return full;
  // Non-prefix rewrites or retractions snap immediately.
  if (!full.startsWith(current)) return full;

  const rest = full.slice(current.length);
  const cps = Array.from(rest);
  const total = cps.length;
  if (total === 0) return full;

  let step;
  if (options.finishing) {
    // Fast ~110 ms tail glide after `done: true` so short/fast replies don't pop in one frame.
    step = Math.max(6, Math.ceil(total * 0.42));
  } else if (options.first) {
    // Zero-latency first slice when leaving the awaiting cursor.
    step = Math.min(total, Math.max(2, Math.ceil(total * 0.25)));
  } else {
    // ~95 ms proportional catch-up horizon (~4.3 ticks at 22 ms).
    step = Math.max(1, Math.ceil(total * 0.24));
  }

  if (step >= total) return full;

  let end = cps.slice(0, step).join("").length;

  // Never leave a dangling backslash escape at the end of a partial slice.
  if (rest[end - 1] === "\\" && end < rest.length) {
    const nextCp = Array.from(rest.slice(end))[0] || "";
    end += nextCp.length;
  }

  // Keep contiguous runs of Markdown delimiter characters (`**`, ```` ``` ````, `~~`) intact.
  while (end < rest.length && MARKER_CHARS.includes(rest[end - 1]) && rest[end] === rest[end - 1]) {
    end += 1;
  }

  // If the slice lands on an opening fenced-code header line (e.g. ```typescript), include the
  // rest of that short header through its newline so the code block mounts cleanly in one step.
  const candidate = current + rest.slice(0, end);
  const lineStart = candidate.lastIndexOf("\n") + 1;
  const currentLine = candidate.slice(lineStart);
  if (FENCE_LINE_RE.test(currentLine)) {
    const nlOffset = rest.indexOf("\n", end);
    if (nlOffset >= 0 && nlOffset - end <= 24) {
      end = nlOffset + 1;
    } else if (nlOffset < 0 && rest.length - end <= 24) {
      end = rest.length;
    }
  }

  return current + rest.slice(0, end);
}
