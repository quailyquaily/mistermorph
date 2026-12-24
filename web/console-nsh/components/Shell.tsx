// The frame around every page (the Vue console's AppLayout): the pages move inside it (pages/routes.tsx
// PageView: a slide on phones, a new top-level page rising into place on wide windows), and the last
// press is noted for dialogs to grow out of. The
// incognito bar (frame/IncognitoBar.tsx) and the insecure-connection banner across the top; on wide windows the sidebar (agent switcher,
// navigation, foldable edge) beside the page; on phones the bottom navigation, floating over the
// foot of the page, with its More and agent sheets; the workbench docked under the page (beside the
// sidebar) when a page puts something in it (frame/Workbench.tsx); and the notice stack over
// everything.
// Shellless pages (login, troubleshooting) and standalone ones (overview, setup) get the banner and
// the notices only. On the web the browser tab's icon is the selected agent's profile image, except on
// shellless pages, and its title the agent's name, except on shellless and standalone ones
// (frame/AgentFavicon.tsx). The keyboard shortcuts are bound here
// (components/frame/shortcutDispatch.ts).
import type { JSX } from "nsh";
import { signal, View } from "nsh";
import { noteUserActivity } from "../lib/core/context.js";
import { hasFavicon } from "../lib/platform";
import { noticeFoot } from "../lib/noticeFoot";
import { isMobile, mobileBottomNavVisible, systemInsets } from "../lib/shell";
import { notePress } from "./motion/pressOrigin";
import { AgentFavicon } from "./frame/AgentFavicon";
import { INCOGNITO_CORNER, IncognitoBar, incognitoBarShown } from "./frame/IncognitoBar";
import { INSECURE_BAR_FILL, InsecureBanner, insecureBannerShown } from "./frame/InsecureBanner";
import { VoiceMode } from "./frame/VoiceMode";
import { MobileBottomNavHost } from "./frame/MobileBottomNav";
import { Sidebar } from "./frame/Sidebar";
import { startShortcutDispatch } from "./frame/shortcutDispatch";
import { Workbench } from "./frame/Workbench";
import { ConfirmHost, NoticeHost } from "./ui";

export function Shell(props: { shellless: boolean; standalone: boolean; children?: JSX.Element }) {
  const withSidebar = () => !props.shellless && !props.standalone && !isMobile();
  // The keyboard shortcuts (lib/shortcuts.ts), bound for as long as the frame is there.
  startShortcutDispatch();
  // The height of the page's column (beside the sidebar): the page, and the workbench under it.
  const room = signal(0);
  // The page's own height in that column: the rest of it is docked under the page.
  const pageHeight = signal(0);
  const foot = () => systemInsets()?.foot ?? 0;
  // Every press passes here first (capture), so dialogs know which control opened them.
  return (
    // Plain paper: no grid behind the pages (design/ui-refresh.html, "no background patterns").
    <View
      // Behind the frame's rounded top corners: the fill of the bar right above it.
      class={`flex-1 ${insecureBannerShown() ? INSECURE_BAR_FILL : incognitoBarShown() ? "bg-foreground" : "bg-paper"}`}
      onTouchStartCapture={(event) => {
        notePress(event.pageX, event.pageY);
        noteUserActivity();
      }}
      onKeyDown={() => noteUserActivity()}
    >
      {/* The browser tab's icon and title: the selected agent's profile image and name (web only). */}
      <If when={!props.shellless && hasFavicon()}>
        <AgentFavicon />
      </If>
      {/* An incognito conversation's bar and the unencrypted-connection bar across the top; the
          frame under them keeps its paper, with its two top corners rounded into the bar above it. */}
      <IncognitoBar />
      <InsecureBanner />
      <View class={`relative flex-1 flex-row ${incognitoBarShown() || insecureBannerShown() ? `overflow-hidden bg-paper ${INCOGNITO_CORNER}` : ""}`}>
        <If when={withSidebar()}>
          <Sidebar />
        </If>
        {/* The page's column: the page, and the workbench docked under it. The sidebar keeps the
            window's whole height: shortened with the page, its drawn edge (the selected row's band)
            was stretched by the layout motion and the band slid. */}
        <View class="flex-1" onLayout={({ bounds }) => room.set(bounds.size.height)}>
          <View class="relative flex-1" onLayout={({ bounds }) => pageHeight.set(bounds.size.height)}>
            {/* The pages and their motion; the navigation below stays where it is. */}
            {props.children}
            <MobileBottomNavHost visible={mobileBottomNavVisible()} animate={isMobile() && !props.shellless && !props.standalone} />
          </View>
          {/* Always there (0 tall while shut), so it can slide in and out; on phones too. */}
          <If when={!props.shellless && !props.standalone && room() > 0}>
            <Workbench room={room()} phone={isMobile()} />
          </If>
          {/* On Android phones, the bottom inset under the pages when neither the navigation strip
              nor the open workbench takes it (lib/systemInsets.ts): inside the column, so the room
              above stays the same as they take it and leave it, and it goes as the sheet comes. */}
          <View accessibilityElementsHidden style={{ height: foot() }} testID={`frame-foot-${Math.round(foot())}`} />
        </View>
      </View>
      {/* A voice conversation takes the whole window, under the notices. */}
      <VoiceMode />
      {/* Above the composer at the page's foot, which an open workbench raises. */}
      <NoticeHost foot={noticeFoot() > 0 ? noticeFoot() + Math.max(0, room() - pageHeight()) : 0} />
      <ConfirmHost />
    </View>
  );
}
