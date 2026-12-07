// A test entry for tests/web/page-keyboard.test.tsx, in a real browser: where the app reads the
// software keyboard (lib/softKeyboard.ts). nsh's web runtime runs the app in a hidden frame of the
// page; what the app's own window and the page's tell, and `keyboardCover()`, are put on the page
// as JSON. "keyboard up" shrinks the page's visual viewport by 300 and fires its "resize", as a
// phone's browser does under its keyboard (a desktop Chrome draws none); "keyboard down" puts it back.
import { mount, platform, signal, Text, View } from "nsh";
import { Button } from "../../components/ui";
import { keyboardCover, pageWindow } from "../../lib/softKeyboard";

type Page = { innerHeight: number; visualViewport: EventTarget & { height: number }; Event: typeof Event };
const page = pageWindow() as unknown as Page;
const own = globalThis as unknown as { innerHeight?: number };
const moved = signal(0);

function keyboard(height: number) {
  const vv = page.visualViewport;
  if (height > 0) {
    const shown = page.innerHeight - height;
    Object.defineProperty(vv, "height", { configurable: true, get: () => shown });
  } else {
    delete (vv as { height?: number }).height;
  }
  vv.dispatchEvent(new page.Event("resize"));
  moved.update((n) => n + 1);
}

function Report() {
  const state = () => ({
    os: platform.os,
    framed: (page as unknown) !== (globalThis as unknown),
    ownHeight: own.innerHeight ?? 0,
    pageHeight: page.innerHeight ?? 0,
    moved: moved(),
    cover: keyboardCover(),
  });
  return <Text class="text-[6px]">{`state=${JSON.stringify(state())}`}</Text>;
}

mount(() => (
  <View class="flex-1 gap-1 bg-paper p-2">
    <Button size="xs" label="keyboard up" onPress={() => keyboard(300)} testID="up" />
    <Button size="xs" label="keyboard down" onPress={() => keyboard(0)} testID="down" />
    <Report />
  </View>
));
