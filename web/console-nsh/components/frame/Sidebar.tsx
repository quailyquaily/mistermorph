// The sidebar of wide windows (the Vue console's AppSidebar, AppSidebarControls and AppNavList):
// the agent switcher, the workspace navigation, the runtime extension slot at its foot, and its
// right edge, which folds it to its icons when dragged (or with the arrow keys while focused).
import { cleanup, computed, effect, keymap, PanResponder, signal, Text, token, View } from "nsh";
import { EdgeScroll } from "../motion/ScrollEdges";
import { endpointState, translate } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { navigate } from "../../lib/router";
import {
  currentPath,
  isNavPathActive,
  endpointItems,
  endSidebarDrag,
  goOverview,
  goTo,
  moveSidebarDrag,
  navItems,
  pluginNavItems,
  selectedEndpointItem,
  setSidebarCollapsed,
  setSidebarPluginsCollapsed,
  sidebarCollapsed,
  sidebarDragWidth,
  sidebarPluginsCollapsed,
  splitNavItems,
  sidebarShowsCollapsed,
  SIDEBAR_WIDTH,
  sidebarWidth,
  startSidebarDrag,
  switchEndpoint,
  type NavItem,
} from "../../lib/shell";
import { createSlidingSelection } from "../motion/SlidingSelection";
import { BandEdge } from "../motion/Sag";
import { RADIUS } from "../corners";
import { Icon, Tip, TipButton, trackPopup, type IconName } from "../ui";
import { PluginNavLogo } from "../plugins/PluginNavLogo";
import { PopoverPicker, type PickerItem } from "../shared/PopoverPicker";
import defaultEndpointProfileImage from "../../assets/images/app_logo_current.svg";
import { AGENT_PICKER_GAP, AgentSwitcher } from "./AgentSwitcher";
import { usePersonaSummary } from "./personaSummary";
import { uiSlots } from "./slots";
import { SHORTCUT_ACTIONS, shortcutLabel } from "../../lib/shortcuts";

const t = translate as (key: string, vars?: Record<string, unknown>) => string;

/** Whether `item` is the page shown (or being opened), or a page below it. */
export function isNavItemActive(item: NavItem) {
  return isNavPathActive(item, currentPath());
}

/** A plugin's logo (or monogram) in the sidebar's rows, its rail and the rail's list; and in the phone's Plugins sheet. */
export const NAV_PLUGIN_LOGO = 18;
export const NAV_PLUGIN_LOGO_PHONE = 20;
/** The active plugin's, beside its title in the folded Plugins group's header. */
const NAV_PLUGIN_CHIP = 14;

