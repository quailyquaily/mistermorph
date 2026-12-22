import { createAnimatedValue, mount, signal, Text, View } from "nsh";
import { MobileBottomNavHost } from "../../components/frame/MobileBottomNav";
import { Button } from "../../components/ui";

const visible = signal(true);
const events = signal<{ visible: boolean; delayed: boolean; samples: { t: number; p: number }[] }[]>([]);

function record(presence: ReturnType<typeof createAnimatedValue>, nextVisible: boolean, delayed: boolean) {
  const samples: { t: number; p: number }[] = [];
  const start = Date.now();
  const tick = async () => {
    const p = await presence.getValue();
    samples.push({ t: Date.now() - start, p: Math.round(p * 1000) / 1000 });
    if (Date.now() - start < 380) setTimeout(() => void tick(), 20);
    else events.update((list) => [...list, { visible: nextVisible, delayed, samples }]);
  };
  void tick();
}

function Page() {
  return (
    <View class="relative flex-1 bg-paper">
      <View class="flex-row gap-2">
        <Button size="xs" label="hide" onPress={() => visible.set(false)} testID="nav-hide" />
        <Button size="xs" label="show" onPress={() => visible.set(true)} testID="nav-show" />
        <Button
          size="xs"
          label="interrupt"
          onPress={() => {
            visible.set(false);
            setTimeout(() => visible.set(true), 50);
          }}
          testID="nav-interrupt"
        />
      </View>
      <Text testID="nav-events">{`events:${JSON.stringify(events())}`}</Text>
      <MobileBottomNavHost visible={visible()} animate onPresence={record} />
    </View>
  );
}

mount(() => <Page />);
