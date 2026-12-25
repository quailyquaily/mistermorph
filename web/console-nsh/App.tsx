// The entry: read the host's boot data, restore the session and the language, start the router,
// then mount the frame. Page logic lives in pages/, shared state in lib/.
import { effect, keyboardFrame, mount, platform, safeArea, token, untracked, View } from "nsh";
import "./lib/pageFrame";
import "./assets/fonts/ibm-plex-sans-latin-400-normal.woff2";
import "./assets/fonts/ibm-plex-sans-latin-400-italic.woff2";
import "./assets/fonts/ibm-plex-sans-latin-500-normal.woff2";
import "./assets/fonts/ibm-plex-sans-latin-600-normal.woff2";
import "./assets/fonts/ibm-plex-mono-latin-400-normal.woff2";
import "./assets/fonts/ibm-plex-mono-latin-500-normal.woff2";
import { Scrollbar } from "nsh/base";
import { SCROLLBAR } from "./components/motion/ScrollEdges";
import { Shell } from "./components/Shell";
import { authState, configureApiBase, endpointState, localeState } from "./lib/core/context.js";
import { chatModeState, composerModeState, fontSizeState, themeState, voiceVisualState } from "./lib/stores/index.js";
import { currentLocale } from "./lib/i18n/index.js";
import { installSystemNotifications } from "./lib/core/system-notifications.js";
import { installIncomingShares } from "./lib/incomingShares";
import { startCache } from "./lib/cache";
import { boot, isMobile, reportFrontendReady, setDocumentLanguage, setThemeColor, startVisibilityTracking } from "./lib/platform";
import { route, router, startRouter } from "./lib/router";
import { inShellless, inStandalone, startShell, systemInsets } from "./lib/shell";
import { iosFrameInsets } from "./lib/systemInsets";
import { incognitoBarShown } from "./components/frame/IncognitoBar";
import { edgeSwipeBack, startSystemBack } from "./lib/systemBack";
import { PageView } from "./pages/routes";

// Every scroll bar is the console's (styles/base.css: thin hairline thumbs shown while the pointer is
// over the area), including those nsh draws for itself (a reply's tables and code blocks).
Scrollbar.setTheme(SCROLLBAR);

// The frame's padding: on Android, the room the system bars and the keyboard take (lib/systemInsets.ts;
// on phones the bottom inset is the page column's, components/Shell.tsx); on iOS, the status bar's
// and the side insets, and the keyboard's height (iosFrameInsets); elsewhere on phones, the keyboard's.
function frameStyle() {
  const insets = systemInsets();
  if (insets) {
    const { top, right, bottom, left } = insets.frame;
    return { paddingTop: top, paddingRight: right, paddingBottom: bottom, paddingLeft: left };
  }
  if (platform.os === "ios") {
    const { top, right, bottom, left } = iosFrameInsets(safeArea(), keyboardFrame().height);
    return { paddingTop: top, paddingRight: right, paddingBottom: bottom, paddingLeft: left };
  }
  return isMobile() ? { paddingBottom: keyboardFrame().height } : undefined;
}
/** The frame's bottom padding, in its testID for the tests (they read no styles). */
const frameTestID = () => `app-frame.bottom-${Math.round(Number(frameStyle()?.paddingBottom) || 0)}`;

function App() {
  startShell();
  startSystemBack();
  // iOS's swipe back from the left edge (lib/systemBack.ts); none elsewhere.
  const swipeBack = edgeSwipeBack();
  // Screen readers, hyphenation and the browser's translate offer read the page language.
  effect(() => {
    const language = currentLocale();
    untracked(() => setDocumentLanguage(language));
  });
  // The browser's own chrome (its `theme-color`) takes the bars' colour in the theme shown, the
  // page under the app that theme's colours, and both follow a switch in Settings without a reload.
  effect(() => {
    const color = String(token("nav"));
    const theme = themeState.theme;
    untracked(() => setThemeColor(color, theme));
  });
  let reported = false;
  effect(() => {
    if (route() && !reported) {
      reported = true;
      untracked(reportFrontendReady);
    }
  });
  return (
    // The phone app's surface does not shrink when the software keyboard opens: the app does, so
    // the composer and the fields stay above it (dialogs make room themselves, in their own layer).
    // On Android the surface also runs under the status and navigation bars: the frame keeps the
    // pages out from under them.
    <View class={`flex-1 ${incognitoBarShown() ? "bg-foreground" : "bg-paper"}`} style={frameStyle()} testID={frameTestID()} {...swipeBack}>
      <If when={route()}>
        <Shell shellless={inShellless()} standalone={inStandalone()}>
          <PageView />
        </Shell>
      </If>
    </View>
  );
}

async function start() {
  await boot();
  configureApiBase();
  startVisibilityTracking();
  localeState.hydrateLanguage();
  // The theme this device chose, before the first page mounts: no light frame before a dark one.
  themeState.hydrateTheme();
  // And its font size: no page at the standard size before a larger one.
  fontSizeState.hydrateFontSize();
  chatModeState.hydrateMode();
  composerModeState.hydrateMode();
  voiceVisualState.hydrateVisual();
  authState.hydrate();
  endpointState.hydrateEndpointSelection();
  // The pages' last answers, read before the first page mounts so it opens with them.
  await startCache();
  installSystemNotifications(router);
  // Files other apps shared to the phone app go to the chat page (lib/incomingShares.ts).
  installIncomingShares(router, () => route()?.page);
  startRouter();
  mount(App);
}

void start();