/** One link of the navigation; folded, its icon with the title as a tooltip. */
export function NavLink(props: {
  item: NavItem;
  collapsed?: boolean;
  onPress: () => void;
  mobile?: boolean;
  testID?: string;
  onLayout?: (event: { bounds: { origin: { x: number; y: number }; size: { width: number; height: number } } }) => void;
}) {
  const active = () => isNavItemActive(props.item);
  // Its keyboard shortcut, in the tooltip (wide windows: the phone's More menu has no keyboard).
  const shortcut = () => {
    const action = props.mobile ? undefined : SHORTCUT_ACTIONS.find((item) => item.page === props.item.pagePath);
    return action ? shortcutLabel(action.id) : "";
  };
  // AppNavList.css: 42pt rows, 14pt sides, a 14pt icon 10pt before a 14pt label in the second ink;
  // the page you are on is ink on the list's highlight (no fill of its own: the sidebar draws its
  // band, which flares into the sidebar's edge), and another row lights up 6 % after a short pause when
  // the pointer rests on it and goes out at once. Every row keeps a hover style, transparent on the
  // current one: a row without one misses the pointer leaving it, and would light up later.
  return (
    <TipButton
      selected={active()}
      onPress={props.onPress}
      onLayout={props.onLayout}
      accessibilityLabel={props.item.title}
      testID={props.testID}
      tooltip={props.collapsed || shortcut() ? <Tip text={props.item.title} shortcut={shortcut()} placement="right" /> : undefined}
      class={`flex-row items-center gap-2.5 ${props.mobile ? "min-h-12 px-4" : "min-h-[42px]"} ${
        props.collapsed ? "justify-center px-0" : props.mobile ? "" : "px-3.5"
      } ${active() ? "hover:bg-transparent focus:bg-transparent" : props.mobile ? "hover:bg-hover-soft focus:bg-hover-soft" : "hover:bg-mainnav-hover focus:bg-mainnav-hover"}`}
      style={{ transitionProperty: "colors", transitionDuration: 160, transitionTimingFunction: "ease" }}
      hoverStyle={{ transitionDelay: 60 }}
    >
      {/* The page's icon is filled, in its title's ink (as the phone bar's current slot is). */}
      <If
        when={props.item.plugin}
        else={
          <Icon
            name={props.item.icon as IconName}
            size={props.mobile ? 16 : 14}
            filled={active()}
            color={props.mobile ? (active() ? "foreground" : "muted-foreground") : active() ? "mainnav-foreground" : "mainnav-muted"}
          />
        }
      >
        {/* A plugin's logo, larger than the pages' icons so its artwork reads (18pt; 20pt on the
            phone's sheet), or its monogram. In the sidebar it stands 2pt out on either side, on the
            icons' column, so its title starts where the pages' do. */}
        <PluginNavLogo
          endpointRef={String(endpointState.selectedRef || "")}
          name={props.item.plugin}
          title={props.item.title}
          logoHash={props.item.logoHash}
          size={props.mobile ? NAV_PLUGIN_LOGO_PHONE : NAV_PLUGIN_LOGO}
          class={props.mobile || props.collapsed ? undefined : "-mx-0.5"}
          testID={props.testID ? `${props.testID}-logo` : undefined}
        />
      </If>
      <If when={!props.collapsed}>
        <Text
          // Regular weight in the sidebar, the page's row too (its filled icon and band mark it).
          class={`flex-1 text-sm text-(--text-sm) ${props.mobile ? "font-medium" : "font-normal"} leading-(--leading-16-8) ${
            props.mobile ? (active() ? "text-foreground" : "text-subtle") : active() ? "text-mainnav-foreground" : "text-mainnav-subtle"
          }`}
          style={{ numberOfLines: 1 }}
        >
          {props.item.title}
        </Text>
      </If>
    </TipButton>
  );
}

// The sidebar's rows that are no page: the hairline over the Plugins group, the group's header
// (the unfolded sidebar) and its one button on the rail (the folded one).
type NavRowPart = "plugins-separator" | "plugins-group" | "plugins-rail";
type NavRow = NavItem & { part?: NavRowPart };
const PLUGINS_SEPARATOR_ROW = "__sep_plugins";
const PLUGINS_GROUP_ROW = "__plugins_group";
const PLUGINS_RAIL_ROW = "__plugins_rail";
const partRow = (id: string, part: NavRowPart): NavRow => ({ id, pagePath: "", title: "", icon: "", part });
/** The value of the rail list's last row, which opens Settings → Plugins (no plugin's address: those start with a slash). */
const MANAGE_PLUGINS_VALUE = " manage";

type RowLayout = (event: { bounds: { origin: { x: number; y: number }; size: { width: number; height: number } } }) => void;

/**
 * The Plugins group's header in the unfolded sidebar: its name, how many plugins it holds, and a
 * caret; a press folds the group to this row or opens it again (lib/shell.ts remembers which).
 * Folded while one of its plugins is the page shown, it is that page's row: as tall as one, in
 * the page's ink, with the plugin's mark and title before the caret, and the sidebar's band on it.
 */
