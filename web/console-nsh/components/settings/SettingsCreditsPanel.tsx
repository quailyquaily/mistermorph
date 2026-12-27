// Settings' Credits section (the Vue console's SettingsCreditsPanel): contributors with their
// GitHub profile images, the way to the co-contributors' wall, and the open source projects the product
// ships with. On wide windows the wall (CoContributors.tsx) takes the section's place while its
// address is open; on phones it is a level of the page of its own (pages/settings/SettingsPage.tsx).
import { batch, effect, signal, Text, untracked, View } from "nsh";
import { apiFetch } from "../../lib/core/context.js";
import { openExternal } from "../../lib/platform";
import { isMobile } from "../../lib/shell";
import { Button, Tip } from "../ui";
import { LoadingLine, SettingsCard } from "../settings-page/parts";
import { InlineNotice, t } from "./DialogShell";
import {
  coContributors,
  coContributorsLoaded,
  CoContributorsRow,
  CoContributorWall,
  coWallOpen,
  CreditGrid,
  CreditTile,
  normalizeCoContributors,
} from "./CoContributors";

export { contributorProfileImageURL, contributorInitials } from "./CoContributors";

interface CreditItem {
  id?: string;
  name?: string;
  link?: string;
  image?: string;
  license?: string;
  summary?: string;
}

function sortCreditsByName(items: CreditItem[]) {
  return [...items].sort((a, b) => String(a?.name || "").localeCompare(String(b?.name || ""), undefined, { sensitivity: "base" }));
}

export function SettingsCreditsPanel() {
  const loading = signal(false);
  const error = signal("");
  const openSource = signal<CreditItem[]>([]);
  const contributors = signal<CreditItem[]>([]);

  async function loadCredits() {
    loading.set(true);
    error.set("");
    try {
      const data = await apiFetch("/settings/credits");
      batch(() => {
        openSource.set(sortCreditsByName(Array.isArray(data?.open_source) ? data.open_source : []));
        contributors.set(Array.isArray(data?.contributors) ? data.contributors : []);
        // A server from before co-contributors sends none.
        coContributors.set(normalizeCoContributors(data?.co_contributors));
        coContributorsLoaded.set(true);
      });
    } catch (err) {
      error.set((err as Error)?.message || t("msg_load_failed"));
    } finally {
      loading.set(false);
    }
  }

  effect(() => untracked(() => void loadCredits()));

  // On wide windows the wall takes the section's place; a phone slides it in over the section.
  const wall = () => !isMobile() && coWallOpen();
  return (
    <If when={wall()} else={credits()}>
      <CoContributorWall />
    </If>
  );

  function credits() {
    return (
    <View class="gap-4" testID="settings-credits">
      <If when={loading()}>
        <LoadingLine />
      </If>
      <If when={error()}>
        <InlineNotice type="error" text={error()} testID="settings-credits-error" />
      </If>

      <SettingsCard title={t("settings_credits_contributors_title")}>
        <If
          when={contributors().length}
          else={<Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground">{t("settings_credits_empty_contributors")}</Text>}
        >
          <CreditGrid>
            <Each of={contributors()} key={(item) => String(item.id ?? item.name)}>
              {(item) => (
                <CreditTile
                  id={String(item().id ?? item().name ?? "")}
                  name={String(item().name ?? "")}
                  link={String(item().link ?? "")}
                  image={String(item().image ?? "")}
                  external
                  label={`${t("settings_credits_open_profile")}: ${item().name ?? ""}`}
                  onPress={() => item().link && openExternal(String(item().link))}
                />
              )}
            </Each>
          </CreditGrid>
        </If>
      </SettingsCard>

      <CoContributorsRow />

      <SettingsCard title={t("settings_credits_open_source_title")} list>
        <If
          when={openSource().length}
          else={<Text class="py-3 text-xs text-(--text-xs) leading-normal text-muted-foreground">{t("settings_credits_empty_open_source")}</Text>}
        >
          <View>
            <Each of={openSource()} key={(item) => String(item.id ?? item.name)}>
              {(item, index) => (
                <View class={`flex-row items-center gap-3.5 py-3 ${index() > 0 ? "border-t border-line-soft" : ""}`}>
                  <View class="min-w-0 flex-1 gap-1">
                    <View class="flex-row flex-wrap items-baseline gap-2">
                      <Text class="text-sm text-(--text-sm) font-semibold leading-(--leading-18-9) text-foreground">{item().name ?? ""}</Text>
                      <If when={item().license}>
                        <View
                          tooltip={
                            <Tip text={t("settings_credits_license_label")} />
                          }
                        >
                          <Text class="rounded-(--radius) border border-line/72 px-1 py-px font-mono text-xs text-(--text-xs) leading-(--leading-16-2) text-muted-foreground">
                            {item().license ?? ""}
                          </Text>
                        </View>
                      </If>
                    </View>
                    <Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground">{item().summary ?? ""}</Text>
                  </View>
                  <If when={item().link}>
                    <Button
                      variant="plain"
                      size="xs"
                      iconOnly
                      icon="PhArrowSquareOut"
                      title={t("settings_credits_open_link")}
                      onPress={() => openExternal(String(item().link))}
                    />
                  </If>
                </View>
              )}
            </Each>
          </View>
        </If>
      </SettingsCard>
    </View>
  );
  }
}
