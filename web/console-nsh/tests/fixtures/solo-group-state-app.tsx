// A test entry for tests/solo-group-state.test.tsx: an accordion's heading and the words under it, as
// Solo's dashboard has them, and those words alone, as wide as they are, with and without `indent`.
import { mount, signal, Text, View } from "nsh";
import { Accordion, ACCORDION_TITLE_INSET } from "../../components/shared/Accordion";
import { SoloGroupState } from "../../pages/solo/SoloRows";

const widths = signal({ plain: 0, indented: 0 });
const state = (id: string, indent?: number) => (
  <SoloGroupState rows={0} status="ready" error="" empty="Nothing here." indent={indent} testID={`state-${id}`} />
);
const measured = (id: "plain" | "indented", indent?: number) => (
  <View class="flex-row">
    <View onLayout={({ bounds }) => widths.set({ ...widths(), [id]: bounds.size.width })}>{state(id, indent)}</View>
  </View>
);

function Page() {
  return (
    <View class="flex-1 bg-paper p-2">
      <View style={{ width: 300 }}>
        <Accordion
          sections={[{ id: "one", title: "Nothing here." }]}
          open={["one"]}
          onChange={() => {}}
          content={() => state("under", ACCORDION_TITLE_INSET)}
          testID="acc"
        />
      </View>
      {measured("plain")}
      {measured("indented", ACCORDION_TITLE_INSET)}
      <Text testID="widths">{`further in by: ${Math.round(widths().indented - widths().plain)}`}</Text>
    </View>
  );
}

mount(Page);