function PluginsGroupHeader(props: { count: number; active: NavItem | null; onLayout?: RowLayout }) {
  const folded = () => sidebarPluginsCollapsed();
  const current = () => folded() && props.active !== null;
  return (
    <View
      role="button"
      accessibilityLabel={t("settings_plugins_title")}
      accessibilityState={{ expanded: !folded() }}
      onPress={() => setSidebarPluginsCollapsed(!sidebarPluginsCollapsed())}
      onLayout={props.onLayout}
      testID="nav-plugins-group"
      class={`flex-row items-center gap-2 px-3.5 ${
        current() ? "min-h-[42px] hover:bg-transparent focus:bg-transparent" : "min-h-8 hover:bg-mainnav-hover focus-visible:bg-mainnav-hover"
      }`}
      style={{ transitionProperty: "colors", transitionDuration: 160, transitionTimingFunction: "ease" }}
      hoverStyle={{ transitionDelay: 60 }}
    >
      <Text
        class={`font-mono text-(--text-11) font-medium uppercase leading-(--leading-14) tracking-[0.11em] ${current() ? "text-mainnav-foreground" : "text-mainnav-muted"}`}
        style={{ numberOfLines: 1 }}
      >
        {t("settings_plugins_title")}
      </Text>
      <View class="rounded-full bg-mainnav-hover px-1.5" testID="nav-plugins-count">
        <Text class="font-mono text-(--text-10) leading-(--leading-14) text-mainnav-muted">{String(props.count)}</Text>
      </View>
      <View class="min-w-0 flex-1 flex-row items-center justify-end gap-1.5">
        <If when={current()}>
          <PluginNavLogo
            endpointRef={String(endpointState.selectedRef || "")}
            name={props.active?.plugin}
            title={props.active?.title ?? ""}
            logoHash={props.active?.logoHash}
            size={NAV_PLUGIN_CHIP}
            testID="nav-plugins-group-logo"
          />
          <Text
            class="shrink text-sm text-(--text-sm) font-normal leading-(--leading-16-8) text-mainnav-foreground"
            style={{ numberOfLines: 1 }}
            testID="nav-plugins-group-title"
          >
            {props.active?.title ?? ""}
          </Text>
        </If>
      </View>
      <View
        testID={`nav-plugins-caret.${folded() ? "folded" : "open"}`}
        style={{
          rotate: folded() ? "-90deg" : "0deg",
          transitionProperty: "transform",
          transitionDuration: 180,
          transitionTimingFunction: "cubic-bezier(0.65, 0, 0.35, 1)",
        }}
      >
        <Icon name="PhCaretDown" size={12} color={current() ? "mainnav-foreground" : "mainnav-muted"} />
      </View>
    </View>
  );
}

/**
 * The plugins on the folded sidebar's rail: one button, whatever their number, which opens them
 * in the agent switcher's bubble (PopoverPicker), with a last row to Settings → Plugins. While a
 * plugin is the page shown the button is that page's: the plugin's mark, and the sidebar's band.
 */
function PluginsRail(props: { plugins: NavItem[]; active: NavItem | null; onNavigate: (item: NavItem) => void; onLayout?: RowLayout }) {
  const open = signal(false);
  trackPopup(open);
  const label = () => (props.active ? `${props.active.title} · ${t("settings_plugins_title")}` : t("settings_plugins_title"));
  const rows = (): PickerItem[] =>
    props.plugins.map((item) => ({
      value: item.id,
      title: item.title,
      keywords: item.plugin,
      testID: `nav-plugins-option-${item.plugin}`,
      icon: (
        <PluginNavLogo
          endpointRef={String(endpointState.selectedRef || "")}
          name={item.plugin}
          title={item.title}
          logoHash={item.logoHash}
          size={NAV_PLUGIN_LOGO}
          testID={`nav-plugins-option-${item.plugin}-logo`}
        />
      ),
    }));
  const manage = (): PickerItem => ({
    value: MANAGE_PLUGINS_VALUE,
    title: t("nav_manage_plugins"),
    testID: "nav-plugins-manage",
    icon: (
      <View class="items-center" style={{ width: NAV_PLUGIN_LOGO }}>
        <Icon name="PhGearSix" size={15} color="muted-foreground" />
      </View>
    ),
    trailing: <Icon name="PhCaretRight" size={14} color="muted-foreground" />,
  });
  const choose = (value: string) => {
    if (value === MANAGE_PLUGINS_VALUE) {
      void navigate(endpointRoutePath(String(endpointState.selectedRef || "").trim(), "/settings/plugins"), { tab: true });
      return;
    }
    const item = props.plugins.find((entry) => entry.id === value);
    if (item) props.onNavigate(item);
  };
  return (
    // The row itself, in the list: it reports where it is (the band's place).
    <View onLayout={props.onLayout}>
      <PopoverPicker
        items={rows()}
        footer={[manage()]}
        value={props.active?.id ?? ""}
        onChange={choose}
        trigger={() => (
          <View
            accessibilityState={{ selected: props.active !== null }}
            testID={`nav-plugins-rail-face.${props.active ? "current" : "idle"}`}
            // The page's button takes no fill of its own (the sidebar's band is under it); else the
            // rows' hover, held while its list is open.
            class={`min-h-[42px] items-center justify-center ${props.active ? "" : open() ? "bg-mainnav-hover" : "hover:bg-mainnav-hover"}`}
            style={{ transitionProperty: "colors", transitionDuration: 160, transitionTimingFunction: "ease" }}
          >
            <If when={props.active} else={<Icon name="PhPuzzlePiece" size={14} color="mainnav-muted" testID="nav-plugins-rail-icon" />}>
              <PluginNavLogo
                endpointRef={String(endpointState.selectedRef || "")}
                name={props.active?.plugin}
                title={props.active?.title ?? ""}
                logoHash={props.active?.logoHash}
                size={NAV_PLUGIN_LOGO}
                testID="nav-plugins-rail-logo"
              />
            </If>
          </View>
        )}
        accessibilityLabel={label()}
        // No tooltip over its own open list.
        tooltip={open() ? false : <Tip text={label()} placement="right" />}
        label={t("settings_plugins_title")}
        filterPlaceholder={props.plugins.length > 8 ? t("contacts_filter_placeholder") : undefined}
        emptyText={t("chat_composer_suggestions_empty")}
        placement="bottom"
        align="start"
        gap={AGENT_PICKER_GAP}
        widthClass="w-68"
        open={open()}
        onOpenChange={(next) => open.set(next)}
        testID="nav-plugins-rail"
        partID="nav-plugins-popover"
      />
    </View>
  );
}

