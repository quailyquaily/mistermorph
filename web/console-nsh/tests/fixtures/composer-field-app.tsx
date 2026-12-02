// A test entry for tests/chat-composer-field.test.tsx: the composer's frame and field row as
// ChatComposer lays them out (composerFrameClass, composerRowClass, composerFieldBox, the hidden
// copy of ComposerMeasure and followComposerLayout, expanded while the field has the focus), a 38pt
// add button, the field and the actions, with the frames, boxes, row mode and the field's own
// measured text height (what it shows, at the width it has) read out as text, and how many of its
// layout commits followComposerLayout eased, and what the live row's frames were as it did (what it
// eased from). A second row is read-only, as a disabled composer is; a
// third has wider actions, as with the model picker and voice input. Each row has a placeholder in its slot (ComposerFieldSlot.tsx), long ones
// in English, Japanese and Chinese, and the last row none; the placeholder's frame and laid-out
// lines are read out too. `<row>-field` is the slot's frame in the row (the field's place),
// `<row>-input-box` the input's in the slot.
import type { Bounds, InputRef } from "nsh";
import { effect, Keyboard, LayoutAnimation, mount, signal, Text, token, untracked, View, windowSize } from "nsh";
import { Input } from "nsh/base";
import { COMPOSER_LINE_HEIGHT, composerActionsClass, composerFieldBox, composerFrameClass, composerHeldBox, composerHeldShape, composerLeadClass, composerRowClass } from "../../components/chat/composerField";
import { COMPOSER_INPUT_CLASS, ComposerFieldSlot, composerPlaceholderShown } from "../../components/chat/ComposerFieldSlot";
import { ComposerMeasure, INITIAL_MEASURES } from "../../components/chat/ComposerMeasure";
import { followComposerLayout, ONE_ROW, type ComposerHold, type ComposerLayout } from "../../components/chat/composerRows";
import { PLACEHOLDERS } from "./composerPlaceholders";

type Frame = { x: number; y: number; w: number; h: number };

const report = signal<Record<string, unknown>>({});

function put(name: string, value: unknown) {
  report.update((all) => ({ ...all, [name]: value }));
}

function track(name: string) {
  return (event: { bounds: Bounds }) => {
    const { origin, size } = event.bounds;
    put(name, { x: origin.x, y: origin.y, w: size.width, h: size.height } satisfies Frame);
  };
}

const LONG = "A draft put in at once, long enough to take more than two lines above the controls on any window this test opens. ";

export const PUT = {
  long: LONG.repeat(3),
  short: "hi",
  lines: "one\ntwo",
  // The long draft with as much again pasted after it: taller.
  longer: LONG.repeat(6),
};

// Every commit followComposerLayout eases, counted (only the live row is edited while it is read).
const ease = LayoutAnimation.configureNext;
(LayoutAnimation as { configureNext: unknown }).configureNext = (...args: Parameters<typeof ease>) => {
  put("eased", ((untracked(report).eased as number | undefined) ?? 0) + 1);
  const { "live-shell": shell, "live-field": field, "live-add": add, "live-actions": actions } = untracked(report);
  put("easedFrom", { shell, field, add, actions });
  return ease.apply(LayoutAnimation, args);
};

