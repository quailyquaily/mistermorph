// A test entry for tests/accordion.test.tsx and tests/web/accordion.test.tsx: the shared Accordion with
// three sections, each with a button that counts its presses, a button that changes what is in them
// (and their counts) as a refresh does, and what is open read out below.
import { mount, signal, Text, View } from "nsh";
import { Accordion } from "../../components/shared/Accordion";
import { Button } from "../../components/ui";

const open = signal<string[]>(["one", "two", "three"]);
const looks = signal(0);
const presses = signal(0);
const changes = signal(0);
const LONG = "A section with a title much longer than the column it is in, which goes on over the next lines";

const sections = () => [
  { id: "one", title: "One", count: String(looks()), countLabel: `${looks()} so far` },
  { id: "two", title: "Two", count: "" },
  { id: "three", title: LONG, count: "3+", countLabel: "3 or more" },
];

function Page() {
  return (
    <View class="flex-1 gap-2 bg-paper p-2">
      <Button testID="refresh" size="xs" label="refresh" onPress={() => looks.set(looks() + 1)} />
      <View style={{ width: 280 }}>
        <Accordion
          sections={sections()}
          open={open()}
          onChange={(next) => {
            changes.set(changes() + 1);
            open.set(next);
          }}
          content={(id, focus) => (
            <View class="p-2">
              <View role="button" {...focus} testID={`in-${id}`} class="focus-visible:bg-hover" onPress={() => presses.set(presses() + 1)}>
                <Text>{`in ${id} ${looks()}`}</Text>
              </View>
            </View>
          )}
          testID="acc"
        />
      </View>
      <Text testID="open">{`open: ${open().join(" ")}; changes: ${changes()}; presses: ${presses()}`}</Text>
    </View>
  );
}

mount(Page);
