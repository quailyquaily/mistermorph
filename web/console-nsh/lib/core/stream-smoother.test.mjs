import assert from "node:assert/strict";
import test from "node:test";
import { nextStreamPrefix, STREAM_TICK_MS } from "./stream-smoother.js";

test("nextStreamPrefix reveals an immediate leading slice and drains smoothly to completion", () => {
  assert.equal(STREAM_TICK_MS, 22);
  const target = "Hello, world! Streaming feels smooth and responsive.";
  let shown = "";
  const steps = [];
  shown = nextStreamPrefix(shown, target, { first: true });
  steps.push(shown);
  assert.ok(shown.length >= 2 && shown.length < target.length);

  let guard = 0;
  while (shown !== target && guard < 40) {
    const next = nextStreamPrefix(shown, target);
    assert.ok(next.length > shown.length);
    assert.ok(target.startsWith(next));
    shown = next;
    steps.push(shown);
    guard += 1;
  }
  assert.equal(shown, target);
  assert.ok(steps.length >= 5, `expected multi-frame progression, got ${steps.length}`);
});

test("nextStreamPrefix preserves Unicode surrogate pairs and fenced code headers", () => {
  const emojiTarget = "Hi 🚀✨🎉🌟🔥 friend!";
  let shown = "";
  while (shown !== emojiTarget) {
    shown = nextStreamPrefix(shown, emojiTarget);
    // No lone UTF-16 surrogates in any intermediate slice.
    assert.equal(shown.isWellFormed(), true, `ill-formed UTF-16 slice: ${JSON.stringify(shown)}`);
  }

  const codeTarget = "Here:\n```typescript\nconst x = 1;\n```";
  let cur = "Here:\n";
  const afterFence = nextStreamPrefix(cur, codeTarget);
  assert.ok(
    afterFence.startsWith("Here:\n```typescript\n"),
    `expected opening fence header to stay whole, got ${JSON.stringify(afterFence)}`,
  );
});

test("nextStreamPrefix drains finishing tail in ~5-7 ticks and snaps on non-prefix replacement", () => {
  const target = "A fast 120-character response from the model that completed quickly and should still glide smoothly onto screen without popping.";
  let shown = nextStreamPrefix("", target, { first: true, finishing: true });
  let ticks = 1;
  while (shown !== target && ticks < 20) {
    shown = nextStreamPrefix(shown, target, { finishing: true });
    ticks += 1;
  }
  assert.equal(shown, target);
  assert.ok(ticks >= 3 && ticks <= 8, `expected fast 3..8 tick tail drain, got ${ticks}`);

  assert.equal(nextStreamPrefix("Old draft", "Completely replaced"), "Completely replaced");
});
