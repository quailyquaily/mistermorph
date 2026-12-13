// The floating notice stack alone (NoticeHost in components/ui.tsx, fed by lib/core/notices.js), for
// tests/notices.test.tsx. A test looks at the app only once its animations have ended, so when a
// notice leaves the screen is noted here: the stack's height each time it changes, with the time on
// the app's clock since the notices were pushed.
import { mount, signal, Text, View } from "nsh";
import { NoticeHost } from "../../components/ui";
import { dismissNotice, pushNotice } from "../../lib/core/notices.js";

const log = signal<{ at: number; height: number }[]>([]);
let start = 0;

function Act(props: { id: string; run: () => void }) {
  const press = () => {
    start = Date.now();
    log.set([]);
    props.run();
  };
  return <View role="button" testID={props.id} onPress={press}><Text>{props.id}</Text></View>;
}

/** One that leaves at 1000 ms, two at 1100 ms while the first is still going, and one that stays. */
function stack() {
  pushNotice({ type: "error", text: "Leaves first", timeout: 1000 });
  pushNotice({ type: "warning", text: "Leaves second", timeout: 1100 });
  pushNotice({ type: "info", text: "Leaves second too", timeout: 1100 });
  pushNotice({ type: "success", text: "Stays", timeout: 0 });
}

/** A page's error, cleared at 1000 ms and back, by its id, at 1100 ms. */
function pageError() {
  const push = (text: string) => pushNotice({ id: "page-error", type: "error", text, timeout: 0 });
  push("The first failure");
  setTimeout(() => dismissNotice("page-error"), 1000);
  setTimeout(() => push("The second failure"), 1100);
}

mount(() => (
  <View class="flex-1 bg-paper">
    <Act id="stack" run={stack} />
    <Act id="page-error" run={pageError} />
    <Text>{JSON.stringify(log())}</Text>
    <View
      onLayout={({ bounds }) => log.set([...log(), { at: Date.now() - start, height: bounds.size.height }])}
    >
      <NoticeHost class="relative" />
    </View>
  </View>
));
