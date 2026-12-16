// A test entry for tests/bar-shadows.test.tsx: the phone's floating bars over an empty page, as the
// pages draw them: the page bar (the back circle, the middle island and the actions pill), a
// toolbar's capsule and the bottom navigation. Read out as JSON: the shadow an island draws with
// on this platform, the capsule's, and the presses each control got.
import { mount, signal, Text, View } from "nsh";
import { elev1, elev2, elev3, elevPress } from "../../components/elevation";
import { MobileBottomMenus, MobileBottomNav } from "../../components/frame/MobileBottomNav";
import { barShadow } from "../../components/frame/mobileBar";
import { islandStyle, PhoneBar, PhoneBarIsland } from "../../components/frame/phoneBar";
import { CapsuleButton, capsuleButtonLook, CapsuleToolbar } from "../../components/shared/CapsuleBar";
import { ToolbarPill, ToolbarPillButton } from "../../components/shared/ToolbarPill";
import { BackButton, MENU_POPUP_STYLE } from "../../components/ui";

const presses = signal<string[]>([]);
const press = (name: string) => presses.update((all) => [...all, name]);

mount(() => (
  <View class="relative flex-1 bg-paper">
    <PhoneBar
      back={<BackButton title="Back" testID="bars-back" onPress={() => press("back")} />}
      island={<PhoneBarIsland title="Topic" testID="bars-island" />}
      actions={
        <ToolbarPill glass testID="bars-pill">
          <ToolbarPillButton icon="PhSidebarSimple" label="Workspace" testID="bars-panel" onPress={() => press("panel")} />
        </ToolbarPill>
      }
    />
    <View class="items-center p-6">
      <CapsuleToolbar floating label="Job" testID="bars-toolbar">
        <CapsuleButton testID="bars-start" look={capsuleButtonLook("primary", "PhPlay")} label="Start" onPress={() => press("start")} />
      </CapsuleToolbar>
    </View>
    <Text>
      {JSON.stringify({
        island: islandStyle().boxShadow ?? null,
        bar: barShadow(),
        e1: elev1(),
        e2: elev2(),
        e3: elev3(),
        press0: elevPress(0),
        pressHalf: elevPress(0.5),
        press1: elevPress(1),
        menu: MENU_POPUP_STYLE.boxShadow,
        presses: presses(),
      })}
    </Text>
    <MobileBottomMenus />
    <MobileBottomNav />
  </View>
));
