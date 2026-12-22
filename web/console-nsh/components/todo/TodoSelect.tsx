// A dropdown of the TODO editor (the Vue page's AppDropdownMenu with a #prepend label): the field's
// name before the chosen item, items with a logo or an icon and a second line, and an optional
// filter. Built here because SelectField in ui.tsx draws plain titles only. Metrics are the Vue
// page's `.todo-dropdown` (views/TodoView.css): a 44pt trigger with the name in text-1 at 500, the
// value at 400; in the list, logos and icons sit on 24pt round plates and two-line rows are 52pt.
import { Image, signal, Text, untracked, View } from "nsh";
import { Popover, Select } from "nsh/base";
import { FadeText } from "../motion";
import { LogoMark } from "../shared/LogoMark";
import { PickerList, type PickerTab } from "../shared/PickerList";
import { holdEscape, Icon, type IconName, MENU_ITEM_BOX, MENU_ITEM_CORNERS, MENU_ITEM_RADIUS, MENU_POPUP, MENU_POPUP_STYLE, PopupList, popupSheets, Tabs, trackPopup } from "../ui";
import { FIELD_FRAME, FIELD_PAD, FIELD_TRANSITION, Prepend } from "./TodoFields";
import type { TodoMenuItem } from "./todo-state";

/** An LLM profile's mark in its filled circle. */
function ProfileMedia(props: { item: TodoMenuItem; size: number }) {
  return <LogoMark src={props.item.image} shape="circle" size={props.size} testID={`todo-profile-logo-${props.item.value || "default"}`} />;
}

/** An item's logo or icon on its round plate (Vue `.menu-image` / `.menu-icon`: 24pt, line-soft 62 %); an LLM profile's on its own. */
function ItemMedia(props: { item: TodoMenuItem | undefined; size?: number }) {
  const size = () => props.size ?? 24;
  return (
    <If when={props.item?.image || props.item?.icon}>
      <If when={!props.item!.llmProfile} else={<ProfileMedia item={props.item!} size={size()} />}>
        <View
          class="items-center justify-center rounded-full bg-line-soft/60"
          style={{ width: size(), height: size() }}
          accessibilityElementsHidden
        >
          <If
            when={props.item?.image}
            else={<Icon name={props.item!.icon as IconName} size={size() - 10} color="muted-foreground" />}
          >
            <Image class="overflow-hidden" src={props.item!.image!} style={{ width: size(), height: size(), borderRadius: size() / 2 }} />
          </If>
        </View>
      </If>
    </If>
  );
}