/**
 * The workspace navigation, with the extension slot before Settings; the page you are on is marked by one highlight that glides between rows.
 * With `plugins` (the sidebar, when the agent has any), they are a group of their own between the
 * pages and the line above Usage, under a line of its own: a header and their rows, the header
 * alone while the group is folded, or one button on the folded sidebar's rail. Without any the
 * list is the pages', as it was.
 */
export function NavList(props: {
  items: NavItem[];
  /** The agent's workbench plugins, as a group in the middle of the list (the sidebar). */
  plugins?: NavItem[];
  collapsed?: boolean;
  mobile?: boolean;
  onNavigate: (item: NavItem) => void;
  testPrefix?: string;
  /** The page's row's centre (y) in the list, or null: where the sidebar draws its band. */
  onActiveCenter?: (y: number | null) => void;
  /** Leave the page's highlight to the caller (the sidebar draws it with its edge). */
  noHighlight?: boolean;
}) {
  const BeforeRuntime = uiSlots["sidebar.before_runtime"];
  const plugins = () => props.plugins ?? [];
  const activePlugin = computed(() => plugins().find((item) => isNavItemActive(item)) ?? null);
  const rows = computed<NavRow[]>(() => {
    if (plugins().length === 0) return props.items;
    const { primary, system } = splitNavItems(props.items);
    const separator = props.items.filter((item) => item.separator).slice(0, 1);
    return [
      ...primary,
      partRow(PLUGINS_SEPARATOR_ROW, "plugins-separator"),
      props.collapsed ? partRow(PLUGINS_RAIL_ROW, "plugins-rail") : partRow(PLUGINS_GROUP_ROW, "plugins-group"),
      ...(props.collapsed || sidebarPluginsCollapsed() ? [] : plugins()),
      ...separator,
      ...system,
    ];
  });
  // The page's row: a plugin's own, or what stands for the plugins while their rows are away.
  const activeId = () => {
    const plugin = activePlugin();
    if (plugin) return props.collapsed ? PLUGINS_RAIL_ROW : sidebarPluginsCollapsed() ? PLUGINS_GROUP_ROW : plugin.id;
    return props.items.find((item) => !item.separator && isNavItemActive(item))?.id ?? null;
  };
  // A straight line. In the sidebar it stops at the edge's line (the list's right side is the
  // sidebar's), so where they meet the translucent line is painted once.
  const lineClass = () => `h-px ${props.mobile ? "bg-line-soft my-2" : `bg-mainnav-line my-3 mr-px ${props.collapsed ? "ml-2.5" : "ml-3.5"}`}`;
  const selection = createSlidingSelection(activeId);
  const centers = signal<Record<string, number>>({});
  const track = (id: string) => {
    const tracked = selection.track(id);
    return (event: { bounds: { origin: { x: number; y: number }; size: { width: number; height: number } } }) => {
      tracked(event);
      const y = event.bounds.origin.y + event.bounds.size.height / 2;
      if (centers()[id] !== y) centers.set({ ...centers(), [id]: y });
    };
  };
  if (props.onActiveCenter) {
    effect(() => {
      const id = activeId();
      props.onActiveCenter?.(id ? centers()[id] ?? null : null);
    });
  }
  return (
    <View class={`relative ${props.mobile ? "py-1" : "pb-3 pt-2"}`}>
      <If when={!props.noHighlight}>
        <selection.Highlight class="bg-selection" testID={`${props.testPrefix ?? "nav"}-selection`} />
      </If>
      <Each of={rows()} key={(item) => item.id}>
        {(item) => (
          <If
            when={!item().separator && !item().part}
            else={
              <If
                when={item().part}
                else={<View class={lineClass()} testID={`${props.testPrefix ?? "nav"}-separator`} />}
              >
                <If when={item().part === "plugins-separator"}>
                  <View class={lineClass()} testID={`${props.testPrefix ?? "nav"}-plugins-separator`} />
                </If>
                <If when={item().part === "plugins-group"}>
                  <PluginsGroupHeader count={plugins().length} active={activePlugin()} onLayout={track(PLUGINS_GROUP_ROW)} />
                </If>
                <If when={item().part === "plugins-rail"}>
                  <PluginsRail plugins={plugins()} active={activePlugin()} onNavigate={props.onNavigate} onLayout={track(PLUGINS_RAIL_ROW)} />
                </If>
              </If>
            }
          >
            <If when={BeforeRuntime && !props.collapsed && item().pagePath === "/settings"}>
              {BeforeRuntime?.({
                selectedEndpointItem: selectedEndpointItem(),
                currentPath: currentPath(),
                mobile: props.mobile,
                t,
              })}
            </If>
            <NavLink
              item={item()}
              collapsed={props.collapsed}
              mobile={props.mobile}
              onPress={() => props.onNavigate(item())}
              onLayout={track(item().id)}
              testID={item().plugin ? `${props.testPrefix ?? "nav"}-plugin-${item().plugin}` : `${props.testPrefix ?? "nav"}-${item().pagePath.slice(1)}`}
            />
          </If>
        )}
      </Each>
    </View>
  );
}

