import { localStore } from "../platform";
import { reactiveRecord } from "./reactive-record.js";

// Under the "mistermorph" prefix: the web host reads back only the keys it knows the prefix of (host.js).
const VOICE_VISUAL_STORAGE_KEY = "mistermorph.voiceVisual";

/** What can move on a voice conversation's screen (components/frame/VoiceVisuals.tsx), the default first. */
const VOICE_VISUALS = Object.freeze(["vector", "oscilloscope", "ridgelines"]);

/** One of `VOICE_VISUALS`: the vector scope for anything else. */
function normalizeVoiceVisual(raw) {
  const value = String(raw || "").trim().toLowerCase();
  return VOICE_VISUALS.includes(value) ? value : VOICE_VISUALS[0];
}

/** The visual of a voice conversation's screen, kept on this device. */
const voiceVisualState = reactiveRecord(
  { visual: VOICE_VISUALS[0] },
  {
    setVisual(visual) {
      this.visual = normalizeVoiceVisual(visual);
      localStore.setItem(VOICE_VISUAL_STORAGE_KEY, this.visual);
    },
    hydrateVisual() {
      this.visual = normalizeVoiceVisual(localStore.getItem(VOICE_VISUAL_STORAGE_KEY));
    },
  },
);

export { voiceVisualState, normalizeVoiceVisual, VOICE_VISUALS, VOICE_VISUAL_STORAGE_KEY };
