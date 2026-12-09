// A store skill's details (SkillStoreView.js's StoreSkillDetail): close alone in the head; its
// name, properties and SKILL.md in a body that scrolls; Install (or Update, or Open) in the action
// row at the bottom. Shown in the panel that slides in from the right, on wide windows as on phones.
import { Text, View, token } from "nsh";
import { Blocks, InlineNotice, LinkText, PropertyList, PropertyRow, PropertyText, t, WorkspaceTitle } from "../../components/knowledge/parts";
import { SkillDocument } from "../../components/knowledge/SkillDocument";
import { EdgeScroll } from "../../components/motion";
import { Button } from "../../components/ui";
import type { normalizeStoreSkill } from "../../lib/core/skills-install.js";
import { openExternal } from "../../lib/platform";

export type StoreSkill = ReturnType<typeof normalizeStoreSkill>;
export interface StoreDoc {
  id: string;
  content: string;
  loading: boolean;
  failed: boolean;
}

export function StoreSkillDetail(props: {
  skill: StoreSkill;
  links: { folder: string; document: string };
  doc: StoreDoc;
  documentSource: string;
  filesSummary: string;
  installBusy: boolean;
  installErr: string;
  onInstall: (update: boolean) => void;
  onOpenInstalled: () => void;
  onClose: () => void;
}) {
  return (
    <View class="flex-1" testID="store-detail" accessibilityLabel={props.skill.name}>
      {/* The head is the close button alone, on the panel's own paper (as every side pane's). */}
      <View class="flex-row items-center justify-end pr-3.5 pt-3">
        <Button variant="plain" size="xs" iconOnly icon="PhX" title={t("action_close")} onPress={() => props.onClose()} testID="store-detail-close" />
      </View>
      <EdgeScroll class="flex-1" contentClass="gap-3.5 px-[18px] pb-6 pt-1">
        {/* The body opens with the skill: its name in the 20pt title face, the description under it. */}
        <View class="gap-1">
          <View selectable>
            <WorkspaceTitle text={props.skill.name} />
          </View>
          <If when={props.skill.description}>
            <Text class="text-xs text-(--text-xs) leading-normal text-subtle">{props.skill.description}</Text>
          </If>
        </View>
        <If when={props.installErr}>
          <InlineNotice type="error" text={props.installErr} testID="store-install-error" />
        </If>

        <PropertyList>
          <If when={props.skill.version}>
            <PropertyRow label={t("skills_fact_version")}>
              <PropertyText
                text={`${props.skill.version}${
                  props.skill.installedVersion && props.skill.installedVersion !== props.skill.version
                    ? ` · ${t("skills_store_installed_version", { version: props.skill.installedVersion })}`
                    : ""
                }`}
              />
            </PropertyRow>
          </If>
          <If when={props.skill.author}>
            <PropertyRow label={t("skills_fact_author")}>
              <PropertyText text={props.skill.author} />
            </PropertyRow>
          </If>
          <If when={props.skill.license}>
            <PropertyRow label={t("skills_fact_license")}>
              <PropertyText text={props.skill.license} />
            </PropertyRow>
          </If>
          <If when={props.skill.homepage}>
            <PropertyRow label={t("skills_fact_homepage")}>
              <LinkText text={props.skill.homepage} onPress={() => openExternal(props.skill.homepage)} testID="store-homepage" />
            </PropertyRow>
          </If>
          <If when={props.skill.tags.length}>
            <PropertyRow label={t("skills_fact_tags")}>
              <PropertyText text={props.skill.tags.join(", ")} />
            </PropertyRow>
          </If>
          <If when={props.skill.requirements.length}>
            <PropertyRow label={t("skills_fact_requires")}>
              <PropertyText text={props.skill.requirements.join(", ")} />
            </PropertyRow>
          </If>
          <If when={props.skill.authProfiles.length}>
            <PropertyRow label={t("skills_fact_auth")}>
              <PropertyText text={props.skill.authProfiles.join(", ")} />
            </PropertyRow>
          </If>
          <PropertyRow label={t("skills_fact_files")}>
            <PropertyText text={props.filesSummary} />
          </PropertyRow>
          <If when={props.links.folder}>
            <PropertyRow label={t("skills_fact_source")}>
              <LinkText
                text={`${props.skill.repo} @ ${props.skill.commit.slice(0, 7)}`}
                onPress={() => openExternal(props.links.folder)}
                testID="store-source"
              />
            </PropertyRow>
          </If>
        </PropertyList>

        <View class="gap-2.5" accessibilityLabel="SKILL.md">
          <Text class="font-mono text-xs text-(--text-xs) uppercase tracking-[0.12em] text-muted-foreground">SKILL.md</Text>
          <If when={props.doc.loading}>
            <Blocks count={1} height={120} />
          </If>
          <If when={!props.doc.loading && props.doc.failed}>
            <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="store-doc-failed">
              {t("skills_store_doc_failed")}{" "}
              {props.links.folder ? (
                <Text role="link" class="text-blue hover:underline" onPress={() => openExternal(props.links.folder)}>
                  GitHub
                </Text>
              ) : null}
            </Text>
          </If>
          <If when={!props.doc.loading && !props.doc.failed && props.documentSource}>
            <SkillDocument source={props.documentSource} onLinkPress={(url) => openExternal(url)} />
          </If>
        </View>
      </EdgeScroll>
      {/* The action row, as every side pane's: the primary action (its label alone) at the bottom
          right, the rest from the left. An installed skill has no primary: Open is at the left. */}
      <View class="flex-row items-center gap-3 px-[18px] pb-4 pt-3" style={{ boxShadow: `inset 0 1px 0 ${token("line-soft")}` }}>
        <View class="min-w-0 flex-1 flex-row items-center justify-start gap-3">
          <If
            when={!props.skill.installed || props.skill.updateAvailable}
            else={<Button variant="outlined" label={t("skills_store_open")} onPress={() => props.onOpenInstalled()} testID="store-open-installed" />}
          >
            <Text class="min-w-0 flex-1 text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground">{t("skills_store_install_note")}</Text>
          </If>
        </View>
        <If when={props.skill.updateAvailable}>
          <Button
            variant="primary"
            label={t("skills_update_to", { version: props.skill.version })}
            loading={props.installBusy}
            onPress={() => props.onInstall(true)}
            testID="store-update"
          />
        </If>
        <If when={!props.skill.updateAvailable && !props.skill.installed}>
          <Button variant="primary" label={t("skills_store_install")} loading={props.installBusy} onPress={() => props.onInstall(false)} testID="store-install" />
        </If>
      </View>
    </View>
  );
}
