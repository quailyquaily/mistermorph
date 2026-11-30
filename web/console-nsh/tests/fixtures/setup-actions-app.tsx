// A Setup step's last row (pages/setup/SetupPage.tsx StageActions) as each kind of step has it, in
// boxes as wide as the card leaves it on a desktop and on 390, 360 and 320pt phones, at each font
// size. Every box reports where its buttons lie: `<kind> <width> <part>=x,y,w,h`.
import { mount, signal, Text, View } from "nsh";
import { StageActions } from "../../pages/setup/SetupPage";
import { Button } from "../../components/ui";
import { fontSizeState } from "../../lib/stores/index.js";

/** The card's padding and its form's, on a phone (16 + 12 + 8 each side) and a desktop. */
const WIDTHS = [568, 390 - 74, 360 - 74, 320 - 74];
const KINDS = {
  middle: { showPrevious: () => true, inOverviewEdit: () => false },
  first: { showPrevious: () => false, inOverviewEdit: () => false },
  edit: { showPrevious: () => false, inOverviewEdit: () => true },
};
const idle = signal(false);
const frames = signal<Record<string, string>>({});

mount(() => (
  <View class="gap-3 bg-paper p-2">
    <Button label={`level ${fontSizeState.level}`} onPress={() => fontSizeState.setLevel(5)} testID="largest" />
    <Each of={Object.keys(KINDS) as (keyof typeof KINDS)[]} key={(kind) => kind}>
      {(kind) => (
        <Each of={WIDTHS} key={(width) => width}>
          {(width) => (
            <View style={{ width: width() }} testID={`${kind()}-${width()}`}>
              <StageActions
                s={{ ...KINDS[kind()], loading: idle, saving: idle, goPrevious: () => {} }}
                disabled={false}
                onPress={() => {}}
                onPartLayout={(part, f) =>
                  frames.update((all) => ({ ...all, [`${kind()} ${width()} ${part}`]: [f.x, f.y, f.w, f.h].map((v) => Math.round(v * 10) / 10).join(",") }))
                }
              />
            </View>
          )}
        </Each>
      )}
    </Each>
    <Text testID="frames">{Object.entries(frames()).map(([name, frame]) => `${name}=${frame}`).join(";")}</Text>
  </View>
));
