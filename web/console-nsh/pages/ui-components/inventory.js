// The UI component gallery's inventory (/__ui-components): the console's reused UI components, by the
// file each is in (FILES), the cards that show them (FAMILIES) and the sections the cards are in
// (GALLERY_GROUPS). The gallery mounts one demo per card (./demos, by the card's `id`).
//
// A card shows one component, or a family: a component with the parts drawn inside it (`Page` with
// its bar, title and back arrow), or components that do the same job in different files (the three
// `InlineNotice`s), side by side. A component is on the page once, in one card. The sections are
// by what a component is (a button, a field, a bar), not by the page it came from.
//
// A component belongs here when it is reused: it is exported, and at least two areas of the
// console use it (an area is a folder of `components/` or `pages/`; `settings-page` counts with
// `settings`). A component of the shared kit (`components/shared/`) is reusable by where it is:
// it belongs here once anything uses it. A page's own parts, a part of one feature, a whole page and the app's frame are not
// listed: look at them where they are used. `scripts/ui-components-inventory.test.mjs` reads the
// sources and fails when an entry names a component that is gone, is not exported or is no longer
// reused, when a component is in no card or in two, when a card's demo does not draw one of its
// components, and when the cards and the demos do not match one to one. It does not ask for every
// reused component to be listed: adding one here, with its demo, is a choice.

/**
 * @typedef {{ id: string, name: string, file: string, card: string, group: string }} GalleryEntry
 * @typedef {{ id: string, title: string, group: string, entries: GalleryEntry[], files: string[] }} GalleryCard
 */

/** By file: each listed component in it. @type {Record<string, string[]>} */
const FILES = {
  "components/ui.tsx": [
    "Icon", "StatusMark", "Spinner", "Kicker", "Markdown", "Tip", "TipButton", "BusyBeam", "CircleButton", "Button",
    "TextField", "Toggle", "SelectField", "DropdownMenu", "Divider", "Section", "Skeleton", "LoadingLine", "ProgressBar",
    "Tabs", "DialogLayer", "Modal", "MessageDialog", "NoticeHost", "Page", "PageBar", "PageTitle", "BackButton", "SidePane", "Fab",
  ],
  "components/frame/AgentSwitcher.tsx": ["AgentSwitcher"],
  "components/motion/BorderBeam.tsx": ["BorderBeam"],
  "components/motion/Entrance.tsx": ["Entrance"],
  "components/motion/FadeText.tsx": ["FadeText"],
  "components/motion/PixelResolve.tsx": ["PixelResolve"],
  "components/motion/Sag.tsx": ["SagRule"],
  "components/motion/ScrollEdges.tsx": ["EdgeScroll"],
  "components/shared/Accordion.tsx": ["Accordion"],
  "components/shared/CapsuleBar.tsx": ["CapsuleNav", "CapsuleToolbar", "CapsuleButton"],
  "components/shared/HeadTabs.tsx": ["HeadTabs"],
  "components/shared/ToolbarPill.tsx": ["ToolbarPill"],
  "components/shared/Fader.tsx": ["Fader"],
  "components/shared/ContactProfileImage.tsx": ["ContactProfileImage"],
  "components/shared/CutoutProfileImage.tsx": ["CutoutProfileImage"],
  "components/shared/DateField.tsx": ["DateField"],
  "components/shared/LogoMark.tsx": ["LogoMark"],
  "components/shared/MarkdownEditor.tsx": ["MarkdownEditor"],
  "components/shared/PickerList.tsx": ["PickerList"],
  "components/shared/PopoverPicker.tsx": ["PopoverPicker"],
  "components/shared/RawJsonDialog.tsx": ["RawJsonDialog"],
  "components/shared/RollingNumber.tsx": ["RollingNumber"],
  "components/chat/ChatComposer.tsx": ["ChatComposer"],
  "components/chat/ChatTerminal.tsx": ["ChatTerminal"],
  "components/chat/TodoJobBar.tsx": ["TodoJobBar"],
  "components/knowledge/parts.tsx": [
    "InlineNotice", "Note", "SearchField", "IndexSearch", "IndexColumn", "IndexDivider", "IndexRow", "Blocks", "DetailCard",
    "MoreTrigger", "MobileBar", "SwitchOnly", "TurnCaret",
  ],
  "components/observe/parts.tsx": ["ObserveSection", "AuditBadge"],
  "components/settings/ConfigSettingsPanel.tsx": ["ConfigSettingsPanel"],
  "components/settings/DialogShell.tsx": ["DialogShell", "InlineNotice"],
  "components/settings/EnvManagedField.tsx": ["EnvManagedField"],
  "components/settings/ImageUploadField.tsx": ["ImageUploadField"],
  "components/settings/InferenceProviderPicker.tsx": ["InferenceProviderPicker"],
  "pages/chat/WorkspacePanel.tsx": ["WorkspaceSheet"],
  "pages/contacts/ContactCard.tsx": ["KindProfileImage"],
  "pages/setup/InlineNotice.tsx": ["InlineNotice"],
};

/**
 * The cards of more than one component, by the card's id: its title where the id is not a
 * component's name, and its components' ids, the one the others are parts of first. `inside`: the
 * members with no demo of their own, which another member's demo draws in place (a title in its
 * bar). Every other component is a card of its own, under its own id.
 * @type {Record<string, { title?: string, members: string[], inside?: string[] }>}
 */
