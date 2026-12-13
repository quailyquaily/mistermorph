// The floating notice stack alone (NoticeHost in components/ui.tsx, fed by lib/core/notices.js), for
// tests/notices.test.tsx. A test looks at the app only once its animations have ended, so when a
// notice leaves the screen is noted here: the stack's height each time it changes, with the time on
// the app's clock since the notices were pushed; and, of each line, how far it is from its place at
// every frame it glides (a glide is a transform, which no frame the layout gives tells).
import { type AnimatedValue, cleanup, mount, signal, Text, View } from "nsh";
import { NoticeHost } from "../../components/ui";
import { dismissNotice, pushNotice } from "../../lib/core/notices.js";

const log = signal<{ at: number; height: number }[]>([]);
const glides = signal<{ at: number; text: string; shift: number }[]>([]);
/** What the stack stands above at the bottom of a window (the page's composer), and how far up it is each time that changes. */
const foot = signal(0);
const places = signal<{ at: number; up: number }[]>([]);
let start = 0;

/** Notes `shift` at each frame it is not 0, and the first one it is 0 again, while the line is there. */
function watch(item: { text: string }, shift: AnimatedValue) {
  let last = 0;
  let gone = false;
  cleanup(() => {
    gone = true;
  });
  const look = async () => {
    const now = await shift.getValue();
    if (gone) return;
    if (now !== 0 || last !== 0) glides.set([...glides(), { at: Date.now() - start, text: item.text, shift: now }]);
    last = now;
    requestAnimationFrame(look);
  };
  requestAnimationFrame(look);
}

function Act(props: { id: string; run: () => void }) {
  const press = () => {
    start = Date.now();
    log.set([]);
    glides.set([]);
    places.set([]);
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

/** One between two that stay: it leaves at 1000 ms. */
function between() {
  pushNotice({ type: "error", text: "Above", timeout: 0 });
  pushNotice({ type: "warning", text: "Leaves", timeout: 1000 });
  pushNotice({ type: "success", text: "Below", timeout: 0 });
}

/** A second one at 1000 ms. */
function joins() {
  pushNotice({ type: "error", text: "First", timeout: 0 });
  setTimeout(() => pushNotice({ type: "warning", text: "Second", timeout: 0 }), 1000);
}

/** Two under one that stays, the second gone while the first one's glide is on its way. */
function twice() {
  pushNotice({ type: "error", text: "Stays", timeout: 0 });
  pushNotice({ type: "warning", text: "Leaves", timeout: 1000 });
  pushNotice({ type: "info", text: "Leaves next", timeout: 1060 });
}

/** An error over a tall composer, both gone at 1000 ms, the composer first (as with their page). */
function closed() {
  foot.set(120);
  pushNotice({ id: "page-error", type: "error", text: "Not sent", timeout: 0 });
  setTimeout(() => {
    foot.set(0);
    dismissNotice("page-error");
  }, 1000);
}

mount(() => (
  <View class="flex-1 bg-paper">
    <Act id="stack" run={stack} />
    <Act id="page-error" run={pageError} />
    <Act id="between" run={between} />
    <Act id="joins" run={joins} />
    <Act id="twice" run={twice} />
    <Act id="closed" run={closed} />
    <Text>{JSON.stringify(log())}</Text>
    <View
      onLayout={({ bounds: { size } }) => {
        // On a phone's width the notes above wrap, which moves the stack and changes nothing of it.
        if (log().at(-1)?.height !== size.height) log.set([...log(), { at: Date.now() - start, height: size.height }]);
      }}
    >
      <NoticeHost
        class="relative"
        foot={foot()}
        onLine={watch}
        onLayout={({ bounds: { origin } }) => {
          if (places().at(-1)?.up !== -origin.y) places.set([...places(), { at: Date.now() - start, up: -origin.y }]);
        }}
      />
    </View>
    {/* Out of the way of the stack, whose place it would change as it grows. */}
    <View class="absolute bottom-0 left-0">
      <Text>{`glides ${JSON.stringify(glides())}`}</Text>
      <Text>{`places ${JSON.stringify(places())}`}</Text>
    </View>
  </View>
));
