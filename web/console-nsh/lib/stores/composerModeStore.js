import { localStore } from "../platform";
import { reactiveRecord } from "./reactive-record.js";

// Under the "mistermorph" prefix: the web host reads back only the keys it knows the prefix of (host.js).
const COMPOSER_MODE_STORAGE_KEY = "mistermorph.composerMode";

/** "text" (the message field, the default) or "voice" (an empty composer shows the speak bar). */
function normalizeComposerMode(raw) {
  return String(raw || "").trim().toLowerCase() === "voice" ? "voice" : "text";
}

/**
 * How the empty composer starts, kept on this device: Text or Voice. Voice needs an agent that
 * transcribes and a device that records; where either is missing the composer is the text one,
 * whatever is chosen here, and the choice stays as it is (pages/chat/chatController.ts).
 */
const composerModeState = reactiveRecord(
  { mode: "text" },
  {
    setMode(mode) {
      this.mode = normalizeComposerMode(mode);
      localStore.setItem(COMPOSER_MODE_STORAGE_KEY, this.mode);
    },
    hydrateMode() {
      this.mode = normalizeComposerMode(localStore.getItem(COMPOSER_MODE_STORAGE_KEY));
    },
  },
);

export { composerModeState, normalizeComposerMode, COMPOSER_MODE_STORAGE_KEY };