/**
 * The sidebar's right edge: drag it to fold or unfold the sidebar. A press on it (or Enter and
 * Space while it has the focus) toggles it, and the arrow keys fold (left) and unfold (right).
 */
function SidebarEdge() {
  const label = () => (sidebarCollapsed() ? t("sidebar_expand") : t("sidebar_collapse"));
  const pan = PanResponder.create({
    onStartShouldSetPanResponder: () => true,
    onMoveShouldSetPanResponder: () => true,
    onPanResponderGrant: () => startSidebarDrag(),
    onPanResponderMove: (_event, gesture) => moveSidebarDrag(gesture.dx),
    onPanResponderRelease: () => endSidebarDrag(),
    onPanResponderTerminate: () => endSidebarDrag(),
  });
  let unbind: (() => void) | null = null;
  const stopKeys = () => {
    unbind?.();
    unbind = null;
  };
  cleanup(() => {
    stopKeys();
    endSidebarDrag();
  });
  return (
    <View
      {...pan.panHandlers}
      role="adjustable"
      focusable
      accessibilityLabel={label()}
      testID="sidebar-edge"
      tooltip={<Tip text={label()} shortcut={shortcutLabel("frame.toggleSidebar")} placement="right" />}
      onFocus={() => {
        stopKeys();
        unbind = keymap.bind({
          left: () => setSidebarCollapsed(true),
          right: () => setSidebarCollapsed(false),
          enter: () => setSidebarCollapsed(!sidebarCollapsed()),
          space: () => setSidebarCollapsed(!sidebarCollapsed()),
        });
      }}
      onBlur={stopKeys}
      onPress={() => setSidebarCollapsed(!sidebarCollapsed())}
      class="group absolute bottom-0 right-0 top-0 w-1.5 flex-row items-center justify-center"
      style={{ cursor: "col-resize" }}
    >
      {/* The workbench's pill, upright (the chat's canvas pane has the same: canvasPaneWidth.tsx):
          shown only on hover, focus and while dragged. */}
      <View
        class={`h-9 w-1 rounded-full transition-colors duration-160 group-hover:bg-foreground/50 group-focus:bg-foreground/50 ${sidebarDragWidth() !== null ? "bg-foreground/50" : ""}`}
        testID="sidebar-handle"
      />
    </View>
  );
}

