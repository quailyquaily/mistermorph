import { localStore } from "../platform";
import { reactiveRecord } from "./reactive-record.js";

// Under the "mistermorph" prefix: the web host reads back only the keys it knows the prefix of (host.js).
const CHAT_MODE_STORAGE_KEY = "mistermorph.chatMode";

/** "topics" (the list of topics, the default) or "solo" (one conversation that starts work threads). */
function normalizeChatMode(raw) {
  return String(raw || "").trim().toLowerCase() === "solo" ? "solo" : "topics";
}

/**
 * How the chat page is laid out, kept on this device: one or the other, never both. Solo needs a
 * runtime that has it; on one that does not the page stays on topics whatever is chosen here.
 */
const chatModeState = reactiveRecord(
  { mode: "topics" },
  {
    setMode(mode) {
      this.mode = normalizeChatMode(mode);
      localStore.setItem(CHAT_MODE_STORAGE_KEY, this.mode);
    },
    hydrateMode() {
      this.mode = normalizeChatMode(localStore.getItem(CHAT_MODE_STORAGE_KEY));
    },
  },
);

export { chatModeState, normalizeChatMode, CHAT_MODE_STORAGE_KEY };
