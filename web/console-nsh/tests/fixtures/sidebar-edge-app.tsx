// A test entry for tests/sidebar-edge-arcs.test.tsx and tests/web/sidebar-edge-arcs.test.tsx: the
// real frame (components/Shell.tsx: the sidebar, the incognito bar, the workbench) around a
// stand-in page that takes presses over the whole of its room and counts them (`presses=<n>`), so
// a press in its outermost corners, where the sidebar's edge bends over it, is seen to reach it.
// `host.params` gives the state it opens in (`dark`, `folded`, `incognito`, `workbench`, and
// `drag`: the sidebar's edge held that many points into a drag); the buttons in the page change
// it afterwards. `fold soon` folds 300 ms after its press, so a test is free to look while the
// sidebar's width eases; `fold slowly` folds as the app does with the easing stretched to
// SLOW_FOLD_MS (the last layout animation asked for before the layout is the one that runs), so
// a test can look several times on the way. The black square (`page-left`) is on the page's left
// side: where the sidebar ends in a screenshot, whatever the edge's drawing does. With `phoneList` the page shows the navigation as the
// phone's More menu lists it (NavList `mobile`), with the separator the sidebar has.
import { host, LayoutAnimation, mount, signal, Text, View } from "nsh";
import "../../assets/fonts/ibm-plex-sans-latin-400-normal.woff2";
import "../../assets/fonts/ibm-plex-sans-latin-500-normal.woff2";
import "../../assets/fonts/ibm-plex-sans-latin-600-normal.woff2";
import { Shell } from "../../components/Shell";
import { NavList } from "../../components/frame/Sidebar";
import { showIncognitoBar } from "../../components/frame/IncognitoBar";
import { useWorkbench } from "../../components/frame/Workbench";
import { Button } from "../../components/ui";
import { endpointState } from "../../lib/core/context.js";
import { THEMES } from "../../lib/core/themes.js";
import { moveSidebarDrag, navItems, setSidebarCollapsed, sidebarCollapsed, sidebarWidth, startSidebarDrag } from "../../lib/shell";
import { themeState } from "../../lib/stores/index.js";

const params = host.params as { dark?: boolean; folded?: boolean; incognito?: boolean; workbench?: boolean; phoneList?: boolean; drag?: number };

endpointState.items = [
  {
    endpoint_ref: "ep_console_local",
    name: "Morph",
    url: "in-process://console-local",
    connected: true,
    agent_name: "Morph",
    mode: "console",
    can_submit: true,
    profile_image_url: "",
  },
];
endpointState.selectedRef = "ep_console_local";

/** How long `fold slowly` takes. */
export const SLOW_FOLD_MS = 9000;

const owner = {};
const presses = signal(0);
const bench = signal(params.workbench === true);
const incognito = signal(params.incognito === true);
const scheme = (dark: boolean) => themeState.setTheme(THEMES.find((theme: { scheme: string }) => theme.scheme === (dark ? "dark" : "light"))!.id);
const setIncognito = (on: boolean) => {
  incognito.set(on);
  showIncognitoBar(owner, on ? { label: () => "Leave", leave: () => setIncognito(false) } : null);
};

if (params.dark) scheme(true);
if (params.folded) setSidebarCollapsed(true);
if (params.incognito) setIncognito(true);
// Held in the middle of a drag of its edge, that far from where it started.
if (typeof params.drag === "number") {
  startSidebarDrag();
  moveSidebarDrag(params.drag);
}

function Page() {
  useWorkbench(bench, () => "fixture", () => (
    <View class="flex-1 items-center justify-center" testID="bench-body">
      <Text class="text-sm text-paper">Workbench</Text>
    </View>
  ));
  return (
    <View class="flex-1" onPress={() => presses.update((n) => n + 1)} accessibilityLabel="page" testID="page">
      <View class="gap-3 px-8 py-6">
        <Text class="text-2xl text-foreground">Topics</Text>
        <Text class="text-sm text-subtle" testID="readout">{`presses=${presses()} width=${sidebarWidth()} folded=${sidebarCollapsed()}`}</Text>
        <View class="flex-row gap-2">
          <Button size="xs" label="fold" onPress={() => setSidebarCollapsed(!sidebarCollapsed())} testID="fold" />
          <Button size="xs" label="fold soon" onPress={() => setTimeout(() => setSidebarCollapsed(!sidebarCollapsed()), 300)} testID="fold-soon" />
          <Button
            size="xs"
            label="fold slowly"
            onPress={() => {
              setSidebarCollapsed(!sidebarCollapsed());
              LayoutAnimation.configureNext({ duration: SLOW_FOLD_MS, update: { type: "linear" } });
            }}
            testID="fold-slowly"
          />
          <Button size="xs" label="dark" onPress={() => scheme(true)} testID="dark" />
          <Button size="xs" label="incognito" onPress={() => setIncognito(!incognito())} testID="incognito" />
          <Button size="xs" label="workbench" onPress={() => bench.set(!bench())} testID="workbench" />
        </View>
      </View>
      <View class="absolute left-0 top-[100px] h-3 w-3 bg-foreground" style={{ pointerEvents: "none" }} testID="page-left" />
      <If when={params.phoneList === true}>
        <View class="w-[300px]" testID="phone-list">
          <NavList items={navItems()} mobile onNavigate={() => {}} testPrefix="mobile-more" />
        </View>
      </If>
    </View>
  );
}

mount(() => (
  <Shell shellless={false} standalone={false}>
    <Page />
  </Shell>
));
