// Gallery demos: the navigation's and the frame's parts (components/frame) and the Contacts page's
// cards (pages/contacts), with stand-in agents, pages and people. Choosing an agent or a page here
// only notes the action: nothing navigates and no agent is selected.
import { Image, signal, Text, token, View } from "nsh";
import { AgentSwitcher } from "../../../components/frame/AgentSwitcher";
import { PhoneBar, PhoneBarIsland } from "../../../components/frame/phoneBar";
import { BackButton, Icon } from "../../../components/ui";
import defaultEndpointProfileImage from "../../../assets/images/app_logo_current.svg";
import type { EndpointItem } from "../../../lib/shell";
import { KindProfileImage } from "../../contacts/ContactCard";
import { Accordion } from "../../../components/shared/Accordion";
import { CAPSULE_COMPACT_SIZE, CapsuleButton, capsuleButtonLook, CapsuleNav, CapsuleToolbar, capsuleToolbarSize } from "../../../components/shared/CapsuleBar";
import { type HeadTab, HeadTabs, HeadTabsRule, headTabsSagCenter } from "../../../components/shared/HeadTabs";
import { Fader } from "../../../components/shared/Fader";
import { ToolbarPill, ToolbarPillToggle } from "../../../components/shared/ToolbarPill";
import { SettingPercent } from "../../../components/settings/SettingFields";
import { Slider } from "nsh/base";
import { act, Col, type DemoMap, LONG_TEXT, Row, t, useFlag, V } from "../demo";

type HeadView = "list" | "calendar" | "flow";
const HEAD_VIEWS: HeadTab<HeadView>[] = [
  { id: "list", icon: "PhListBullets", label: "List" },
  { id: "calendar", icon: "PhCalendarBlank", label: "Calendar" },
  { id: "flow", icon: "PhGitFork", label: "Flow" },
];

const AGENTS: EndpointItem[] = [
  { id: "ep_alpha", value: "ep_alpha", title: "Morph", image: defaultEndpointProfileImage, connected: true },
  { id: "ep_beta", value: "ep_beta", title: "Atlas", image: defaultEndpointProfileImage, connected: true },
  { id: "ep_long", value: "ep_long", title: LONG_TEXT, image: defaultEndpointProfileImage, connected: true },
  { id: "ep_off", value: "ep_off", title: "Sleepy", image: defaultEndpointProfileImage, connected: false },
];

function SwitcherDemo() {
  const selected = signal("ep_alpha");
  const current = () => AGENTS.find((item) => item.value === selected()) ?? null;
  const choose = (value: string) => {
    selected.set(value);
    act("AgentSwitcher", value);
  };
  return (
    <Row>
      <V s="default" class="w-56">
        <View class="relative rounded-(--radius) border border-line-faint bg-nav">
          <AgentSwitcher items={AGENTS} selectedItem={current()} selectedName={current()?.title} onChange={(item) => choose(item.value)} onOverview={() => act("AgentSwitcher", "overview")} />
        </View>
        <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="uig-agent-echo">{t("uig_fixture_echo", { value: selected() })}</Text>
      </V>
      <V l="compact" class="w-16">
        <View class="relative rounded-(--radius) border border-line-faint bg-nav">
          <AgentSwitcher compact items={AGENTS} selectedItem={current()} onChange={(item) => choose(item.value)} onOverview={() => act("AgentSwitcher", "overview")} />
        </View>
      </V>
      <V s="empty" class="w-56">
        <View class="relative rounded-(--radius) border border-line-faint bg-nav">
          <AgentSwitcher items={[]} selectedItem={null} placeholder={t("endpoint_placeholder")} />
        </View>
      </V>
    </Row>
  );
}

const PEOPLE = [
  { contact_id: "tg:1001", kind: "human", status: "active", nickname: "Ada Lovelace", channel: "telegram", tg_username: "ada" },
  { contact_id: "slack:T1:U2", kind: "human", status: "inactive", nickname: LONG_TEXT, channel: "slack" },
  { contact_id: "agent:atlas", kind: "agent", status: "active", nickname: "Atlas", channel: "console" },
  { contact_id: "line:U3", kind: "human", status: "active", nickname: "夏目漱石", channel: "line" },
  { contact_id: "tg:1002", kind: "human", status: "active", channel: "telegram" },
];