const FAMILIES = {
  Page: { members: ["Page", "PageBar", "PageTitle", "BackButton"], inside: ["PageTitle"] },
  IndexColumn: { members: ["IndexColumn", "IndexRow"] },
  DetailCard: { members: ["DetailCard", "MoreTrigger"], inside: ["MoreTrigger"] },
  Dialogs: { title: "Dialogs", members: ["DialogLayer", "Modal", "MessageDialog", "DialogShell", "RawJsonDialog"] },
  InlineNotice: {
    title: "InlineNotice",
    members: ["InlineNotice-knowledge-parts", "InlineNotice-settings-DialogShell", "InlineNotice-setup-InlineNotice"],
  },
  SearchFields: { title: "Search fields", members: ["SearchField", "IndexSearch"] },
  Switches: { title: "Switches", members: ["Toggle", "SwitchOnly"] },
  Placeholders: { title: "Loading placeholders", members: ["Skeleton", "LoadingLine", "Blocks"] },
  Sections: { title: "Sections", members: ["Section", "ObserveSection"] },
  Dividers: { title: "Dividers", members: ["Divider", "IndexDivider"] },
  ProfileImages: { title: "Profile images", members: ["ContactProfileImage", "CutoutProfileImage", "KindProfileImage"] },
};

/**
 * The gallery's sections, in order, each with its cards in order; `titleKey` (and
 * `titleKey + "_note"`) are in lib/i18n. From what every page uses to what few do.
 */
export const GALLERY_GROUPS = [
  { id: "buttons", titleKey: "uig_group_buttons", cards: ["Button", "CircleButton", "TipButton", "Fab", "CapsuleButton"] },
  {
    id: "fields",
    titleKey: "uig_group_fields",
    cards: ["TextField", "SearchFields", "SelectField", "DateField", "Switches", "Fader", "EnvManagedField", "ImageUploadField", "MarkdownEditor"],
  },
  { id: "bars", titleKey: "uig_group_bars", cards: ["Tabs", "HeadTabs", "CapsuleNav", "CapsuleToolbar", "ToolbarPill", "MobileBar", "TodoJobBar", "AgentSwitcher"] },
  {
    id: "overlays",
    titleKey: "uig_group_overlays",
    cards: ["Dialogs", "SidePane", "WorkspaceSheet", "DropdownMenu", "PopoverPicker", "PickerList", "InferenceProviderPicker", "Tip"],
  },
  {
    id: "feedback",
    titleKey: "uig_group_feedback",
    cards: ["StatusMark", "AuditBadge", "Spinner", "BusyBeam", "ProgressBar", "Placeholders", "NoticeHost", "InlineNotice", "Note"],
  },
  { id: "layout", titleKey: "uig_group_layout", cards: ["Page", "Sections", "Accordion", "Dividers", "Kicker", "IndexColumn", "DetailCard"] },
  { id: "marks", titleKey: "uig_group_marks", cards: ["Icon", "LogoMark", "TurnCaret", "ProfileImages"] },
  { id: "content", titleKey: "uig_group_content", cards: ["Markdown", "ChatTerminal", "ChatComposer", "ConfigSettingsPanel"] },
  { id: "motion", titleKey: "uig_group_motion", cards: ["BorderBeam", "Entrance", "PixelResolve", "FadeText", "SagRule", "EdgeScroll", "RollingNumber"] },
];

function build() {
  /** @type {Record<string, number>} */
  const seen = {};
  for (const names of Object.values(FILES)) for (const name of names) seen[name] = (seen[name] || 0) + 1;
  /** @type {Record<string, string>} */
  const cardOf = {};
  for (const [id, family] of Object.entries(FAMILIES)) for (const member of family.members) cardOf[member] = id;
  /** @type {Record<string, string>} */
  const groupOf = {};
  for (const group of GALLERY_GROUPS) for (const card of group.cards) groupOf[card] = group.id;
  /** @type {GalleryEntry[]} */
  const entries = [];
  for (const [path, names] of Object.entries(FILES)) {
    const stem = path.split("/").slice(-2).join("/").replace(/\.tsx$/, "");
    for (const name of names) {
      // A name two files use is told apart by its file: `InlineNotice-knowledge-parts`.
      const id = seen[name] > 1 ? `${name}-${stem.replace("/", "-")}` : name;
      const card = cardOf[id] ?? id;
      entries.push({ id, name, file: path, card, group: groupOf[card] ?? "" });
    }
  }
  /** @type {GalleryCard[]} */
  const cards = [];
  for (const group of GALLERY_GROUPS) {
    for (const id of group.cards) {
      const family = FAMILIES[id];
      // A family's components in its own order; a card of one is that component.
      const own = family ? family.members.map((member) => entries.find((entry) => entry.id === member)).filter(Boolean) : entries.filter((entry) => entry.id === id);
      cards.push({ id, title: family?.title ?? own[0]?.name ?? id, group: group.id, entries: own, files: [...new Set(own.map((entry) => entry.file))] });
    }
  }
  return { entries, cards };
}

const BUILT = build();
/** Every listed component, in the order of the files above. */
export const GALLERY_ENTRIES = BUILT.entries;
/** Every card, in the order of the sections and of the cards in each. */
export const GALLERY_CARDS = BUILT.cards;
/** The components with no demo of their own: another one of their card draws them in place. */
export const GALLERY_INSIDE = Object.values(FAMILIES).flatMap((family) => family.inside ?? []);
