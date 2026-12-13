// A test entry for tests/voice-conversation-composer.test.tsx: the composer's last button's glyph
// alone (ChatComposer's SendTalkGlyph), turned by `turn`, with its shape (0 the plane, 1 the
// waveform) at each frame since the last turn read out as text.
import { mount, signal, Text, View } from "nsh";
import { SendTalkGlyph } from "../../components/chat/ChatComposer";

const wave = signal(false);
const shapes = signal<number[]>([]);
let read: () => Promise<number> = async () => 0;
let turns = 0;

function turn() {
  const mine = ++turns;
  shapes.set([]);
  wave.update((on) => !on);
  const sample = async () => {
    const shape = await read();
    if (mine !== turns) return;
    shapes.update((all) => [...all, Math.round(shape * 1000) / 1000]);
    requestAnimationFrame(() => void sample());
  };
  requestAnimationFrame(() => void sample());
}

mount(() => (
  <View class="flex-1 gap-2 bg-paper p-4">
    <View class="px-2 py-1" testID="turn" onPress={turn}>
      <Text>turn</Text>
    </View>
    <SendTalkGlyph wave={wave()} tone={wave() ? "subtle" : "muted-foreground"} testID={`glyph.${wave() ? "wave" : "plane"}`} probe={(next) => (read = next)} />
    <Text>{`shapes=${JSON.stringify(shapes())}`}</Text>
  </View>
));
