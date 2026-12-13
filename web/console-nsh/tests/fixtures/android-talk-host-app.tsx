// A test entry for tests/android-voice-conversation.test.tsx: the phone app's own host
// (lib/mobileHost.ts) behind lib/platform, without the console. It shows the features the host
// offers and what the recorder and the speaker answered and sent, and its buttons make the calls
// a voice conversation makes.
import { mount, signal, Text, View } from "nsh";
import { audioPlayback, boot, hasFeature, voiceRecording } from "../../lib/platform";

const said = signal<string[]>([]);
const say = (what: string) => said.update((all) => [...all, what]);
const FEATURES = ["voiceRecord", "voiceLevel", "audioPlay"];

function Button(props: { id: string; onPress: () => void }) {
  return (
    <View class="px-2 py-1" testID={props.id} onPress={props.onPress}>
      <Text>{props.id}</Text>
    </View>
  );
}

void boot().then(() => {
  voiceRecording.onLevel((level) => say(`level ${level}`));
  voiceRecording.onEnded((ended) => say(`ended ${ended.reason}`));
  const play = (data: string) =>
    void audioPlayback.play({ data, type: "audio/wav" }).then(
      (answer) => say(`played ${data} ${JSON.stringify(answer)}`),
      (error: Error) => say(`refused ${data} ${error?.message || error}`),
    );
  mount(() => (
    <View class="flex-1 gap-2 bg-paper p-4">
      <Text>{`features=${FEATURES.filter(hasFeature).join(",")}`}</Text>
      <Text>{`can=${[voiceRecording.available() && "record", voiceRecording.levels() && "levels", audioPlayback.available() && "play"].filter(Boolean).join(",")}`}</Text>
      <Text>{`said=${said().join(" | ")}`}</Text>
      <Button id="start-level" onPress={() => void voiceRecording.start({ preview: false, lang: "en", level: true }).then((answer) => say(`started ${JSON.stringify(answer)}`))} />
      <Button id="start-level-only" onPress={() => void voiceRecording.start({ preview: false, lang: "en", level: true, levelOnly: true }).then((answer) => say(`started ${JSON.stringify(answer)}`))} />
      <Button id="start-plain" onPress={() => void voiceRecording.start({ preview: false, lang: "en" }).then((answer) => say(`started ${JSON.stringify(answer)}`))} />
      <Button id="cancel" onPress={() => voiceRecording.cancel()} />
      <Button id="play-one" onPress={() => play("UklGRg==")} />
      <Button id="play-two" onPress={() => play("V0FWRQ==")} />
      <Button id="stop" onPress={() => audioPlayback.stop()} />
    </View>
  ));
});