export const FRAME_DEMOS: DemoMap = {
  AgentSwitcher: { render: () => <SwitcherDemo /> },
  KindProfileImage: {
    render: () => (
      <Row>
        <V l="human · 64 / 44" row><KindProfileImage item={PEOPLE[0]} size={64} /><KindProfileImage item={PEOPLE[0]} size={44} /></V>
        <V l="agent" row><KindProfileImage item={PEOPLE[2]} size={64} /></V>
        <V s="empty" l="unnamed" row><KindProfileImage item={PEOPLE[4]} size={64} /></V>
      </Row>
    ),
  },
  CapsuleNav: {
    render: () => {
      const page = signal("chat");
      // The phone's navigation: its pages with their captions, shown only in the expanded capsule.
      const slots = [
        { id: "chat", label: "Topics", caption: "Topics", icon: "PhChats" as const, testID: "uig-capsulenav-chat" },
        { id: "contacts", label: "Contacts", caption: "Contacts", icon: "PhUsers" as const, testID: "uig-capsulenav-contacts" },
        { id: "todo", label: "Jobs", caption: "Jobs", icon: "PhListChecks" as const, testID: "uig-capsulenav-todo" },
        { id: "more", label: "More", caption: "More", icon: "PhSquaresFour" as const, testID: "uig-capsulenav-more" },
      ];
      // A fifth slot, as the navigation has with the agent's: on the narrowest phone the slots share the room.
      const five = (prefix: string) => [
        ...slots.map((slot) => ({ ...slot, testID: slot.testID.replace("uig-capsulenav", prefix) })),
        { id: "settings", label: "Settings", caption: "Settings", icon: "PhGearSix" as const, testID: `${prefix}-settings` },
      ];
      const pick = (id: string) => {
        page.set(id);
        act("CapsuleNav", id);
      };
      // Each in a row of its own, so the capsule keeps its own width (a column would stretch it).
      return (
        <Row>
          <V l="compact · 390pt" row><CapsuleNav slots={slots} active={page()} onPress={pick} width={390} testID="uig-capsulenav" /></V>
          <V l="narrow · 320pt, five slots" row><CapsuleNav slots={five("uig-capsulenav-narrow")} active={page()} onPress={pick} width={320} testID="uig-capsulenav-narrow" /></V>
          <V l="expanded · 390pt" row>
            <CapsuleNav
              slots={slots.map((slot) => ({ ...slot, testID: slot.testID.replace("uig-capsulenav", "uig-capsulenav-expanded") }))}
              active={page()}
              onPress={pick}
              width={390}
              expansion={{ openness: 1, expanded: true, resizing: false }}
              testID="uig-capsulenav-expanded"
            />
          </V>
        </Row>
      );
    },
    wide: true,
  },
  CapsuleToolbar: {
    render: () => {
      const running = useFlag(false);
      const buttons = (compact: boolean, prefix: string) => (
        <>
          <CapsuleButton
            look={capsuleButtonLook(running.on() ? "danger" : "primary", running.on() ? "PhStop" : "PhPlay")}
            label={running.on() ? "Stop" : "Start"}
            size={capsuleToolbarSize(compact)}
            testID={`${prefix}-toggle`}
            onPress={() => {
              running.toggle();
              act("CapsuleToolbar", running.on() ? "start" : "stop");
            }}
          />
          <CapsuleButton look={capsuleButtonLook("quiet", "PhChat")} label="Open topic" size={capsuleToolbarSize(compact)} testID={`${prefix}-topic`} onPress={() => act("CapsuleToolbar", "topic")} />
        </>
      );
      // Each in a row of its own, so the capsule is as wide as its buttons (a column would stretch it).
      return (
        <Row>
          <V l="floating" row><CapsuleToolbar floating label="Sample toolbar" testID="uig-capsuletoolbar">{buttons(false, "uig-capsuletoolbar")}</CapsuleToolbar></V>
          <V l="floating · compact" row><CapsuleToolbar floating compact label="Sample toolbar" testID="uig-capsuletoolbar-fc">{buttons(true, "uig-capsuletoolbar-fc")}</CapsuleToolbar></V>
          <V l="set in · compact" row><CapsuleToolbar compact label="Sample toolbar" testID="uig-capsuletoolbar-c">{buttons(true, "uig-capsuletoolbar-c")}</CapsuleToolbar></V>
        </Row>
      );
    },
    wide: true,
  },
  CapsuleButton: {
    render: () => (
      <Col>
        <Each of={["primary", "danger", "quiet"] as const}>
          {(variant) => {
            const glyph = variant() === "primary" ? "PhPlay" : variant() === "danger" ? "PhStop" : "PhChat";
            return (
              <V l={variant()} row>
                <CapsuleButton look={capsuleButtonLook(variant(), glyph)} label={variant()} testID={`uig-capsulebutton-${variant()}`} onPress={() => act("CapsuleButton", variant())} />
                <CapsuleButton look={capsuleButtonLook(variant(), glyph, { busy: true })} label={`${variant()} busy`} busy testID={`uig-capsulebutton-${variant()}-busy`} />
                <CapsuleButton look={capsuleButtonLook(variant(), glyph, { disabled: true })} label={`${variant()} disabled`} disabled testID={`uig-capsulebutton-${variant()}-disabled`} />
                <CapsuleButton look={capsuleButtonLook(variant(), glyph)} label={`${variant()} compact`} size={CAPSULE_COMPACT_SIZE} testID={`uig-capsulebutton-${variant()}-compact`} onPress={() => act("CapsuleButton", variant())} />
              </V>
            );
          }}
        </Each>
      </Col>
    ),
  },
  ToolbarPill: {
    render: () => {
      // As the chat page's: two columns at the right, one open at a time.
      const open = signal<"" | "dashboard" | "panel">("dashboard");
      const press = (id: "dashboard" | "panel") => {
        open.set(open() === id ? "" : id);
        act("ToolbarPill", open() || "none");
      };
      const tab = signal<HeadView>("list");
      return (
        <Row>
          <V s="default" row>
            <ToolbarPill testID="uig-toolbarpill">
              <ToolbarPillToggle icon="PhSquaresFour" label="Dashboard" selected={open() === "dashboard"} onPress={() => press("dashboard")} testID="uig-toolbarpill-dashboard" />
              <ToolbarPillToggle icon="PhSidebarSimple" mirrored label="Workspace" selected={open() === "panel"} onPress={() => press("panel")} testID="uig-toolbarpill-panel" />
            </ToolbarPill>
          </V>
          <V l="one toggle" row>
            <ToolbarPill>
              <ToolbarPillToggle icon="PhSidebarSimple" mirrored label="Workspace" selected={open() === "panel"} onPress={() => press("panel")} />
            </ToolbarPill>
          </V>
          <V l="beside head tabs">
            {/* One height and one centre line: the pill is as tall as a tab's circle. */}
            <View class="w-72 flex-row items-center justify-between">
              <HeadTabs tabs={HEAD_VIEWS} value={tab()} onChange={(next) => tab.set(next)} name="uig-toolbarpill-tab" />
              <ToolbarPill>
                <ToolbarPillToggle icon="PhSquaresFour" label="Dashboard" selected={open() === "dashboard"} onPress={() => press("dashboard")} />
                <ToolbarPillToggle icon="PhSidebarSimple" mirrored label="Workspace" selected={open() === "panel"} onPress={() => press("panel")} />
              </ToolbarPill>
            </View>
          </V>
        </Row>
      );
    },
  },
  PhoneBar: {
    // The phone's floating page bar (design/floating-page-bar.md): its two forms, and Solo's island.
    render: () => (
      <Col>
        <V s="default" l="island">
          <View class="w-[390px] max-w-full bg-paper">
            <PhoneBar
              testID="uig-phonebar"
              back={<BackButton title={t("uig_fixture_back")} onPress={() => act("PhoneBar", "back")} />}
              island={
                <PhoneBarIsland
                  title={t("uig_fixture_title")}
                  note={t("uig_fixture_working")}
                  image={<Image class="size-9 overflow-hidden" src={defaultEndpointProfileImage} accessibilityElementsHidden />}
                  testID="uig-phonebar-island"
                />
              }
              actions={
                <ToolbarPill glass>
                  <ToolbarPillToggle icon="PhSidebarSimple" mirrored plain label="Workspace" selected={false} onPress={() => act("PhoneBar", "panel")} />
                </ToolbarPill>
              }
            />
          </View>
        </V>
        <V s="long" l="plain">
          <View class="w-[390px] max-w-full bg-paper">
            <PhoneBar back={<BackButton title={t("uig_fixture_back")} onPress={() => act("PhoneBar", "back")} />} title={LONG_TEXT} />
          </View>
        </V>
        <V l="island hugging its content · two toggles">
          <View class="w-[390px] max-w-full bg-paper">
            <PhoneBar
              island={<PhoneBarIsland title="Solo" large hug trailing={<Icon name="PhCaretDown" size={16} color="subtle" />} />}
              actions={
                <ToolbarPill glass>
                  <ToolbarPillToggle icon="PhSquaresFour" plain label="Dashboard" selected onPress={() => act("PhoneBar", "dashboard")} />
                  <ToolbarPillToggle icon="PhSidebarSimple" mirrored plain label="Workspace" selected={false} onPress={() => act("PhoneBar", "panel")} />
                </ToolbarPill>
              }
            />
          </View>
        </V>
      </Col>
    ),
    wide: true,
  },
  Fader: {
    render: () => {
      const ratio = signal("0.8");
      const level = signal(2);
      const LEVELS = ["Small", "Standard", "Large", "Larger", "Largest"];
      return (
        <Col class="max-w-xl">
          {/* A threshold: a 0–1 ratio (SettingPercent). */}
          <V s="default" l="a ratio"><SettingPercent value={ratio()} onChange={(value) => ratio.set(value)} label="Threshold" testID="uig-fader" /></V>
          <V l="at 0"><SettingPercent value="0" label="Threshold" /></V>
          <V l="no value"><SettingPercent value="" label="Threshold" /></V>
          <V s="disabled"><SettingPercent value="0.35" disabled label="Threshold" /></V>
          {/* Levels: the fill ends at the level's column, and the bar reads its name out. */}
          <V l="five levels">
            <Fader fraction={level() / LEVELS.length} readout={<Text class="text-sm text-(--text-sm) font-medium text-foreground">{`${level()} of ${LEVELS.length} — ${LEVELS[level() - 1]}`}</Text>}>
              <Slider
                value={level()}
                min={1}
                max={LEVELS.length}
                step={1}
                accessibilityLabel="Level"
                testID="uig-fader-levels"
                onChange={({ value }) => level.set(Array.isArray(value) ? value[0] : value)}
                trackClass="h-[38px] justify-center"
                indicatorClass="h-[38px] bg-transparent"
                rangeClass="bg-transparent"
                thumbClass="h-[38px] w-6 bg-transparent"
              />
            </Fader>
          </V>
        </Col>
      );
    },
  },
  Accordion: {
    render: () => {
      const open = signal<string[]>(["first", "second"]);
      const sections = [
        { id: "first", title: "First", count: "2" },
        { id: "second", title: LONG_TEXT, count: "3+" },
        { id: "third", title: "Third" },
      ];
      const Stack = (stackProps: { mobile?: boolean }) => (
        <Accordion
          sections={sections}
          open={open()}
          onChange={(next) => open.set(next)}
          content={(id) => <Text class="px-3 py-2 text-xs text-(--text-xs) text-muted-foreground">{t("uig_fixture_echo", { value: id })}</Text>}
          mobile={stackProps.mobile}
          testID={stackProps.mobile ? "uig-accordion-phone" : "uig-accordion"}
        />
      );
      return (
        <Row>
          <V s="default" class="w-64"><Stack /></V>
          <V l="mobile" class="w-64"><Stack mobile /></V>
        </Row>
      );
    },
  },
  HeadTabs: {
    render: () => {
      const view = signal<HeadView>("list");
      const index = () => HEAD_VIEWS.findIndex((tab) => tab.id === view());
      // A head as a page draws it: its row ends with the tabs, and its hairline dips under the current one.
      const Head = (headProps: { mobile: boolean }) => {
        const width = signal(0);
        return (
          <View
            class="relative z-10 w-64 flex-row items-center justify-end border-b border-transparent px-3"
            style={{ height: 57 }}
            onLayout={(event) => width.set(event.bounds.size.width)}
          >
            <HeadTabs tabs={HEAD_VIEWS} value={view()} onChange={(next) => view.set(next)} mobile={headProps.mobile} name={headProps.mobile ? "uig-headtab-phone" : "uig-headtab"} />
            <HeadTabsRule
              center={() => headTabsSagCenter(index(), headProps.mobile, { count: HEAD_VIEWS.length, width: width(), end: 12 })}
              color={String(token("line-soft"))}
            />
          </View>
        );
      };
      return (
        <Row>
          <V s="default"><Head mobile={false} /></V>
          <V l="mobile"><Head mobile /></V>
          <Text class="self-center text-xs text-(--text-xs) text-muted-foreground" testID="uig-headtabs-echo">{t("uig_fixture_echo", { value: view() })}</Text>
        </Row>
      );
    },
  },
};
