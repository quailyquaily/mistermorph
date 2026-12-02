// What `import ... from "nsh-extra"` is on the targets nsh.json leaves nsh-extra out of (the web
// and Android): no speech recognizer, so the composer records with the host there (host.js, the
// APK's native part; components/chat/voice.ts). nsh-extra is an nshm with Rust: linking it on the
// web would make every web build compile its own runtime (Rust, clang, wasm-bindgen), and on
// Android its own runner (the NDK), for a recognizer neither uses. It stays linked on iOS, whose
// app recognizes speech with it, and on the desktops: `nsh test` runs headless as one, with its
// fake recognizer, and the desktop app's bundle (`nsh build`) imports it, which
// desktop/nsh/src/main.rs registers (the app records with its own recorder all the same).
import type { SpeechModule } from "nsh-extra";

export const Speech: SpeechModule = {
  available: () => Promise.resolve(false),
  start: () => {
    throw Object.assign(new Error("speech recognition is not available on this platform"), {
      code: "ERR_FEATURE_UNAVAILABLE_ON_PLATFORM",
    });
  },
};
