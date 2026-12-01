// Persona: the profile image, the identity (identity.yaml: name, emoji, creature, vibe) and the soul
// (soul.md; the vibe and the soul are each edited in a dialog), and below them the name sets its
// avatars and its subagents and coders are named from. Edits go to the section save bar; the profile
// image saves at once, as on the Vue page.
import { Text, View } from "nsh";
import { API_BASE, authState } from "../../../lib/core/context.js";
import {
  PERSONA_PROFILE_IMAGE_ENDPOINT,
  PERSONA_PROFILE_IMAGE_MAX_SOURCE_BYTES,
  PERSONA_PROFILE_IMAGE_SIZE,
  PERSONA_PROFILE_IMAGE_SOURCE_TYPES,
} from "../../../lib/core/persona-profile.js";
import { safeJSON } from "../../../lib/core/context.js";
import { TextField } from "../../../components/ui";
import { ImageUploadField, type AdjustedImage, uploadAdjustedImage } from "../../../components/settings/ImageUploadField";
import { LoadingLine, SettingField, SettingsCard } from "../../../components/settings-page/parts";
import { SettingSelect } from "../../../components/settings/SettingFields";
import { SettingText } from "../../../components/settings/SettingText";
import { WORKER_NAME_SETS } from "../../../lib/core/worker-identity.js";
import defaultProfileImage from "../../../assets/images/app_logo_current.svg";
import { isMobile } from "../../../lib/shell";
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

/**
 * The names the agent's helpers get: the avatars at work in its topics and its spawn subagents and
 * coders, each from a set of its own (the people's sets, or the rare names: "Frost Fox"). A panel of
 * its own under the persona, quiet: the two sets side by side and what a change does. Neither offers
 * the set the other has. Agent settings (avatars.name_set, tools.agent_name_set), saved by the page's
 * save bar with the persona.
 */
function NameSetsPanel(props: { s: SettingsStore; disabled: boolean }) {
  const s = props.s;
  const options = (taken: string) =>
    WORKER_NAME_SETS.map((set) => ({ title: t(`settings_agent_name_set_${set}`), value: set, disabled: set === taken }));
  return (
    <SettingsCard title={t("settings_agent_name_set_group")} bodyClass="gap-[5px]" testID="settings-agent-name-set">
      <View class={isMobile() ? "gap-2" : "flex-row gap-3"}>
        <If when={s.avatarNameSetSupported()}>
          <SettingField label={t("settings_name_set_avatars")} class="min-w-0 flex-1">
            <SettingSelect
              value={s.avatarNameSet()}
              options={options(s.agentNameSet())}
              onChange={(value) => s.setAvatarNameSet(value)}
              label={t("settings_name_set_avatars")}
              disabled={props.disabled}
              testID="settings-avatar-name-set-select"
            />
          </SettingField>
        </If>
        <If when={s.agentNameSetSupported()}>
          <SettingField label={t("settings_name_set_subagents")} class="min-w-0 flex-1">
            <SettingSelect
              value={s.agentNameSet()}
              options={options(s.avatarNameSetSupported() ? s.avatarNameSet() : "")}
              onChange={(value) => s.setAgentNameSet(value)}
              label={t("settings_name_set_subagents")}
              disabled={props.disabled}
              testID="settings-agent-name-set-select"
            />
          </SettingField>
        </If>
      </View>
      <Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground">{t("settings_agent_name_set_note")}</Text>
    </SettingsCard>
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
