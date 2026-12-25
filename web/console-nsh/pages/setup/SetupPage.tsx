// First-run setup (the Vue console's SetupView): its steps on one sheet, each its own route
// (/e/<ref>/setup/user, /appearance, /llm, /voice, /persona, then /done): how to address the user,
// the theme and the font size, the model and its credentials, optional voice input & output, and
// the agent's persona (its name, look, and soul preset or blank). Troubleshooting sends single steps
// here with ?repair=<key>; those go back to it when saved. The last page opens single steps with
// ?edit=overview; those go back to that page. setup-state.ts holds the logic.
import { SETUP_PROVIDER_CLOUDFLARE, SETUP_PROVIDER_OPENAI_COMPATIBLE, setupProviderAPIBasePlaceholder } from "../../lib/core/setup-contract.js";
import type { ImageAsset, InputRef, JSX } from "nsh";
import { Image, Scroll, Text, token, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { ChatModeSetting } from "../../components/settings/ChatModeSetting";
import { FontSizeControl } from "../../components/settings/FontSize";
import { ThemeSetting } from "../../components/settings/ThemePicker";
import { CodexAuthDialog, XAIAuthDialog } from "../../components/settings/AuthDialogs";
import { EnvManagedField } from "../../components/settings/EnvManagedField";
import { ImageUploadField } from "../../components/settings/ImageUploadField";
import { InferenceProviderPicker } from "../../components/settings/InferenceProviderPicker";
import { MissingModelDialog } from "../../components/settings/providerModelFill";
import { SecretInput } from "../../components/settings/SecretInput";
import { SetupConnectionTestDialog } from "../../components/settings/SetupConnectionTestDialog";
import { SetupPickerDialog } from "../../components/settings/SetupPickerDialog";
import { withAlpha } from "../../components/motion/color";
import { boundsFrame, type LayoutBounds, type PartLayoutListener } from "../../components/shared/partProbe";
import { BackButton, Button, Icon, Modal, SelectField, Tabs, TextField, Tip, TipButton, Toggle, type IconName } from "../../components/ui";
import { NARROW_PHONE } from "../../lib/layout";
import { PhoneBar, phoneBarRoom, underPageBar } from "../../components/frame/phoneBar";
import { isMobile } from "../../lib/shell";
import { textEnlarged, textScale } from "../../lib/stores/index.js";
import { isNetworkErrorMessage } from "../../lib/core/notices.js";
import {
  PERSONA_PROFILE_IMAGE_MAX_SOURCE_BYTES,
  PERSONA_PROFILE_IMAGE_SIZE,
  PERSONA_PROFILE_IMAGE_SOURCE_TYPES,
} from "../../lib/core/persona-profile.js";
import { DEFAULT_PROFILE_IMAGE_MARKUP } from "./default-profile-image";
import { InlineNotice } from "./InlineNotice";
import { t, useSetup, type LLMFormField, type SetupStage, type SetupState, type SoulCard, type VoiceSource } from "./setup-state";
import { CARD_CORNERS, CONTROL_CORNERS } from "../../components/corners";
import { NetworkProxyEntry } from "../../components/settings/NetworkProxySetting";

type Token = "warn" | "warn-dark" | "ok" | "ink" | "blue";

/** Each step's accent, as the Vue sheet tinted it. */
const STAGE_ACCENT: Record<SetupStage, Token> = {
  user: "ok",
  appearance: "ink",
  llm: "warn",
  voice: "blue",
  persona: "ok",
  done: "ink",
};

const NARROW = 620;

function FieldLabel(props: { children?: JSX.Element }) {
  return <Text class="font-mono text-sm text-(--text-sm) uppercase tracking-widest text-muted-foreground">{props.children}</Text>;
}

/** A labelled field of the form. */
function Field(props: { label: string; children?: JSX.Element; class?: string; testID?: string }) {
  return (
    <View class={`gap-1.75 ${props.class ?? ""}`} testID={props.testID}>
      <FieldLabel>{props.label}</FieldLabel>
      {props.children}
    </View>
  );
}

/** Two fields side by side on wide windows, one above the other on narrow ones. */
function FieldPair(props: { children?: JSX.Element }) {
  return <View class={windowSize().width <= NARROW ? "gap-2.5" : "flex-row gap-2.5"}>{props.children}</View>;
}

/** A field with a square action button at its end. */
function FieldControl(props: { children?: JSX.Element; action?: JSX.Element }) {
  return (
    <View class="flex-row items-center gap-2">
      <View class="flex-1">{props.children}</View>
      {props.action}
    </View>
  );
}

/** The sign-in button beside the provider: "Log in" while signed out, else its state's icon. */
function AuthActionButton(props: {
  state: string;
  needsLogin: boolean;
  loginLabel: string;
  title: string;
  disabled?: boolean;
  onPress: () => void;
  testID: string;
}) {
  const icon = (): IconName =>
    props.state === "signed-in" ? "PhCheckCircle" : props.state === "loading" || props.state === "refreshable" ? "PhArrowClockwise" : "PhXCircle";
  const tone = () =>
    props.needsLogin || props.state === "signed-in" || props.state === "refreshable" || props.state === "loading"
      ? { box: "border-blue-lighter bg-selection", color: "blue" as const }
      : { box: "border-danger bg-card", color: "danger" as const };
  return (
    <TipButton
      onPress={props.onPress}
      disabled={props.disabled}
      accessibilityLabel={props.title}
      testID={props.testID}
      tooltip={<Tip text={props.title} />}
      class={`min-h-9.5 min-w-9.5 flex-row items-center justify-center ${CONTROL_CORNERS} border px-3 active:opacity-80 disabled:opacity-50 ${tone().box}`}
    >
      <If when={props.needsLogin} else={<Icon name={icon()} size={16} color={tone().color} />}>
        <Text class="text-sm text-(--text-sm) font-medium text-blue">{props.loginLabel}</Text>
      </If>
    </TipButton>
  );
}

/* ---------- the model ---------- */

function LLMStage(props: { s: SetupState }) {
  const s = props.s;
  const busy = () => s.locked();
  const managed = (field: string) => s.isLLMFieldEnvManaged(field);
  const credentialField = (): LLMFormField => (s.showCloudflareAccountField() ? "cloudflare_api_token" : "api_key");
  // `placeholder` is the provider's own shape of API base, where it has one (Qwen's is per workspace).
  const textField = (field: LLMFormField, placeholderKey: string, testID: string, placeholder = "") => (
    <TextField
      value={s.llmForm()[field]}
      onChange={(value) => s.setLLMField(field, value)}
      onSubmit={() => void s.saveLLM()}
      placeholder={placeholder || t(placeholderKey)}
      disabled={busy()}
      testID={testID}
    />
  );
  const secretField = (field: LLMFormField, placeholderKey: string, testID: string) => (
    <SecretInput
      value={s.llmForm()[field]}
      onChange={(value) => s.setLLMField(field, value)}
      status={s.llmSecretFields()?.[field] ?? null}
      revealPath={s.setupSecretRevealPath(field)}
      placeholder={t(placeholderKey)}
      disabled={busy() || !s.llmSecretEditable(field)}
      testID={testID}
    />
  );
  const providerPicker = () => (
    <If when={!s.providerManagedField()} else={<EnvManagedField name={s.llmFieldManagedHeadline(s.providerManagedField())} />}>
      <InferenceProviderPicker
        value={s.providerItem()?.value || ""}
        items={s.providerItems()}
        placeholder={t("settings_agent_provider_placeholder")}
        disabled={busy()}
        onChange={(item) => s.onProviderChange(item)}
        testID="setup-provider"
      />
    </If>
  );
  return (
    <View class="gap-2.5 p-2" testID="setup-form-llm">
      <Field label={t("settings_agent_provider_label")}>
        <If when={s.providerHasAuthAction()} else={providerPicker()}>
          <FieldControl
            action={
              <>
                <If when={s.showCodexOAuthFields()}>
                  <AuthActionButton
                    state={s.codexAuthButtonState()}
                    needsLogin={s.codexAuthNeedsLogin()}
                    loginLabel={t("settings_codex_auth_login_codex")}
                    title={s.codexAuthButtonTitle()}
                    disabled={s.codexAuthDisabled()}
                    onPress={() => void s.openCodexAuthDialog()}
                    testID="setup-codex-auth"
                  />
                </If>
                <If when={s.showXAIOAuthFields()}>
                  <AuthActionButton
                    state={s.xai.xaiAuthButtonState()}
                    needsLogin={s.xai.xaiAuthNeedsLogin()}
                    loginLabel={t("settings_xai_auth_login")}
                    title={s.xai.xaiAuthButtonTitle()}
                    disabled={busy()}
                    onPress={() => void s.xai.openXAIAuthDialog()}
                    testID="setup-xai-auth"
                  />
                </If>
              </>
            }
          >
            {providerPicker()}
          </FieldControl>
        </If>
      </Field>

      <If when={s.showEndpointField()}>
        <Field label={t("settings_agent_endpoint_label")}>
          <If when={!managed("endpoint")} else={<EnvManagedField name={s.llmFieldManagedHeadline("endpoint")} />}>
            <FieldControl
              action={
                <Button
                  variant="outlined"
                  size="md"
                  iconOnly
                  icon="PhLink"
                  title={t("setup_llm_api_base_picker_title")}
                  disabled={!s.showOpenAICompatibleHelpers() || busy()}
                  onPress={s.openAPIBasePicker}
                  testID="setup-api-base-picker"
                />
              }
            >
              {textField("endpoint", "settings_agent_endpoint_placeholder", "setup-endpoint", setupProviderAPIBasePlaceholder(s.providerChoice()))}
            </FieldControl>
          </If>
        </Field>
      </If>

      <If when={s.showCloudflareAccountField()}>
        <Field label={t("settings_agent_cloudflare_account_label")}>
          <If
            when={!managed("cloudflare_account_id")}
            else={<EnvManagedField name={s.llmFieldManagedHeadline("cloudflare_account_id")} />}
          >
            {textField("cloudflare_account_id", "settings_agent_cloudflare_account_placeholder", "setup-cloudflare-account")}
          </If>
        </Field>
      </If>

      <If when={s.showBedrockFields()}>
        <Field label={t("settings_agent_bedrock_aws_key_label")}>
          <If when={!managed("bedrock_aws_key")} else={<EnvManagedField name={s.llmFieldManagedHeadline("bedrock_aws_key")} />}>
            {secretField("bedrock_aws_key", "settings_agent_bedrock_aws_key_placeholder", "setup-bedrock-key")}
          </If>
        </Field>
        <Field label={t("settings_agent_bedrock_aws_secret_label")}>
          <If when={!managed("bedrock_aws_secret")} else={<EnvManagedField name={s.llmFieldManagedHeadline("bedrock_aws_secret")} />}>
            {secretField("bedrock_aws_secret", "settings_agent_bedrock_aws_secret_placeholder", "setup-bedrock-secret")}
          </If>
        </Field>
        <FieldPair>
          <Field label={t("settings_agent_bedrock_region_label")} class="flex-1">
            <If when={!managed("bedrock_region")} else={<EnvManagedField name={s.llmFieldManagedHeadline("bedrock_region")} />}>
              {textField("bedrock_region", "settings_agent_bedrock_region_placeholder", "setup-bedrock-region")}
            </If>
          </Field>
          <Field label={t("settings_agent_bedrock_model_arn_label")} class="flex-1">
            <If when={!managed("bedrock_model_arn")} else={<EnvManagedField name={s.llmFieldManagedHeadline("bedrock_model_arn")} />}>
              {textField("bedrock_model_arn", "settings_agent_bedrock_model_arn_placeholder", "setup-bedrock-arn")}
            </If>
          </Field>
        </FieldPair>
      </If>

      <If when={s.showCredentialFields()}>
        <Field label={t(s.credentialLabelKey())}>
          <If when={!managed(credentialField())} else={<EnvManagedField name={s.llmFieldManagedHeadline(credentialField())} />}>
            <If
              when={s.showCloudflareAccountField()}
              else={secretField("api_key", s.credentialPlaceholderKey(), "setup-api-key")}
            >
              {secretField("cloudflare_api_token", s.credentialPlaceholderKey(), "setup-cloudflare-token")}
            </If>
          </If>
          <If when={s.credentialHelp()}>
            {(help) => (
              <View class="min-h-4 flex-row items-center justify-end">
                <If
                  when={help().url}
                  else={
                    <Text class="text-xs text-(--text-xs) text-muted-foreground">{t(s.credentialHintPlainKey(), { provider: help().title })}</Text>
                  }
                >
                  <BaseButton
                    onPress={() => s.openExternal(String(help().url))}
                    accessibilityLabel={`${s.credentialHelpParts()?.before ?? ""}${help().title}${s.credentialHelpParts()?.after ?? ""}`}
                    testID="setup-credential-help"
                    class={`group min-h-4 flex-row items-center gap-1.5 ${textEnlarged() ? "min-w-0 shrink" : ""}`}
                  >
                    <Text class={`${textEnlarged() ? "min-w-0 shrink text-right" : ""} text-xs text-(--text-xs) text-muted-foreground group-hover:text-foreground`}>
                      {s.credentialHelpParts()?.before}
                      <Text class={`font-semibold text-${STAGE_ACCENT.llm}`}>{help().title}</Text>
                      {s.credentialHelpParts()?.after}
                    </Text>
                    <Icon name="PhArrowUpRight" size={13} color="muted-foreground" />
                  </BaseButton>
                </If>
              </View>
            )}
          </If>
        </Field>
      </If>

      <Field label={t("settings_agent_model_label")}>
        <If when={!managed("model")} else={<EnvManagedField name={s.llmFieldManagedHeadline("model")} />}>
          <FieldControl
            action={
              <Button
                variant="outlined"
                size="md"
                iconOnly
                icon="PhMagnifyingGlass"
                title={t("setup_llm_model_picker_title")}
                disabled={s.modelLookupDisabled()}
                onPress={() => void s.openModelPicker()}
                testID="setup-model-picker"
              />
            }
          >
            {textField("model", "settings_agent_model_placeholder", "setup-model")}
          </FieldControl>
        </If>
      </Field>

      <StageError s={s} />

      <StageActions
        s={s}
        disabled={s.llmSaveDisabled()}
        onPress={() => void s.saveLLM()}
        extraAction={
          <Button
            variant="outlined"
            size="md"
            pill
            label="Test"
            disabled={s.testConnectionDisabled()}
            onPress={() => void s.openTestConnection()}
            class={textEnlarged() ? "" : "min-w-22"}
            testID="setup-test-connection"
          />
        }
      />
    </View>
  );
}

function StageError(props: { s: SetupState }) {
  return (
    <>
      <If when={props.s.err() && !isNetworkErrorMessage(props.s.err())}>
        <InlineNotice type="error" text={props.s.err()} class="mt-0.5" testID="setup-error" />
      </If>
      {/* The saved values did not load, so the step cannot be saved: read them again. */}
      <If when={props.s.loadFailed()}>
        <Button
          variant="outlined"
          size="xs"
          label={t("setup_action_retry")}
          disabled={props.s.loading()}
          onPress={props.s.reloadStage}
          testID="setup-load-retry"
        />
      </If>
      {/* The step is saved, but what comes after it did not load: look again. */}
      <If when={props.s.nextBlocked()}>
        <Button
          variant="outlined"
          size="xs"
          label={t("setup_action_retry")}
          disabled={props.s.locked()}
          onPress={props.s.retryNext}
          testID="setup-next-retry"
        />
      </If>
      {/* The settings changed under the form: a save is refused until they are read again, which
          drops what is typed, so it waits for the user to say so. */}
      <If when={props.s.saveConflict()}>
        <Button
          variant="outlined"
          size="xs"
          label={t("setup_action_load_saved")}
          disabled={props.s.locked()}
          onPress={props.s.reloadStage}
          testID="setup-conflict-reload"
        />
      </If>
    </>
  );
}

/**
 * A step's last row: back at its left, on at its right, whatever the width. A step edited from the
 * last page has Save alone. These three labels are English in every language.
 */
export function StageActions(props: {
  s: Pick<SetupState, "showPrevious" | "inOverviewEdit" | "loading" | "saving" | "goPrevious">;
  disabled: boolean;
  onPress: () => void;
  submitLabel?: string;
  submitVariant?: "primary" | "outlined";
  extraAction?: JSX.Element;
  /** For tests: where the row's buttons lie in it. */
  onPartLayout?: PartLayoutListener;
}) {
  const s = props.s;
  const report = (name: string) => (event: LayoutBounds) => props.onPartLayout?.(name, boundsFrame(event));
  return (
    <View class="mt-1.5 flex-row items-center gap-2.5" onLayout={report("row")} testID="setup-actions">
      <If when={s.showPrevious()}>
        <Button variant="outlined" size="md" pill label="Previous" disabled={s.saving()} onPress={s.goPrevious} onLayout={report("previous")} testID="setup-previous" />
      </If>
      <View class="min-w-0 flex-1" />
      {props.extraAction}
      <Button
        variant={s.inOverviewEdit() ? "primary" : (props.submitVariant ?? "primary")}
        size="md"
        pill
        label={s.inOverviewEdit() ? "Save" : (props.submitLabel ?? "Next")}
        loading={s.loading() || s.saving()}
        disabled={props.disabled}
        onPress={props.onPress}
        class={textEnlarged() ? "" : "min-w-24"}
        onLayout={report("submit")}
        testID="setup-submit"
      />
    </View>
  );
}

/* ---------- the user's name ---------- */

/** The first page: one field for how to address the Console's user, saved by Next. */
function UserStage(props: { s: SetupState }) {
  const s = props.s;
  return (
    <View class="gap-2.5 p-2" testID="setup-form-user">
      <Field label={t("setup_user_name_label")}>
        <TextField
          value={s.userNameDraft()}
          onChange={s.setUserName}
          onSubmit={() => void s.saveUser()}
          placeholder={t("setup_user_name_placeholder")}
          accessibilityLabel={t("setup_user_name_label")}
          disabled={s.locked()}
          testID="setup-user-name"
          inputRef={(node) => s.setFocusUserName(() => node.focus())}
        />
        <If when={s.userNameError()}>
          <View role="alert" testID="setup-user-name-error">
            <Text class="text-sm text-(--text-sm) text-danger">{s.userNameError()}</Text>
          </View>
        </If>
      </Field>

      <StageError s={s} />

      <StageActions s={s} disabled={s.userSaveDisabled()} onPress={() => void s.saveUser()} />
    </View>
  );
}

/* ---------- the appearance ---------- */

/** The font size, the theme and the chat's mode (each one row that opens its dialog, as in Settings), shown and kept as they are chosen: Next saves nothing. */
function AppearanceStage(props: { s: SetupState }) {
  const s = props.s;
  return (
    <View class="gap-5 p-2" testID="setup-form-appearance">
      <View class="gap-2.5" testID="setup-appearance-font-size">
        <FieldLabel>{t("settings_font_size_title")}</FieldLabel>
        <FontSizeControl />
      </View>
      <View class="gap-2.5" testID="setup-appearance-theme">
        <FieldLabel>{t("settings_theme_title")}</FieldLabel>
        <ThemeSetting field />
      </View>
      <View class="gap-2.5" testID="setup-appearance-chat-mode">
        <FieldLabel>{t("settings_chat_mode_title")}</FieldLabel>
        <ChatModeSetting field />
      </View>
      <StageError s={s} />
      <StageActions s={s} disabled={false} onPress={() => void s.continueFromAppearance()} />
    </View>
  );
}

/* ---------- voice (optional step 4) ---------- */

function VoiceCardShell(props: {
  icon: IconName;
  title: string;
  note: string;
  enabled: boolean;
  disabled?: boolean;
  onToggle: (enabled: boolean) => void;
  toggleTestID: string;
  testID: string;
  children?: JSX.Element;
}) {
  return (
    <View
      class={`${CARD_CORNERS} border ${props.enabled ? "border-line" : "border-line-faint"} bg-card overflow-hidden`}
      testID={props.testID}
    >
      <View class="flex-row items-center justify-between gap-3.5 px-4 py-3.5">
        <View class="min-w-0 flex-1 flex-row items-start gap-3">
          <View
            class={`mt-0.5 size-8.5 shrink-0 items-center justify-center ${CONTROL_CORNERS} border ${
              props.enabled ? "border-blue-lighter bg-selection" : "border-line-soft bg-paper"
            }`}
          >
            <Icon name={props.icon} size={17} color={props.enabled ? "blue" : "subtle"} />
          </View>
          <View class="min-w-0 flex-1 gap-0.5">
            <Text class="text-sm text-(--text-sm) font-semibold text-foreground">{props.title}</Text>
            <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground">{props.note}</Text>
          </View>
        </View>
        <Toggle
          hideLabel
          label={props.title}
          checked={props.enabled}
          disabled={props.disabled}
          onChange={props.onToggle}
          testID={props.toggleTestID}
        />
      </View>
      <If when={props.enabled}>
        <View class="gap-3 border-t border-line-faint bg-paper/35 px-4 py-3.5">{props.children}</View>
      </If>
    </View>
  );
}

function VoiceStage(props: { s: SetupState }) {
  const s = props.s;
  const busy = () => s.locked();
  const stt = () => s.voiceDraft().stt;
  const tts = () => s.voiceDraft().tts;
  const sttReusing = () => s.voiceCanReuseSTT() && stt().source === "reuse";
  const ttsReusing = () => s.voiceCanReuseTTS() && tts().source === "reuse";
  const sttSourceTabs = () => [
    { id: "reuse", label: t("setup_voice_source_reuse", { provider: s.voiceDefaultProviderLabel() }) },
    { id: "custom", label: t("setup_voice_source_custom") },
  ];

  return (
    <View class="gap-3 p-2" testID="setup-form-voice">
      {/* 1. Voice Input (Speech-to-Text / Transcription) */}
      <VoiceCardShell
        icon="PhMicrophone"
        title={t("setup_voice_stt_title")}
        note={t("setup_voice_stt_note")}
        enabled={stt().enabled}
        disabled={busy()}
        onToggle={s.setVoiceSTTEnabled}
        toggleTestID="setup-voice-stt-toggle"
        testID="setup-voice-stt"
      >
        <If when={s.voiceCanReuseSTT()}>
          <Tabs
            narrow
            items={sttSourceTabs()}
            value={stt().source}
            onChange={(id) => !busy() && s.setVoiceSTTSource(id as VoiceSource)}
            testID="setup-voice-stt-source"
          />
        </If>

        <If
          when={sttReusing()}
          else={
            <View class="gap-2.5">
              <Field label={t("settings_agent_provider_label")}>
                <InferenceProviderPicker
                  value={stt().provider}
                  items={s.voiceSTTProviderItems()}
                  placeholder={t("settings_agent_provider_placeholder")}
                  disabled={busy()}
                  onChange={(item) => s.setVoiceSTTProvider(item?.value || "openai")}
                  testID="setup-voice-stt-provider"
                />
              </Field>
              <If when={stt().provider === SETUP_PROVIDER_OPENAI_COMPATIBLE}>
                <Field label={t("settings_agent_endpoint_label")}>
                  <TextField
                    value={stt().endpoint}
                    onChange={(v) => s.setVoiceSTTField("endpoint", v)}
                    placeholder={setupProviderAPIBasePlaceholder(stt().provider) || t("settings_agent_endpoint_placeholder")}
                    disabled={busy()}
                    testID="setup-voice-stt-endpoint"
                  />
                </Field>
              </If>
              <If
                when={stt().provider === SETUP_PROVIDER_CLOUDFLARE}
                else={
                  <Field label={t("settings_agent_api_key_label")}>
                    <SecretInput
                      value={stt().apiKey}
                      onChange={(v) => s.setVoiceSTTField("apiKey", v)}
                      status={stt().secretFields?.api_key ?? null}
                      placeholder={t("settings_agent_api_key_placeholder")}
                      disabled={busy()}
                      testID="setup-voice-stt-api-key"
                    />
                  </Field>
                }
              >
                <FieldPair>
                  <Field label={t("settings_agent_cloudflare_account_id_label")} class="flex-1">
                    <TextField
                      value={stt().cloudflareAccountId}
                      onChange={(v) => s.setVoiceSTTField("cloudflareAccountId", v)}
                      placeholder={t("settings_agent_cloudflare_account_id_placeholder")}
                      disabled={busy()}
                      testID="setup-voice-stt-cf-account"
                    />
                  </Field>
                  <Field label={t("settings_agent_cloudflare_api_token_label")} class="flex-1">
                    <SecretInput
                      value={stt().cloudflareApiToken}
                      onChange={(v) => s.setVoiceSTTField("cloudflareApiToken", v)}
                      status={stt().secretFields?.cloudflare_api_token ?? null}
                      placeholder={t("settings_agent_cloudflare_api_token_placeholder")}
                      disabled={busy()}
                      testID="setup-voice-stt-cf-token"
                    />
                  </Field>
                </FieldPair>
              </If>
            </View>
          }
        >
          <Text class="text-xs text-(--text-xs) text-muted-foreground">
            {t("setup_voice_reuse_hint", { provider: s.voiceDefaultProviderLabel() })}
          </Text>
        </If>

        <Field label={t("setup_voice_model_label")}>
          <FieldControl
            action={
              <Button
                variant="outlined"
                size="md"
                iconOnly
                icon="PhMagnifyingGlass"
                title={t("setup_llm_model_picker_title")}
                disabled={busy()}
                onPress={() => s.openVoiceModelPicker("stt")}
                testID="setup-voice-stt-model-picker"
              />
            }
          >
            <TextField
              value={stt().model}
              onChange={(v) => s.setVoiceSTTField("model", v)}
              placeholder="gpt-4o-mini-transcribe"
              disabled={busy()}
              testID="setup-voice-stt-model"
            />
          </FieldControl>
        </Field>
      </VoiceCardShell>

      {/* 2. Voice Output (Text-to-Speech / Realtime Speech) */}
      <VoiceCardShell
        icon="PhWaveform"
        title={t("setup_voice_tts_title")}
        note={t("setup_voice_tts_note")}
        enabled={tts().enabled}
        disabled={busy()}
        onToggle={s.setVoiceTTSEnabled}
        toggleTestID="setup-voice-tts-toggle"
        testID="setup-voice-tts"
      >
        <If when={s.voiceCanReuseTTS()}>
          <Tabs
            narrow
            items={sttSourceTabs()}
            value={tts().source}
            onChange={(id) => !busy() && s.setVoiceTTSSource(id as VoiceSource)}
            testID="setup-voice-tts-source"
          />
        </If>

        <If
          when={ttsReusing()}
          else={
            <View class="gap-2.5">
              <Field label={t("settings_agent_provider_label")}>
                <InferenceProviderPicker
                  value={tts().provider}
                  items={s.voiceTTSProviderItems()}
                  placeholder={t("settings_agent_provider_placeholder")}
                  disabled={busy()}
                  onChange={(item) => s.setVoiceTTSProvider(item?.value || "openai")}
                  testID="setup-voice-tts-provider"
                />
              </Field>
              <If when={tts().provider === SETUP_PROVIDER_OPENAI_COMPATIBLE}>
                <Field label={t("settings_agent_endpoint_label")}>
                  <TextField
                    value={tts().endpoint}
                    onChange={(v) => s.setVoiceTTSField("endpoint", v)}
                    placeholder={setupProviderAPIBasePlaceholder(tts().provider) || t("settings_agent_endpoint_placeholder")}
                    disabled={busy()}
                    testID="setup-voice-tts-endpoint"
                  />
                </Field>
              </If>
              <Field label={t("settings_agent_api_key_label")}>
                <SecretInput
                  value={tts().apiKey}
                  onChange={(v) => s.setVoiceTTSField("apiKey", v)}
                  status={tts().secretFields?.api_key ?? null}
                  placeholder={t("settings_agent_api_key_placeholder")}
                  disabled={busy()}
                  testID="setup-voice-tts-api-key"
                />
              </Field>
            </View>
          }
        >
          <Text class="text-xs text-(--text-xs) text-muted-foreground">
            {t("setup_voice_reuse_hint", { provider: s.voiceDefaultProviderLabel() })}
          </Text>
        </If>

        <FieldPair>
          <Field label={t("setup_voice_model_label")} class="flex-1">
            <FieldControl
              action={
                <Button
                  variant="outlined"
                  size="md"
                  iconOnly
                  icon="PhMagnifyingGlass"
                  title={t("setup_llm_model_picker_title")}
                  disabled={busy()}
                  onPress={() => s.openVoiceModelPicker("tts")}
                  testID="setup-voice-tts-model-picker"
                />
              }
            >
              <TextField
                value={tts().model}
                onChange={(v) => s.setVoiceTTSField("model", v)}
                placeholder="gpt-realtime-2.1-mini"
                disabled={busy()}
                testID="setup-voice-tts-model"
              />
            </FieldControl>
          </Field>
          <Field label={t("setup_voice_voice_label")} class="flex-1">
            <SelectField
              items={s.voiceSpeechVoices()}
              value={s.voiceDraft().ttsVoice}
              onChange={(v) => s.setVoiceTTSVoice(v)}
              disabled={busy()}
              testID="setup-voice-tts-voice"
            />
          </Field>
        </FieldPair>
      </VoiceCardShell>

      <StageError s={s} />

      <StageActions
        s={s}
        disabled={s.voiceSaveDisabled()}
        submitLabel={s.voiceAnyEnabled() ? "Next" : "Skip"}
        submitVariant={s.voiceAnyEnabled() ? "primary" : "outlined"}
        onPress={() => void s.saveVoice()}
        extraAction={
          <Button
            variant="outlined"
            size="md"
            pill
            label="Test"
            disabled={s.voiceTestDisabled()}
            onPress={() => void s.openVoiceTestConnection()}
            class={textEnlarged() ? "" : "min-w-22"}
            testID="setup-voice-test"
          />
        }
      />
    </View>
  );
}

/* ---------- the persona & soul ---------- */

function SoulMark(props: { card: SoulCard; size?: number }) {
  const side = () => props.size ?? 24;
  return (
    <View
      accessibilityElementsHidden
      class={`shrink-0 items-center justify-center overflow-hidden ${CONTROL_CORNERS} border ${
        props.card.blank || props.card.existing ? "border-dashed border-line" : "border-line-soft"
      } bg-paper`}
      style={{ width: side(), height: side() }}
    >
      <If
        when={props.card.faceSrc}
        else={<Icon name={(props.card.icon || "PhFile") as IconName} size={Math.round(side() * 0.56)} color="subtle" />}
      >
        <Image class="overflow-hidden" src={props.card.faceSrc as ImageAsset} style={{ width: side(), height: side() }} />
      </If>
    </View>
  );
}

function soulGridColumns() {
  if (isMobile()) return windowSize().width < NARROW_PHONE * textScale() && textScale() > 1 ? "grid-cols-1" : "grid-cols-1";
  return "grid-cols-2";
}

function SoulPickerCard(props: { card: SoulCard; selected: boolean; disabled?: boolean; onPick: () => void }) {
  return (
    <View class="min-w-0">
      <BaseButton
        selected={props.selected}
        disabled={props.disabled}
        onPress={props.onPick}
        accessibilityLabel={props.card.title}
        testID={`setup-soul-${props.card.id}`}
        class={`min-h-14 flex-1 flex-row items-center gap-3 ${CARD_CORNERS} border px-3 py-2.5 hover:bg-hover active:bg-selection disabled:opacity-50 ${
          props.selected ? "border-blue bg-selection" : "border-line-faint bg-card"
        }`}
      >
        <SoulMark card={props.card} size={34} />
        <View class="min-w-0 flex-1 gap-0.5">
          <Text class="text-sm text-(--text-sm) font-semibold text-foreground">{props.card.title}</Text>
          <If when={props.card.note}>
            <Text class="text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground">{props.card.note}</Text>
          </If>
        </View>
        <If when={props.selected}>
          <View class="size-5 shrink-0 items-center justify-center rounded-full bg-primary" testID="setup-soul-current">
            <Icon name="PhCheck" size={12} color="primary-foreground" />
          </View>
        </If>
      </BaseButton>
    </View>
  );
}

/** Compact 44pt field row & dialog for choosing a preset Soul or starting blank. */
function SoulSettingField(props: { s: SetupState }) {
  const s = props.s;
  const current = () => s.selectedSoulCard();
  const isCardSelected = (card: SoulCard) => {
    if (card.blank) return s.soulChoiceKind() === "blank";
    if (card.existing) return s.soulChoiceKind() === "existing";
    return s.soulChoiceKind() === "preset" && s.soulPresetId() === card.id;
  };
  return (
    <View testID="setup-soul">
      <BaseButton
        disabled={s.locked()}
        onPress={s.openSoulDialog}
        accessibilityLabel={`${t("setup_soul_field_label")}, ${current().title}`}
        testID="setup-soul-row"
        class={`min-h-11 flex-row items-center gap-2.5 ${CONTROL_CORNERS} border border-input bg-field px-2.5 hover:border-ring disabled:opacity-50`}
      >
        <SoulMark card={current()} size={24} />
        <Text class="shrink-0 text-sm text-(--text-sm) font-medium text-foreground" testID="setup-soul-name">
          {current().title}
        </Text>
        <If when={current().note}>
          <Text class="min-w-0 flex-1 text-xs text-(--text-xs) text-muted-foreground" style={{ numberOfLines: 1 }}>
            {current().note}
          </Text>
        </If>
        <If when={!current().note}>
          <View class="flex-1" />
        </If>
        <Icon name="PhCaretDown" size={12} color="muted-foreground" />
      </BaseButton>

      <Modal open={s.soulDialogOpen()} onClose={s.closeSoulDialog} title={t("setup_soul_dialog_title")} size="md" testID="setup-soul-dialog">
        <View class="gap-4">
          <View class="gap-2" testID="setup-soul-presets-group">
            <Text class="font-mono text-xs text-(--text-xs) uppercase text-muted-foreground">
              {`${t("setup_soul_group_presets")} · ${s.soulPresetCards().length}`}
            </Text>
            <View class={`grid gap-2.5 ${soulGridColumns()}`}>
              <Each of={s.soulPresetCards()} key={(card) => card.id}>
                {(card) => (
                  <SoulPickerCard
                    card={card()}
                    selected={isCardSelected(card())}
                    disabled={s.locked()}
                    onPick={() => s.pickSoulChoice(card().id)}
                  />
                )}
              </Each>
            </View>
          </View>
          <View class="gap-2" testID="setup-soul-other-group">
            <Text class="font-mono text-xs text-(--text-xs) uppercase text-muted-foreground">
              {`${t("setup_soul_group_other")} · ${s.soulOtherCards().length}`}
            </Text>
            <View class={`grid gap-2.5 ${soulGridColumns()}`}>
              <Each of={s.soulOtherCards()} key={(card) => card.id}>
                {(card) => (
                  <SoulPickerCard
                    card={card()}
                    selected={isCardSelected(card())}
                    disabled={s.locked()}
                    onPick={() => s.pickSoulChoice(card().id)}
                  />
                )}
              </Each>
            </View>
          </View>
        </View>
      </Modal>
    </View>
  );
}

function PersonaStage(props: { s: SetupState }) {
  const s = props.s;
  const field = (name: "name" | "emoji" | "creature", placeholderKey: string, testID: string, ref?: (node: InputRef) => void) => (
    <TextField
      value={s.personaForm()[name]}
      onChange={(value) => s.setPersonaField(name, value)}
      onSubmit={() => void s.savePersona()}
      placeholder={t(placeholderKey)}
      disabled={s.locked()}
      testID={testID}
      inputRef={ref}
    />
  );
  return (
    <View class="gap-2.5 p-2" testID="setup-form-persona">
      <Field label={t("settings_persona_profile_image_title")}>
        <View style={{ maxWidth: 520 }}>
          <ImageUploadField
            previewUrl={s.personaProfileImageURL()}
            defaultMarkup={DEFAULT_PROFILE_IMAGE_MARKUP}
            disabled={s.locked() || s.profileImageUnknown()}
            busy={s.personaProfileImageBusy()}
            crop
            outputSize={PERSONA_PROFILE_IMAGE_SIZE}
            outputType="image/webp"
            outputQuality={0.9}
            accept="image/png,image/jpeg,image/webp"
            allowedTypes={Array.from(PERSONA_PROFILE_IMAGE_SOURCE_TYPES as Set<string>)}
            maxBytes={PERSONA_PROFILE_IMAGE_MAX_SOURCE_BYTES}
            dialogTitle={t("settings_persona_profile_image_title")}
            onSave={(image) => void s.savePersonaProfileImage(image)}
            onDelete={() => void s.deletePersonaProfileImage()}
            testID="setup-profile-image"
          />
        </View>
        {/* The picture alone did not load: it is not replaced unseen, and the rest can go on. */}
        <If when={s.profileImageUnknown() && !s.loading()}>
          <View class="flex-row flex-wrap items-center gap-2" testID="setup-profile-image-unknown">
            <Text class="min-w-0 shrink text-sm text-(--text-sm) text-danger">{t("msg_load_failed")}</Text>
            <Button
              variant="outlined"
              size="xs"
              label={t("setup_action_retry")}
              disabled={s.locked() || s.personaProfileImageBusy()}
              onPress={() => void s.reloadPersonaProfileImage()}
              testID="setup-profile-image-retry"
            />
          </View>
        </If>
      </Field>
      <Field label={t("setup_identity_name_label")}>
        <FieldControl
          action={
            <Button
              variant="outlined"
              size="md"
              iconOnly
              icon="PhDiceFive"
              title={t("setup_persona_randomize")}
              disabled={s.locked()}
              onPress={s.fillRandomPersona}
              testID="setup-persona-random"
            />
          }
        >
          {field("name", "setup_identity_name_placeholder", "setup-persona-name", (node) => s.setFocusPersonaName(() => node.focus()))}
        </FieldControl>
      </Field>
      <FieldPair>
        <Field label={t("setup_identity_emoji_label")} class="flex-1">
          {field("emoji", "setup_identity_emoji_placeholder", "setup-persona-emoji")}
        </Field>
        <Field label={t("setup_identity_creature_label")} class="flex-1">
          {field("creature", "setup_identity_creature_placeholder", "setup-persona-creature")}
        </Field>
      </FieldPair>
      <Field label={t("setup_identity_vibe_label")}>
        <TextField
          value={s.personaForm().vibe}
          onChange={(value) => s.setPersonaField("vibe", value)}
          multiline
          rows={3}
          placeholder={t("setup_identity_vibe_placeholder")}
          disabled={s.locked()}
          testID="setup-persona-vibe"
          inputClass="min-h-24"
        />
      </Field>
      <Field label={t("setup_soul_field_label")}>
        <SoulSettingField s={s} />
      </Field>

      <StageError s={s} />

      <StageActions s={s} disabled={s.personaSaveDisabled()} onPress={() => void s.savePersona()} />
    </View>
  );
}

/* ---------- done ---------- */

function DoneStage(props: { s: SetupState }) {
  const s = props.s;
  const accent = STAGE_ACCENT.done;
  return (
    <View class="gap-2.5 p-2" testID="setup-form-done">
      <View class="gap-2.5">
        <FieldLabel>{t("setup_done_status_label")}</FieldLabel>
        <View class="border-t border-line-faint">
          <Each of={s.doneStatusItems()} key={(item) => item.stage}>
            {(item) => (
              <View class={`flex-row items-center justify-between gap-3 ${textEnlarged() ? "flex-wrap gap-y-1" : ""} border-b border-line-faint py-2.75`}>
                <View class="min-w-0 shrink flex-row items-center gap-2">
                  <Icon name={item().icon as IconName} size={16} color="muted-foreground" />
                  <Text class="min-w-0 shrink font-mono text-xs text-(--text-xs) uppercase tracking-widest text-muted-foreground">{item().key}</Text>
                </View>
                <View class={`min-w-0 shrink flex-row items-center gap-2.5 ${textEnlarged() ? "ml-auto" : ""}`}>
                  <View class="min-w-0 shrink" testID={`setup-done-value-${item().stage}`}>
                    <Text class={`text-sm text-(--text-sm) font-semibold text-${accent}`} style={{ numberOfLines: textEnlarged() ? 0 : 1 }}>
                      {item().value}</Text>
                  </View>
                  <Button
                    variant="plain"
                    size="xs"
                    iconOnly
                    icon="PhPencilSimple"
                    title={item().action}
                    onPress={() => s.editStage(item().stage)}
                    testID={`setup-done-edit-${item().stage}`}
                  />
                </View>
              </View>
            )}
          </Each>
        </View>
      </View>
      <StageError s={s} />
      <View class="mt-1.5 flex-row justify-center">
        <Button
          variant="primary"
          size="md"
          pill
          label={t("setup_action_enter_chat")}
          onPress={() => void s.enterChat()}
          class="min-w-33 justify-center"
          testID="setup-enter-chat"
        />
      </View>
    </View>
  );
}

/* ---------- the sheet ---------- */

export function SetupPage() {
  const s = useSetup();
  const accent = () => STAGE_ACCENT[s.stageMeta().tone];
  const narrow = () => windowSize().width <= NARROW;
  return (
    <View class="flex-1" testID="setup-page">
      {/* Opened again from Settings, on a phone: the way back is the floating bar's circle, and the
          page scrolls on under it (components/frame/phoneBar.tsx). */}
      <If when={s.inReentryMode() && isMobile()}>
        <PhoneBar
          testID="setup-reentry"
          back={<BackButton title={t("setup_action_back_to_settings")} onPress={() => void s.backToSettings()} testID="setup-back-to-settings" />}
        />
      </If>
      <Scroll
        class="flex-1"
        contentClass={`grow items-center justify-center ${narrow() ? "p-4" : "p-6"}`}
        style={s.inReentryMode() && isMobile() ? underPageBar() : undefined}
      >
        <If when={s.inReentryMode() && isMobile()}>
          <View class="self-stretch" style={{ height: Math.max(0, phoneBarRoom() - (narrow() ? 16 : 24)), marginBottom: 12 }} accessibilityElementsHidden />
        </If>
        {/* Opened again from Settings on a wide window: the way back, above the panel and as wide as it. */}
        <If when={s.inReentryMode() && !isMobile()}>
          <View class="mb-3 w-full flex-row" style={{ maxWidth: 640 }} testID="setup-reentry">
            <BackButton
              title={t("setup_action_back_to_settings")}
              onPress={() => void s.backToSettings()}
              testID="setup-back-to-settings"
            />
          </View>
        </If>
        <View
          // Vue's boxed AppSection: paper at 70%, the page's grid faintly through it.
          class={`w-full ${CARD_CORNERS} border border-line-faint bg-paper/70 ${narrow() ? "p-3" : "p-4.5"}`}
          style={{ maxWidth: 640 }}
          testID={`setup-stage-${s.routeStage()}`}
        >
          <View class="gap-2 p-2">
            {/* The desktop app's network proxy, at the card's top right on every step (nothing
                there in a browser or the phone app): the steps that reach a model provider may
                need it, and it is the host's own setting, not the console's. */}
            <View class="flex-row items-center justify-between gap-2">
              <Text class="min-w-0 shrink font-mono text-xs text-(--text-xs) uppercase tracking-wide text-muted-foreground" testID="setup-kicker">
                {s.stageKicker()}
              </Text>
              <View class="-my-1 -mr-2 shrink-0">
                <NetworkProxyEntry />
              </View>
            </View>
            <View class="flex-row gap-1.5" accessibilityElementsHidden>
              <Each of={s.progressSteps()} key={(step) => step.index}>
                {(step) => <View class={`h-1 flex-1 rounded-full ${step().active ? `bg-${accent()}` : "bg-line-faint"}`} />}
              </Each>
            </View>
            <Text role="header" class="text-3xl text-(--text-3xl) font-semibold text-foreground" style={{ maxWidth: narrow() ? undefined : 360 }}>
              {s.stageTitle()}
            </Text>
            <If when={s.stageIntro()}>
              <Text class="text-base text-(--text-base) text-muted-foreground">{s.stageIntro()}</Text>
            </If>
          </View>

          <Each of={[s.routeStage()]} key={(stage) => stage}>
            {(stage) =>
              stage() === "user" ? (
                <UserStage s={s} />
              ) : stage() === "appearance" ? (
                <AppearanceStage s={s} />
              ) : stage() === "llm" ? (
                <LLMStage s={s} />
              ) : stage() === "voice" ? (
                <VoiceStage s={s} />
              ) : stage() === "persona" ? (
                <PersonaStage s={s} />
              ) : (
                <DoneStage s={s} />
              )
            }
          </Each>
        </View>
      </Scroll>

      <SetupPickerDialog
        open={s.apiBasePickerOpen()}
        onOpenChange={(open) => s.apiBasePickerOpen.set(open)}
        items={s.apiBasePickerItems()}
        loading={false}
        error=""
        title={t("setup_llm_api_base_picker_title")}
        filterPlaceholder={t("setup_llm_api_base_picker_filter_placeholder")}
        emptyText={t("setup_llm_api_base_picker_empty")}
        onSelect={(item) => s.applyAPIBaseOption(item)}
      />
      <MissingModelDialog fill={s.modelFill} />
      <SetupPickerDialog
        open={s.modelPickerOpen()}
        onOpenChange={(open) => s.modelPickerOpen.set(open)}
        items={s.modelPickerItems()}
        loading={s.modelPickerLoading()}
        error={s.modelPickerError()}
        title={t("setup_llm_model_picker_title")}
        filterPlaceholder={t("setup_llm_model_picker_filter_placeholder")}
        emptyText={t("setup_llm_model_picker_empty")}
        showValue={false}
        selectedValue={s.llmForm().model}
        groupByPrefix
        allowCustom
        customLabel={t("setup_llm_model_picker_custom")}
        // A model list loads, and a filter narrows it: the dialog keeps a steady size meanwhile.
        minListHeight={280}
        onSelect={(item) => s.applyModelOption(item)}
      />
      <SetupPickerDialog
        open={s.voiceModelPickerOpen()}
        onOpenChange={(open) => s.voiceModelPickerOpen.set(open)}
        items={s.voiceModelPickerItems()}
        loading={false}
        error=""
        title={t("setup_llm_model_picker_title")}
        filterPlaceholder={t("setup_llm_model_picker_filter_placeholder")}
        emptyText={t("setup_llm_model_picker_empty")}
        showValue={false}
        selectedValue={
          s.voiceModelPickerTarget() === "tts" ? s.voiceDraft().tts.model : s.voiceDraft().stt.model
        }
        allowCustom
        customLabel={t("setup_llm_model_picker_custom")}
        onSelect={(item) => s.applyVoiceModelOption(item)}
      />
      <SetupConnectionTestDialog
        open={s.testConnectionOpen()}
        onOpenChange={(open) => s.testConnectionOpen.set(open)}
        loading={s.testConnectionLoading()}
        error={s.testConnectionError()}
        benchmarks={s.testConnectionBenchmarks()}
        benchmarkIds={s.testConnectionBenchmarkIds()}
        provider={s.testConnectionMeta().provider}
        apiBase={s.testConnectionMeta().apiBase}
        model={s.testConnectionMeta().model}
        showIntro={false}
      />
      <CodexAuthDialog
        open={s.codexAuthDialogOpen()}
        onOpenChange={(open) => s.codexAuthDialogOpen.set(open)}
        loading={s.codexAuthLoading()}
        busy={s.codexAuthBusy()}
        error={s.codexAuthError()}
        status={s.codexAuthStatus()}
        summary={s.codexAuthSummary()}
        loginSession={s.codexLoginSession()}
        verificationURL={s.codexLoginVerificationURL()}
        userCode={s.codexLoginUserCode()}
        loginExpiresLabel={s.codexLoginExpiresLabel()}
        onLogout={() => void s.logoutCodexAuth()}
      />
      <XAIAuthDialog
        open={s.xai.xaiAuthDialogOpen()}
        onOpenChange={(open) => s.xai.xaiAuthDialogOpen.set(open)}
        setDefault={s.xai.xaiSetDefault()}
        onSetDefaultChange={(value) => s.xai.xaiSetDefault.set(value)}
        loading={s.xai.xaiAuthLoading()}
        busy={s.xai.xaiAuthBusy()}
        error={s.xai.xaiAuthError()}
        status={s.xai.xaiAuthStatus()}
        summary={s.xai.xaiAuthSummary()}
        loginSession={s.xai.xaiLoginSession()}
        verificationURL={s.xai.xaiLoginVerificationURL()}
        userCode={s.xai.xaiLoginUserCode()}
        loginExpiresLabel={s.xai.xaiLoginExpiresLabel()}
        onLogin={() => s.xai.reloginXAIAuth()}
        onLogout={() => void s.xai.logoutXAIAuth()}
      />
    </View>
  );
}
