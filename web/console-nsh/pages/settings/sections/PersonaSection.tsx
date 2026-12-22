// Persona: the profile image, the identity (identity.yaml: name, emoji, creature, vibe) and the soul
// (soul.md; the vibe and the soul are each edited in a dialog), and below them "Names and roles":
// the name set or role set its avatars and its subagents and coders go by, and the role sets
// themselves. Edits go to the section save bar; the profile image saves at once, as on the Vue page.
import { Text, untracked, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { API_BASE, authState } from "../../../lib/core/context.js";
import {
  PERSONA_PROFILE_IMAGE_ENDPOINT,
  PERSONA_PROFILE_IMAGE_MAX_SOURCE_BYTES,
  PERSONA_PROFILE_IMAGE_SIZE,
  PERSONA_PROFILE_IMAGE_SOURCE_TYPES,
} from "../../../lib/core/persona-profile.js";
import { safeJSON } from "../../../lib/core/context.js";
import { Button, Icon, TextField } from "../../../components/ui";
import { ImageUploadField, type AdjustedImage, uploadAdjustedImage } from "../../../components/settings/ImageUploadField";
import { Fold, LoadingLine, PlaceholderButton, SettingField, SettingsCard } from "../../../components/settings-page/parts";
import { SettingsPane } from "../../../components/settings/PaneTarget";
import { SettingSelect } from "../../../components/settings/SettingFields";
import { SettingText } from "../../../components/settings/SettingText";
import { WORKER_NAME_SETS } from "../../../lib/core/worker-identity.js";
import defaultProfileImage from "../../../assets/images/app_logo_current.svg";
import { isMobile } from "../../../lib/shell";
import { TodoSelect } from "../../../components/todo/TodoSelect";
import { roleProfileAfterChoice, roleProfileIsCoder, roleProfileItem, roleProfileTabs } from "../roleProfile";
import { ROLE_SET_OPTION_PREFIX, type RoleSetDraft } from "../roleSets";
import type { SettingsStore } from "../store";
import { t } from "../i18n";

/**
 * Sends the profile image to the agent through the console's proxy as a PUT. The runtime takes WebP only
 * ("profile image must be image/webp"), so the host crops, scales and re-encodes the picked image to the
 * field's output (image/webp, PERSONA_PROFILE_IMAGE_SIZE square) on the way: uploadAdjustedImage passes
 * the adjustment as the upload's `image` option.
 */
async function uploadProfileImage(image: AdjustedImage, endpointRef: string) {
  const query = new URLSearchParams({ endpoint: endpointRef, uri: PERSONA_PROFILE_IMAGE_ENDPOINT });
  const headers: Record<string, string> = {};
  if (authState.token) headers.Authorization = `Bearer ${authState.token}`;
  const result = await uploadAdjustedImage(image, {
    url: `${API_BASE}/proxy?${query.toString()}`,
    method: "PUT",
    headers: { ...headers, "Content-Type": image.type },
  });
  if (!result.ok) {
    const parsed = (result.body ? safeJSON(result.body, { error: result.body }) : {}) as { error?: string };
    const error = new Error(parsed.error || `HTTP ${result.status}`) as Error & { status?: number };
    error.status = result.status;
    throw error;
  }
}

/** "6 roles", "1 role". */
const roleCount = (count: number) => (count === 1 ? t("settings_role_set_count_one") : t("settings_role_set_count", { count }));

/** Which kinds of helper are on a role set, as its row and its pane say it; "" for none. */
function roleSetUse(s: SettingsStore, key: string) {
  const kinds: string[] = [];
  if (s.avatarNameSetSupported() && s.roleSets.avatarPick() === key) kinds.push(t("settings_name_set_avatars"));
  if (s.agentNameSetSupported() && s.roleSets.agentPick() === key) kinds.push(t("settings_name_set_subagents"));
  return kinds.join(" · ");
}

function RoleSetRow(props: { s: SettingsStore; set: RoleSetDraft }) {
  const s = props.s;
  const active = () => s.roleSets.openKey() === props.set.key;
  const name = () => props.set.name || t("settings_role_set_new");
  const summary = () =>
    [roleCount(props.set.roles.length), props.set.plugin ? t("settings_role_set_plugin", { name: props.set.plugin }) : "", roleSetUse(s, props.set.key)]
      .filter(Boolean)
      .join(" · ");
  return (
    <BaseButton
      onPress={() => s.roleSets.open(props.set.key)}
      selected={active()}
      accessibilityLabel={name()}
      testID={`settings-role-set-${props.set.id || props.set.key}`}
      class={`flex-row items-center gap-3 border-b border-line-soft px-2 py-3 transition-colors duration-120 ${
        active() ? "bg-blue/10" : "hover:bg-blue/6"
      }`}
    >
      <View class="min-w-0 flex-1 gap-0.5">
        <Text class="text-sm text-(--text-sm) font-medium text-foreground line-clamp-1">{name()}</Text>
        <Text class="text-xs text-(--text-xs) text-muted-foreground line-clamp-1">{summary()}</Text>
      </View>
      <Icon name="PhCaretRight" size={12} color="muted-foreground" />
    </BaseButton>
  );
}

/**
 * Names and roles: what the agent's helpers go by. The avatars at work in its topics take one set,
 * its spawn subagents and coders another; a set is a name set (the people's, or the rare names:
 * "Frost Fox") or a role set, whose roles the agent assigns one by one. Each select lists the name
 * sets, then the role sets with how many roles each has. Neither offers the name set the other
 * has; a role set both may take. Under them, the role sets themselves: a row opens one in the side
 * pane. Agent settings (avatars.name_set and role_set, tools.agent_name_set and agent_role_set, and
 * the sets), saved by the page's save bar with the persona.
 */
function NameSetsPanel(props: { s: SettingsStore; disabled: boolean }) {
  const s = props.s;
  // The name set the other select shows; none while it is on a role set.
  const options = (taken: string) => [
    ...WORKER_NAME_SETS.map((set: string) => ({ title: t(`settings_agent_name_set_${set}`), value: set, disabled: set === taken })),
    ...(s.roleSets.supported()
      ? s.roleSets.pickable().map((set) => ({
          title: set.name || t("settings_role_set_new"),
          value: ROLE_SET_OPTION_PREFIX + set.key,
          hint: roleCount(set.roles.length),
        }))
      : []),
  ];
  const takenByAvatars = () => (s.avatarNameSetSupported() && !s.roleSets.avatarPick() ? s.avatarNameSet() : "");
  const takenBySubagents = () => (s.agentNameSetSupported() && !s.roleSets.agentPick() ? s.agentNameSet() : "");
  return (
    <SettingsCard title={t("settings_agent_name_set_group")} testID="settings-agent-name-set">
      <View class="gap-[5px]">
        <View class={isMobile() ? "gap-2" : "flex-row gap-3"}>
          <If when={s.avatarNameSetSupported()}>
            <SettingField label={t("settings_name_set_avatars")} class="min-w-0 flex-1">
              <SettingSelect
                value={s.avatarHelperSet()}
                options={options(takenBySubagents())}
                onChange={(value) => s.setAvatarHelperSet(value)}
                label={t("settings_name_set_avatars")}
                disabled={props.disabled}
                testID="settings-avatar-name-set-select"
              />
            </SettingField>
          </If>
          <If when={s.agentNameSetSupported()}>
            <SettingField label={t("settings_name_set_subagents")} class="min-w-0 flex-1">
              <SettingSelect
                value={s.agentHelperSet()}
                options={options(takenByAvatars())}
                onChange={(value) => s.setAgentHelperSet(value)}
                label={t("settings_name_set_subagents")}
                disabled={props.disabled}
                testID="settings-agent-name-set-select"
              />
            </SettingField>
          </If>
        </View>
        <Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground">{t("settings_agent_name_set_note")}</Text>
      </View>
      <If when={s.roleSets.supported()}>
        <View class="gap-3 border-t border-line-soft pt-3" testID="settings-role-sets">
          <View class="gap-1">
            <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{t("settings_role_sets_title")}</Text>
            <Text class="text-xs text-(--text-xs) leading-(--leading-20-3) text-muted-foreground">{t("settings_role_sets_note")}</Text>
          </View>
          <View testID="settings-role-set-list">
            <If when={s.roleSets.sets().length}>
              <View class="mb-3 border-t border-line-soft">
                <Each of={s.roleSets.sets()} key={(set) => set.key}>
                  {(set) => <RoleSetRow s={s} set={set()} />}
                </Each>
              </View>
            </If>
            <PlaceholderButton
              label={t("settings_role_set_add")}
              disabled={props.disabled}
              onPress={() => s.roleSets.addSet()}
              testID="settings-role-set-add"
            />
          </View>
        </View>
      </If>
    </SettingsCard>
  );
}

/**
 * A role set, in the pane at the right (a sheet on phones): its name, then its roles, each a fold
 * with its name, the line the agent chooses it by, its prompt (a longer text, edited in a dialog)
 * and what its subagents and threads run on: a model profile or a coding agent, chosen with the
 * Jobs page's profile picker. Edits are drafts the page's save bar
 * saves; closing the pane keeps them.
 */
export function RoleSetPane(props: { s: SettingsStore }) {
  const s = props.s;
  // A plugin's set is read from the plugin: it is shown, and nothing of it is changed here.
  const locked = () => s.agentLoading() || s.agentSaving() || s.agentSettingsReadOnly() || !!s.roleSets.opened()?.plugin;
  return (
    <SettingsPane
      open={!!s.roleSets.opened()}
      title={s.roleSets.opened()?.name || t("settings_role_set_new")}
      closeLabel={t("settings_channel_close")}
      onClose={() => s.roleSets.close()}
      testID="settings-role-set-pane"
      menu={[
        {
          id: "delete",
          label: t("settings_role_set_delete"),
          danger: true,
          disabled: locked(),
          onSelect: () => s.removeRoleSet(untracked(s.roleSets.openKey)),
        },
      ]}
    >
      <Each of={s.roleSets.opened() ? [s.roleSets.opened()!.key] : []} key={(key) => key}>
        {(key) => {
          const set = () => s.roleSets.find(key());
          return (
            <View class="gap-5">
              <SettingField label={t("settings_role_set_name")}>
                <TextField
                  value={set()?.name ?? ""}
                  onChange={(value) => s.roleSets.renameSet(untracked(key), value)}
                  placeholder={t("settings_role_set_new")}
                  accessibilityLabel={t("settings_role_set_name")}
                  disabled={locked()}
                  testID="settings-role-set-name"
                />
              </SettingField>
              <View>
                <View class="mb-1.5 h-7 flex-row items-center justify-between">
                  <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{t("settings_role_set_roles")}</Text>
                  <Button
                    variant="plain"
                    size="xs"
                    iconOnly
                    icon="PhPlus"
                    title={t("settings_role_add")}
                    disabled={locked()}
                    onPress={() => s.roleSets.addRole(untracked(key))}
                    class="-mr-1.5"
                    testID="settings-role-add"
                  />
                </View>
                <If
                  when={set()?.roles.length}
                  else={<Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground">{t("settings_role_set_empty")}</Text>}
                >
                  <View class="border-b border-line-soft" testID="settings-role-list">
                    <Each of={set()?.roles ?? []} key={(role) => role.key}>
                      {(role, index) => {
                        const id = (part: string) => `settings-role-${index()}-${part}`;
                        const update = (field: "name" | "use_when" | "prompt" | "model_profile" | "tools", value: string) =>
                          s.roleSets.updateRole(untracked(key), untracked(role).key, field, value);
                        return (
                          <Fold
                            flush
                            open={s.roleSets.openRoleKey() === role().key}
                            onToggle={() => s.roleSets.toggleRole(untracked(role).key)}
                            title={role().name || t("settings_role_new")}
                            note={role().use_when}
                            testID={`settings-role-${index()}`}
                          >
                            <SettingField small label={t("settings_role_name")}>
                              <TextField
                                value={role().name}
                                onChange={(value) => update("name", value)}
                                placeholder={t("settings_role_new")}
                                accessibilityLabel={t("settings_role_name")}
                                disabled={locked()}
                                testID={id("name")}
                              />
                            </SettingField>
                            <SettingField small label={t("settings_role_use_when")}>
                              <TextField
                                value={role().use_when}
                                onChange={(value) => update("use_when", value)}
                                placeholder={t("settings_role_use_when_placeholder")}
                                accessibilityLabel={t("settings_role_use_when")}
                                disabled={locked()}
                                testID={id("use-when")}
                              />
                            </SettingField>
                            <SettingText
                              small
                              preview
                              value={role().prompt}
                              onChange={(value) => update("prompt", value)}
                              label={t("settings_role_prompt")}
                              placeholder={t("settings_role_prompt_placeholder")}
                              rows={12}
                              disabled={locked()}
                              testID={id("prompt")}
                            />
                            <SettingField small label={t("settings_role_model_profile")}>
                              <TodoSelect
                                label={t("settings_role_model_profile")}
                                hideLabel
                                items={s.roleProfileItems()}
                                tabs={roleProfileTabs(s.roleProfileItems())}
                                current={roleProfileItem(s.roleProfileItems(), role().model_profile)}
                                placeholder={t("todo_llm_profile_placeholder")}
                                searchable
                                hideSelectedMedia={!roleProfileIsCoder(role().model_profile)}
                                disabled={locked()}
                                testID={id("model-profile")}
                                onChange={(value) => update("model_profile", roleProfileAfterChoice(untracked(role).model_profile, value))}
                              />
                            </SettingField>
                            <SettingField small label={t("settings_role_tools")}>
                              <TextField
                                value={role().tools}
                                onChange={(value) => update("tools", value)}
                                placeholder={t("settings_role_tools_placeholder")}
                                accessibilityLabel={t("settings_role_tools")}
                                disabled={locked()}
                                testID={id("tools")}
                              />
                            </SettingField>
                            <Button
                              variant="ghost-danger"
                              size="xs"
                              label={t("settings_role_remove")}
                              disabled={locked() || !s.roleSets.canRemoveRole(key())}
                              onPress={() => s.roleSets.removeRole(untracked(key), untracked(role).key)}
                              class="-ml-3 self-start"
                              testID={id("remove")}
                            />
                          </Fold>
                        );
                      }}
                    </Each>
                  </View>
                </If>
              </View>
            </View>
          );
        }}
      </Each>
    </SettingsPane>
  );
}

export function PersonaSection(props: { s: SettingsStore }) {
  const s = props.s;
  const busy = () => s.personaLoading() || s.personaSaving();
  return (
    <View class="gap-4" testID="settings-persona">
      <If when={s.personaLoading()}>
        <LoadingLine label={t("settings_persona_title")} />
      </If>
      <SettingsCard title={t("settings_persona_title")} bodyClass={isMobile() ? "gap-2" : "gap-[18px]"}>
        <SettingField label={t("settings_persona_profile_image_title")}>
          <ImageUploadField
            previewUrl={s.personaProfileImageURL()}
            defaultImage={defaultProfileImage}
            previewSize={96}
            disabled={s.personaProfileImageDisabled()}
            busy={s.personaProfileImageBusy()}
            crop
            outputSize={PERSONA_PROFILE_IMAGE_SIZE}
            outputType="image/webp"
            outputQuality={0.9}
            accept="image/png,image/jpeg,image/webp"
            allowedTypes={Array.from(PERSONA_PROFILE_IMAGE_SOURCE_TYPES as Set<string>)}
            maxBytes={PERSONA_PROFILE_IMAGE_MAX_SOURCE_BYTES}
            dialogTitle={t("settings_persona_profile_image_title")}
            onSave={(image) => void s.savePersonaProfileImage((endpointRef) => uploadProfileImage(image, endpointRef))}
            onDelete={() => void s.deletePersonaProfileImage()}
            testID="settings-persona-profile-image"
          />
        </SettingField>
        <SettingField label={t("settings_persona_identity_name_label")}>
          <TextField
            value={s.state.persona.name}
            clearable={Boolean(s.state.persona.name)}
            onChange={(value) => s.updatePersonaField("name", value)}
            placeholder={t("settings_persona_identity_name_placeholder")}
            accessibilityLabel={t("settings_persona_identity_name_label")}
            disabled={busy()}
            testID="settings-persona-name"
          />
        </SettingField>
        <View class={isMobile() ? "gap-2" : "flex-row gap-3"}>
          <SettingField label={t("settings_persona_identity_emoji_label")} class="min-w-0 flex-1">
            <TextField
              value={s.state.persona.emoji}
              clearable={Boolean(s.state.persona.emoji)}
              onChange={(value) => s.updatePersonaField("emoji", value)}
              placeholder={t("settings_persona_identity_emoji_placeholder")}
              accessibilityLabel={t("settings_persona_identity_emoji_label")}
              disabled={busy()}
              testID="settings-persona-emoji"
            />
          </SettingField>
          <SettingField label={t("settings_persona_identity_creature_label")} class="min-w-0 flex-1">
            <TextField
              value={s.state.persona.creature}
              clearable={Boolean(s.state.persona.creature)}
              onChange={(value) => s.updatePersonaField("creature", value)}
              placeholder={t("settings_persona_identity_creature_placeholder")}
              accessibilityLabel={t("settings_persona_identity_creature_label")}
              disabled={busy()}
              testID="settings-persona-creature"
            />
          </SettingField>
        </View>
        {/* Longer texts: edited in dialogs, applied to the same draft the save bar saves. */}
        <SettingText
          value={s.state.persona.vibe}
          onChange={(value) => s.updatePersonaField("vibe", value)}
          label={t("settings_persona_identity_vibe_label")}
          placeholder={t("settings_persona_identity_vibe_placeholder")}
          rows={6}
          disabled={busy()}
          testID="settings-persona-vibe"
        />
        <SettingText
          value={s.soulContent()}
          onChange={(value) => s.updatePersonaSoulContent(value)}
          label={t("settings_persona_soul_title")}
          meta={s.personaEditorMeta()}
          placeholder={t("settings_persona_soul_placeholder")}
          rows={18}
          disabled={busy()}
          testID="settings-persona-soul"
        />
      </SettingsCard>
      <If when={s.agentSettingsLoaded() && (s.agentNameSetSupported() || s.avatarNameSetSupported())}>
        <NameSetsPanel s={s} disabled={s.agentLoading() || s.agentSaving() || s.agentSettingsReadOnly()} />
      </If>
    </View>
  );
}