export function TodoSelect(props: {
  /** The field's name, shown before the value (the Vue #prepend). */
  label: string;
  /** Keep the name out of the trigger, for a field that has it written above; it still names the control. */
  hideLabel?: boolean;
  items: TodoMenuItem[];
  /** Optional tab groups over the rows when 2+ tabs are provided. */
  tabs?: PickerTab[];
  /** The item shown as chosen (it may be one the list does not have: an unavailable chat). */
  current: TodoMenuItem | null | undefined;
  onChange?: (value: string) => void;
  placeholder?: string;
  searchable?: boolean;
  /** Hide the chosen item's logo in the trigger (the Vue todo-dropdown-hide-selected-media). */
  hideSelectedMedia?: boolean;
  disabled?: boolean;
  testID?: string;
  class?: string;
}) {
  const byValue = () => new Map(props.items.map((item) => [item.value, item]));
  // Phones and touch screens: the list is the shared floating paper (`PopupList`); the base list
  // stays shut there (`open` held false) and only says when its trigger asks to open.
  const sheetOpen = signal(false);
  // Whether the list shows, popup or sheet: what the trigger's caret turns with.
  const listOpen = signal(false);
  const triggerWidth = signal(0);
  const hasTabs = () => (props.tabs?.length ?? 0) > 1;
  const shown = () => !props.disabled && (popupSheets() ? sheetOpen() : listOpen());
  const desktopPopoverOpen = () => hasTabs() && !popupSheets() && listOpen() && !props.disabled;
  holdEscape(desktopPopoverOpen);
  trackPopup(desktopPopoverOpen);
  const pickerItems = () =>
    props.items.map((item) => ({
      value: item.value,
      title: item.title,
      note: item.subtitle,
      group: item.group,
      icon: item.image || item.icon ? <ItemMedia item={item} /> : undefined,
    }));
  const triggerBody = () => (
    <View class="flex-1 flex-row items-center gap-2">
      <If when={!props.hideLabel}>
        <Prepend medium>{props.label}</Prepend>
      </If>
      <If when={!props.hideSelectedMedia}>
        <ItemMedia item={props.current ?? undefined} />
      </If>
      <FadeText
        text={props.current?.title ?? props.placeholder ?? ""}
        class={`flex-1 text-sm text-(--text-sm) ${props.current ? "text-foreground" : "text-placeholder"}`}
      />
      <Icon name="PhCaretDown" size={14} color="muted-foreground" class={`opacity-50 transition duration-180 ${shown() ? "rotate-180" : ""}`} />
    </View>
  );
  return (
    <>
    <PopupList
      open={popupSheets() && sheetOpen() && !props.disabled}
      onClose={() => sheetOpen.set(false)}
      label={props.label}
      items={pickerItems()}
      tabs={props.tabs}
      value={props.current?.value ?? ""}
      onChoose={(value) => props.onChange?.(value)}
      filterPlaceholder={props.searchable ? props.placeholder || props.label : undefined}
      emptyText={props.placeholder}
      partID={props.testID ? `${props.testID}-popup` : undefined}
    />
    <If
      when={!hasTabs()}
      else={
        <Popover
          open={popupSheets() ? false : listOpen() && !props.disabled}
          onOpenChange={({ open }) => {
            if (untracked(popupSheets)) {
              if (open) sheetOpen.set(true);
              return;
            }
            listOpen.set(open);
          }}
          placement="bottom"
          align="start"
          offset={4}
          popupClass={`${MENU_POPUP} max-h-100`}
          popupStyle={{ ...MENU_POPUP_STYLE, minWidth: Math.max(268, triggerWidth()) }}
          trigger={
            <View
              role="button"
              accessibilityLabel={props.label}
              accessibilityState={{ expanded: shown(), disabled: !!props.disabled }}
              testID={props.testID}
              onLayout={(event) => triggerWidth.set(event.bounds.size.width)}
              class={`${FIELD_FRAME} ${FIELD_PAD} hover:border-outline-line-hover ${shown() ? "border-ring" : ""} ${
                props.disabled ? "opacity-50" : ""
              } ${props.class ?? ""}`}
              style={FIELD_TRANSITION}
            >
              {triggerBody()}
            </View>
          }
        >
          <PickerList
            items={pickerItems()}
            value={props.current?.value ?? ""}
            onChoose={(value) => {
              props.onChange?.(value);
              listOpen.set(false);
            }}
            open={desktopPopoverOpen()}
            accessibilityLabel={props.label}
            tabs={props.tabs}
            renderTabs={(state) => (
              <Tabs equal narrow items={state.items} value={state.value} onChange={state.onChange} testID={state.testID} />
            )}
            filterPlaceholder={props.searchable ? props.placeholder || props.label : undefined}
            emptyText={props.placeholder}
            maxHeight={380}
            inset={8}
            rowRadius={MENU_ITEM_RADIUS}
            testID={props.testID ? `${props.testID}-list` : undefined}
            part={(name) => (props.testID ? `${props.testID}-${name}` : undefined)}
          />
        </Popover>
      }
    >
      <Select
        open={popupSheets() ? false : undefined}
        onOpenChange={({ open }) => {
          if (untracked(popupSheets)) {
            if (open) sheetOpen.set(true);
            return;
          }
          listOpen.set(open);
        }}
        items={props.items.map((item) => ({ value: item.value, title: item.title }))}
        value={props.current?.value ?? null}
        disabled={props.disabled}
        searchable={props.searchable}
        searchPlaceholder={props.placeholder}
        searchAccessibilityLabel={props.label}
        accessibilityLabel={props.label}
        testID={props.testID}
        offset={4}
        onChange={({ value }) => value !== null && props.onChange?.(value)}
        class={`${FIELD_FRAME} ${FIELD_PAD} hover:border-outline-line-hover aria-expanded:border-ring disabled:bg-transparent disabled:opacity-50 ${
          props.class ?? ""
        }`}
        style={FIELD_TRANSITION}
        popupClass={`${MENU_POPUP} max-h-100`}
        popupStyle={MENU_POPUP_STYLE}
        itemClass={`min-h-10 justify-center ${MENU_ITEM_BOX} py-2 hover:bg-hover focus:bg-hover selected:bg-selection`}
        searchClass={`mx-2 mb-2 h-9.5 ${MENU_ITEM_CORNERS} border border-input bg-field px-3 text-sm text-(--text-sm) text-foreground`}
        empty={
          <View class="px-4 py-2">
            <Text class="text-xs text-(--text-xs) text-muted-foreground">{props.placeholder ?? ""}</Text>
          </View>
        }
        renderItem={(entry) => (
          <View class={`flex-row items-center gap-2.5 ${byValue().get(entry.value)?.subtitle ? "min-h-9" : ""}`}>
            <ItemMedia item={byValue().get(entry.value)} />
            <View class="flex-1 gap-0.5">
              <Text class="text-sm text-(--text-sm) text-foreground line-clamp-1">{entry.title}</Text>
              <If when={byValue().get(entry.value)?.subtitle}>
                <Text class="text-xs text-(--text-xs) leading-(--leading-15) text-muted-foreground line-clamp-1">{byValue().get(entry.value)?.subtitle}</Text>
              </If>
            </View>
          </View>
        )}
        trigger={triggerBody()}
      />
    </If>
    </>
  );
}
