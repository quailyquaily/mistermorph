// A test entry for tests/dialog-keyboard.test.tsx: a dialog with a text field at the end of its
// body (Modal: rows, the field, a footer of actions) and a short one with a field (MessageDialog),
// each opened by a button on the page. A software keyboard is stood in for the one headless
// engines do not draw (`standInKeyboard`): focusing a field brings it up a moment later, as a real
// one comes up after the focus, `host.params.keyboard` tall over the window's foot with the layers
// scrolled `host.params.pan` down (a browser's pan); the host message `morph.test.keyboard`
// (`{ up: false }`) takes it away with the field still focused (a press on the page would reach
// the dialog's scrim on most platforms), and `morph.test.close` closes the dialog and takes it away.
// What the test reads of the dialogs' panels (`<name>.panel`, their frames in the layer) and
// whether the stand-in keyboard is up (`keyboard`) is put beside them as JSON; the field and the
// footer are read with `app.layout`. With `host.params.framed` (a browser: tests/fixtures/framedPage.ts)
// nothing is stood in: the keyboard shrinks and pans the visual viewport of the page the app's
// hidden frame is in, as a real one does, and the layers read it there.
import { framedPage } from "./framedPage";
import { host, mount, signal, Text, View } from "nsh";
import { Button, MessageDialog, Modal, standInKeyboard, TextField, watchDialogs } from "../../components/ui";

const params = host.params as { keyboard?: number; pan?: number; rows?: number };
const KEYBOARD = params.keyboard ?? 300;
const PAN = params.pan ?? 0;
const ROWS = params.rows ?? 10;

const report = signal<Record<string, unknown>>({});
const put = (key: string, value: unknown) => report.update((all) => ({ ...all, [key]: value }));
const round = (n: number) => Math.round(n * 1000) / 1000;

watchDialogs((name) => ({
  layout: (bounds) => put(`${name}.panel`, { x: round(bounds.origin.x), y: round(bounds.origin.y), w: round(bounds.size.width), h: round(bounds.size.height) }),
}));

const which = signal<"modal" | "message" | null>(null);
const name = signal("");
const standIn = (up: boolean) => {
  if (framedPage) framedPage.move(up ? framedPage.innerHeight - KEYBOARD - PAN : framedPage.innerHeight, up ? PAN : 0);
  else standInKeyboard(up ? KEYBOARD : null, PAN);
  put("keyboard", up);
};
const keyboardUp = () => setTimeout(() => standIn(true), 60);
const keyboardDown = () => standIn(false);
const closeAll = () => {
  which.set(null);
  keyboardDown();
};
host.on("morph.test.keyboard", (data: unknown) => standIn(!!(data as { up?: boolean } | null)?.up));
host.on("morph.test.close", closeAll);

function Page() {
  const close = closeAll;
  return (
    <View class="flex-1 gap-1 bg-paper p-2">
      <View class="flex-row flex-wrap gap-1">
        <Button size="xs" label="open modal" onPress={() => which.set("modal")} testID="open-modal" />
        <Button size="xs" label="open message" onPress={() => which.set("message")} testID="open-message" />
      </View>
      <Modal
        open={which() === "modal"}
        onClose={close}
        title="Rename"
        testID="modal"
        footer={
          <>
            <Button variant="outlined" label="Cancel" onPress={close} testID="modal-cancel" />
            <Button variant="primary" label="Save" onPress={close} testID="modal-save" />
          </>
        }
      >
        <Each of={Array.from({ length: ROWS }, (_, i) => i)} key={(i) => i}>
          {(i) => <Text class="h-10 text-sm">{`Row ${i()}`}</Text>}
        </Each>
        <TextField label="Name" value={name()} onChange={(value) => name.set(value)} onFocus={keyboardUp} testID="field" hint="A new name" />
      </Modal>
      <MessageDialog
        open={which() === "message"}
        onClose={close}
        title="Rename it?"
        text="Give it a new name."
        testID="message"
        actions={[
          { id: "cancel", label: "Cancel", onPress: close },
          { id: "ok", label: "Rename", variant: "primary", onPress: close },
        ]}
      >
        <TextField class="mb-6" value={name()} onChange={(value) => name.set(value)} onFocus={keyboardUp} testID="message-field" accessibilityLabel="New name" />
      </MessageDialog>
      <Text class="text-[6px]">{JSON.stringify(report())}</Text>
    </View>
  );
}

mount(() => <Page />);
