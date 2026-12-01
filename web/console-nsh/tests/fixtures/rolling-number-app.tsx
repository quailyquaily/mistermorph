// A test entry for tests/rolling-number.test.tsx: a RollingNumber a button that changes its value, and one that
// shows another, which rolls in.
import { mount, signal, View } from "nsh";
import { Button } from "../../components/ui";
import { RollingNumber } from "../../components/shared/RollingNumber";

const value = signal("1,239");
const entered = signal(false);

mount(() => (
  <View class="flex-1 items-start gap-4 p-6">
    <RollingNumber value={value()} class="text-base" testID="number" />
    <Button label="Next" onPress={() => value.set("1,302")} testID="next" />
    <Button label="Show" onPress={() => entered.set(true)} testID="show" />
    <If when={entered()}>
      <RollingNumber rollIn value="$42" class="text-base" testID="entering" />
    </If>
  </View>
));
