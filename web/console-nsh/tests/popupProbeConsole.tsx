// A test entry (tests/harness.ts `openConsole({ popupProbe: true })`): the console, telling the test
// of every move of every popup's paper (components/ui.tsx `DialogLayer`), so an opening too many is
// counted however it ends. Each goes to the host as it starts (`morph.fixture.popup`: { name, move }).
import { host } from "nsh";
import { watchDialogs } from "../components/ui";
import { chatModeState, themeState } from "../lib/stores/index.js";
import "../App";

// Another chat mode chosen while a popup covers the mode's menu.
host.on("morph.fixture.mode", (data) => chatModeState.setMode(String((data as { mode: string }).mode)));

// Another theme chosen while a popup covers Settings' way to it.
host.on("morph.fixture.theme", (data) => themeState.setTheme(String((data as { theme: string }).theme)));

// Slow ways out from now on: a minute, so a step can act during one (a press is over only once what
// it started is, the usual exit included).
let slowExits = false;
host.on("morph.fixture.slowExits", () => {
  slowExits = true;
});

watchDialogs((name) => ({
  motion: (motion) => {
    const y = motion.translateY as any;
    const set = y.set.bind(y);
    const timing = y.timing.bind(y);
    // Put below twice in a row (before its frame is known, and again with it) is once.
    let last = "";
    const post = (move: string) => {
      last = move;
      host.post("morph.fixture.popup", { name, move });
    };
    y.set = (value: number) => {
      if (value > 0 && last !== "below") post("below");
      return set(value);
    };
    y.timing = (value: number, options: unknown) => {
      post(value > 0 ? "out" : "in");
      return timing(value, value > 0 && slowExits ? { ...(options as object), duration: 60_000 } : options);
    };
  },
}));
