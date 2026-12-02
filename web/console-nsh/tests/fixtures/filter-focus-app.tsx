// A test entry for tests/filter-focus.test.tsx: the Console's lists and dialogs that open with a
// filter, side by side: a PickerList (what every picker bubble holds) with its default focus, the
// setup picker dialog (components/settings/SetupPickerDialog.tsx) and the Markdown editor's
// mention dialog (components/shared/MarkdownEditor.tsx `PickerButton`). Each opens from a button.
import { mount, signal, Text, View } from "nsh";
import { SetupPickerDialog } from "../../components/settings/SetupPickerDialog";
import { PickerButton } from "../../components/shared/MarkdownEditor";
import { PickerList } from "../../components/shared/PickerList";
import { Button } from "../../components/ui";

const ITEMS = [1, 2, 3].map((i) => ({ value: `v${i}`, title: `Item ${i}` }));
const MODELS = [1, 2, 3].map((i) => ({ id: `m${i}`, title: `Model ${i}`, value: `m${i}` }));
const PEOPLE = [1, 2, 3].map((i) => ({ id: `c${i}`, title: `Person ${i}`, subtitle: `@p${i}`, value: `[p${i}](contact:c${i})` }));

const list = signal(false);
const setup = signal(false);
const chosen = signal("");

function Page() {
  return (
    <View class="flex-1 gap-2 bg-paper p-2">
      <View class="flex-row flex-wrap items-center gap-2">
        <Button label="List" onPress={() => list.set(!list())} testID="open-list" />
        <Button label="Setup" onPress={() => setup.set(true)} testID="open-setup" />
        <PickerButton
          icon="PhUserCircle"
          title="Mention"
          placeholder="Filter people"
          empty="Nobody"
          items={PEOPLE}
          profileImage={() => <View class="size-7" />}
          testID="mention"
          onPick={(item) => chosen.set(`mention:${item.id}`)}
        />
        <Text testID="elsewhere" class="text-xs">chosen={chosen()}</Text>
      </View>
      <If when={list()}>
        <View class="w-60" testID="list">
          <PickerList
            items={ITEMS}
            value="v1"
            onChoose={(value) => chosen.set(`list:${value}`)}
            open={list()}
            accessibilityLabel="Items"
            filterPlaceholder="Filter items"
            maxHeight={300}
            part={(name) => `list-${name}`}
          />
        </View>
      </If>
      <SetupPickerDialog
        open={setup()}
        onOpenChange={(open) => setup.set(open)}
        title="Choose a model"
        items={MODELS}
        filterPlaceholder="Filter models"
        emptyText="No models"
        onSelect={(item) => {
          chosen.set(`setup:${String(item.value)}`);
          setup.set(false);
        }}
      />
    </View>
  );
}

mount(() => <Page />);
