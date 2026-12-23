// `/__debug`: the index of the Console's pages for looking at and debugging the app, each opened from
// its row. Settings' list cards and rows (components/settings-page/parts.tsx), a card per group.
// Public, as the onboarding previews it lists are: a page that needs a session (the UI component
// gallery) asks for a login when it is opened. English only, as the pages it lists.
import { Scroll, Text, View, windowSize } from "nsh";
import { Button } from "../../components/ui";
import { SettingRow, SettingsCard } from "../../components/settings-page/parts";
import { navigate } from "../../lib/router";
import { ONBOARDING_PREVIEW } from "../login/RemoteServerPage";

/** This page's address. */
export const DEBUG_PATH = "/__debug";

type DebugPage = { title: string; path: string; note?: string; id: string };

const GROUPS: { title: string; id: string; pages: DebugPage[] }[] = [
  {
    title: "Onboarding",
    id: "onboarding",
    pages: [
      { title: "Connection choice", path: ONBOARDING_PREVIEW.choice, id: "onboarding-choice" },
      { title: "Remote server, desktop", path: ONBOARDING_PREVIEW.remote, id: "onboarding-remote" },
      { title: "Remote server, phone", path: ONBOARDING_PREVIEW.remotePhone, id: "onboarding-remote-phone" },
    ],
  },
  {
    title: "Components",
    id: "components",
    pages: [{ title: "UI components", path: "/__ui-components", note: "Needs a login and a finished setup.", id: "ui-components" }],
  },
];

export function DebugPage() {
  const narrow = () => windowSize().width <= 480;
  return (
    <Scroll class="flex-1" contentClass={`grow items-center ${narrow() ? "p-4" : "p-6"}`} testID="debug-page">
      <View class="w-full gap-5" style={{ maxWidth: 640 }}>
        <Text role="header" class="text-lg text-(--text-lg) font-semibold leading-(--leading-24) text-foreground">
          Debug
        </Text>
        {GROUPS.map((group) => (
          <SettingsCard title={group.title} list testID={`debug-group-${group.id}`}>
            {group.pages.map((page, index) => (
              <SettingRow title={page.title} note={[page.path, page.note].filter(Boolean).join(" · ")} first={index === 0} inline testID={`debug-row-${page.id}`}>
                <Button variant="outlined" size="sm" label="Open" testID={`debug-open-${page.id}`} onPress={() => void navigate(page.path)} />
              </SettingRow>
            ))}
          </SettingsCard>
        ))}
      </View>
    </Scroll>
  );
}