function FieldRow(props: { name: keyof typeof PLACEHOLDERS; readonly?: boolean; tools?: boolean }) {
  let field: InputRef | undefined;
  const value = signal("");
  const measures = signal(INITIAL_MEASURES);
  // Measures delivered this many milliseconds late, as a platform slower to report would.
  const late = signal(0);
  // The hidden copy's width.
  const copyWidth = signal(0);
  const focused = signal(false);
  // What the field reports for its own text, at the width it has.
  const shown = signal(COMPOSER_LINE_HEIGHT);
  // The field's laid-out width, as drawn.
  const fieldWidth = signal(0);
  const layout = signal<ComposerLayout>(ONE_ROW);
  const held = signal<ComposerHold | null>(null);
  const heldShape = () => (held() ? composerHeldShape(held()!) : null);
  followComposerLayout(layout, value, measures, undefined, focused, held);
  const multi = () => layout().rows === "two";
  const box = () => (held() ? composerHeldBox(held()!) : composerFieldBox(multi(), layout().height));
  // How many times the layout changed (the rows, the field's height or its laid-out width; not the
  // shape the rows are held in before they ease), read once a display frame as it is drawn: the hidden copy reports within a layout, and only the
  // layout it leaves is drawn.
  const visible = () => `${layout().rows} ${composerFieldBox(multi(), layout().height).height.toFixed(1)} ${fieldWidth().toFixed(1)}`;
  const drawn = signal({ changes: 0, history: [] as string[], key: "" });
  let looking = false;
  effect(() => {
    visible();
    if (looking) return;
    looking = true;
    requestAnimationFrame(() => {
      looking = false;
      const key = untracked(visible);
      const last = untracked(drawn);
      if (key === last.key) return;
      drawn.set(last.key ? { changes: last.changes + 1, history: [...last.history, key].slice(-4), key } : { ...last, key });
    });
  });
  effect(() =>
    put(`${props.name}-state`, {
      value: value(),
      rows: layout().rows,
      held: held(),
      multi: multi(),
      height: layout().height,
      measures: measures(),
      copyWidth: copyWidth(),
      focused: focused(),
      late: late(),
      shown: shown(),
      box: box(),
      changes: drawn().changes,
      history: drawn().history.join(" | "),
    }),
  );
  const control = (part: string) => <View class="size-[38px] rounded-(--radius) border border-line-soft" onLayout={track(`${props.name}-${part}`)} />;
  const actions = () => (
    <View class={composerActionsClass(multi(), held())} onLayout={track(`${props.name}-actions`)}>
      <If when={props.tools}>
        <View class="h-8 w-[90px] rounded-(--radius) border border-line-soft" />
      </If>
      {control("send")}
    </View>
  );
  return (
    <View class="gap-1">
      {/* lib/shell's isMobile (980pt), without the app's frame and stores. */}
      <View class={composerFrameClass(windowSize().width <= 980)} onLayout={track(`${props.name}-shell`)}>
        <View class={composerRowClass(multi())} style={heldShape() ? { height: heldShape()!.height } : undefined} onLayout={track(`${props.name}-row`)}>
          <ComposerMeasure
            text={value()}
            onWidth={(width) => copyWidth.set(width)}
            onMeasure={(next) => (untracked(late) ? setTimeout(() => measures.set(next), untracked(late)) : measures.set(next))}
          />
          {/* As ChatComposer: the add button's view is the first in the row in both layouts. */}
          <View class={composerLeadClass(multi())} onLayout={track(`${props.name}-add`)}>
            {control("lead-add")}
          </View>
          <ComposerFieldSlot
            rows={layout().rows}
            placeholder={PLACEHOLDERS[props.name]}
            shown={composerPlaceholderShown(PLACEHOLDERS[props.name], value(), false)}
            lineTop={box().paddingTop}
            held={heldShape()}
            onLayout={(bounds) => {
              fieldWidth.set(bounds.size.width);
              track(`${props.name}-field`)({ bounds });
            }}
            onPlaceholderLayout={(bounds) => track(`${props.name}-placeholder`)({ bounds })}
            onPlaceholderTextLayout={(lines) => put(`${props.name}-placeholder-lines`, lines.map((line) => ({ text: line.text, w: line.bounds.size.width })))}
            testID={`${props.name}-placeholder`}
          >
            <Input
              ref={field}
              value={value()}
              multiline
              readonly={props.readonly}
              placeholder={PLACEHOLDERS[props.name]}
              accessibilityLabel={PLACEHOLDERS[props.name]}
              testID={`${props.name}-input`}
              onFocus={() => focused.set(true)}
              onBlur={() => focused.set(false)}
              onChange={({ value: next }) => value.set(next)}
              onContentSizeChange={({ size }) => shown.set(Math.ceil(size.height))}
              onLayout={track(`${props.name}-input-box`)}
              class={COMPOSER_INPUT_CLASS}
              style={box()}
            />
          </ComposerFieldSlot>
          {actions()}
        </View>
      </View>
      {/* Drafts put in at once, as history, a topic switch or a restored draft does; cleared and
          retyped before the copy could measure the empty field; late measures on and off; the field
          focused, and left. A toolbar's presses (focusable={false}): since nsh 0.7 any other press
          ends the field's editing on the desktops and the web, which these stand in for no user's. */}
      <If when={props.name === "live"}>
        <View class="flex-row flex-wrap gap-2" focusable={false}>
          {Object.entries(PUT).map(([key, text]) => (
            <View class="px-2 py-1" testID={`${props.name}-put-${key}`} onPress={() => value.set(text)}>
              <Text>{key}</Text>
            </View>
          ))}
          <View
            class="px-2 py-1"
            testID={`${props.name}-retype`}
            onPress={() => {
              value.set("");
              setTimeout(() => value.set(PUT.short), 30);
            }}
          >
            <Text>retype</Text>
          </View>
          <View class="px-2 py-1" testID={`${props.name}-late`} onPress={() => late.set(untracked(late) ? 0 : 60)}>
            <Text>late</Text>
          </View>
          <View class="px-2 py-1" testID={`${props.name}-focus`} onPress={() => field?.focus()}>
            <Text>focus</Text>
          </View>
          <View class="px-2 py-1" testID={`${props.name}-blur`} onPress={() => Keyboard.dismiss()}>
            <Text>blur</Text>
          </View>
        </View>
      </If>
    </View>
  );
}

// The theme's colours the frame is drawn in, for the test's contrast check.
put("tokens", Object.fromEntries(["background", "field", "line", "input", "muted-foreground"].map((name) => [name, String(token(name as "line"))])));

mount(() => (
  <View class="gap-3 bg-paper p-4">
    <FieldRow name="live" />
    <FieldRow name="readonly" readonly />
    <FieldRow name="tools" tools />
    <FieldRow name="bare" />
    <Text>{JSON.stringify(report())}</Text>
  </View>
));
