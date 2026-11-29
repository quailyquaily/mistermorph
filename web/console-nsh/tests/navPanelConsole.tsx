// A test entry (tests/harness.ts `openConsole({ navPanel: true })`): the console, telling the test each
// moment of the phone navigation's panel (components/frame/MobileBottomNav.tsx `watchNavPanel`) as
// `morph.fixture.nav` posts, with whether the page shown is in place (lib/pagePresented.ts): read
// them with `navPanel(app)`. A headless step waits for a move to end, so what interrupts one is sent
// ahead (`navPanel(app).play`): each act of the list runs that many ms after the list came.
// A reduced-motion setting cannot change headless: that is checked in a browser.
import { host } from "nsh";
import { watchNavPanel } from "../components/frame/MobileBottomNav";
import { presentedPage } from "../lib/pagePresented";
import { navigate } from "../lib/router";
import { raiseMobileNav } from "../lib/shell";

watchNavPanel((moment) => host.post("morph.fixture.nav", { ...moment, still: presentedPage() !== null, t: Date.now() }));

/** `up`: the reader asks for the navigation up or down; `go`: opens a page as the navigation does. */
type Act = { at: number; up?: boolean; go?: string };
host.on("morph.fixture.nav.play", (acts) => {
  for (const act of acts as Act[]) {
    setTimeout(() => {
      if (act.go) void navigate(act.go, { tab: true });
      else raiseMobileNav(act.up === true);
    }, act.at);
  }
});

import "../App";