/** A navigation row's height in the sidebar (NavLink's `min-h-[42px]`). */
const NAV_ROW = 42;
/** The agent switcher's trigger's height (AgentSwitcher's `h-14`), the top of the sidebar its tint covers. */
const SWITCHER_TRIGGER = 56;

export function Sidebar() {
  const { personaProfileImageURL, personaName } = usePersonaSummary();
  const BottomLeft = uiSlots["sidebar.bottom_left"];
  const collapsed = () => sidebarShowsCollapsed();
  // The page's row's band is drawn with the sidebar's edge (design/ui-refresh.html §2), so it runs
  // right up to the edge and flares into it: placed at the row's centre in the list, moved by where
  // the list sits in the sidebar and how far it has scrolled; none while the row is out of sight.
  const rowCenter = signal<number | null>(null);
  const listTop = signal(0);
  const listHeight = signal(0);
  const scrollY = signal(0);
  // The switcher's hover and open tint, which the edge's drawing carries on outside its top bend.
  const switcherLit = signal(false);
  const edgeCenter = () => {
    const row = rowCenter();
    if (row === null) return null;
    const y = row - scrollY();
    return y < 0 || y > listHeight() ? null : listTop() + y;
  };
  return (
    <View
      class="relative z-10 select-none"
      style={{ width: sidebarWidth() }}
      accessibilityLabel={t("mobile_nav")}
      testID="sidebar"
    >
      {/* The sidebar's fill, its right edge and the active row's band are one drawing, so the band
          reaches the edge and flares into it. The edge bends into the window's top and bottom
          around the page's outermost corners (the card radius), which the drawing reaches over:
          the page reads as a rounded sheet beside the sidebar (docs/console/corners.md, rule 4).
          The drawing is as wide as the sidebar gets and hangs on its right side, so a fold moves
          it with the edge and never resizes it (BandEdge `span`, which places it). */}
      <BandEdge
        center={edgeCenter}
        band={{ size: NAV_ROW, color: String(token("mainnav-selection")) }}
        fill={String(token("mainnav"))}
        line={String(token("mainnav-line"))}
        overhang={RADIUS.card}
        corner={RADIUS.card}
        span={SIDEBAR_WIDTH}
        cap={{ size: SWITCHER_TRIGGER, color: String(token("mainnav-hover")), lit: switcherLit }}
        testID="sidebar-edge-drawing"
      />
      {/* Where the band is (its centre), for tests: the drawing itself says nothing of it. */}
      <If when={edgeCenter() !== null}>
        <View
          accessibilityElementsHidden
          testID="sidebar-band-center"
          class="absolute left-0 h-px w-px"
          style={{ top: edgeCenter() ?? 0, pointerEvents: "none" }}
        />
      </If>
      <AgentSwitcher
        items={endpointItems()}
        selectedItem={selectedEndpointItem()}
        selectedProfileImage={personaProfileImageURL() || selectedEndpointItem()?.image || defaultEndpointProfileImage}
        selectedName={personaName() || selectedEndpointItem()?.title || t("endpoint_placeholder")}
        placeholder={t("endpoint_placeholder")}
        compact={collapsed()}
        onChange={(item) => switchEndpoint(item.value)}
        onOverview={goOverview}
        onLit={(lit) => switcherLit.set(lit)}
      />
      <View
        class="flex-1"
        onLayout={({ bounds }) => {
          listTop.set(bounds.origin.y);
          listHeight.set(bounds.size.height);
        }}
      >
        <EdgeScroll
          class="flex-1"
          onScroll={(event) => scrollY.set(event.offset.y)}
          // The edge's drawing follows the list (the band): told of every frame's scroll.
          scrollEventThrottle={16}
          testID="sidebar-list"
        >
          <NavList
            items={navItems()}
            plugins={pluginNavItems()}
            collapsed={collapsed()}
            onNavigate={(item) => goTo(item)}
            onActiveCenter={(y) => rowCenter.set(y)}
            noHighlight
          />
        </EdgeScroll>
      </View>
      <If when={BottomLeft && !collapsed()}>
        <View class="p-3">
          {BottomLeft?.({ selectedEndpointItem: selectedEndpointItem(), currentPath: currentPath(), t })}
        </View>
      </If>
      <SidebarEdge />
    </View>
  );
}
