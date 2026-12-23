// Renders and auto-saves the `config` fields declared by a plugin's .morph-plugin/plugin.json
// inside Settings › Plugins' detail pane. Discrete changes (switches, selects, picked folders,
// clearing a secret) save immediately; text and secret typing debounce briefly and flush on blur
// or pane close so there are no Save / Cancel buttons to manage.
import { batch, cleanup, effect, signal, Text, untracked, View } from "nsh";
import { Button, SelectField, TextField } from "../ui";
import { SettingSwitch } from "../settings-page/parts";
import { SecretInput, type SecretStatus } from "./SecretInput";
import { t } from "./DialogShell";

export interface PluginConfigOption {
  value: string;
  label: string;
}

export interface PluginConfigField {
  key: string;
  type: "string" | "text" | "number" | "boolean" | "select" | "path" | "secret";
  label?: string;
  description?: string;
  placeholder?: string;
  default?: unknown;
  required?: boolean;
  min?: number;
  max?: number;
  integer?: boolean;
  options?: PluginConfigOption[];
  env?: string;
}

export interface PluginConfigSavePayload {
  values: Record<string, unknown>;
  secrets: Record<string, string>;
}

export interface PluginConfigSectionProps {
  pluginName: string;
  fields: PluginConfigField[];
  values?: Record<string, unknown>;
  secrets?: Record<string, SecretStatus>;
  disabled?: boolean;
  error?: string;
  onBrowsePath: (key: string, current: string, apply: (dir: string) => void) => void;
  onSave: (pluginName: string, payload: PluginConfigSavePayload) => Promise<boolean>;
}

const DEBOUNCE_MS = 450;

function normalizedFieldValue(field: PluginConfigField, values?: Record<string, unknown>): unknown {
  const raw = values?.[field.key] !== undefined ? values[field.key] : field.default;
  if (field.type === "boolean") return raw === true;
  if (field.type === "number") return raw !== undefined && raw !== null ? String(raw) : "";
  return raw !== undefined && raw !== null ? String(raw) : "";
}

function initialDraftValues(fields: PluginConfigField[], values?: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const field of fields) {
    if (field.type === "secret") continue;
    out[field.key] = normalizedFieldValue(field, values);
  }
  return out;
}

function fieldTitle(field: PluginConfigField): string {
  return (field.label || field.key).trim();
}

function numberHint(field: PluginConfigField): string {
  const parts: string[] = [];
  if (field.description) parts.push(field.description);
  if (field.min !== undefined && field.max !== undefined) parts.push(`${field.min}–${field.max}`);
  else if (field.min !== undefined) parts.push(`≥ ${field.min}`);
  else if (field.max !== undefined) parts.push(`≤ ${field.max}`);
  return parts.join(" · ");
}

function toWireValue(field: PluginConfigField, raw: unknown): unknown {
  if (field.type === "boolean") return Boolean(raw);
  if (field.type === "number") {
    const s = String(raw ?? "").trim();
    return s === "" ? null : s;
  }
  return String(raw ?? "");
}

export function PluginConfigSection(props: PluginConfigSectionProps) {
  const draftValues = signal<Record<string, unknown>>({});
  const draftSecrets = signal<Record<string, string>>({});
  const pendingKeys = new Set<string>();
  const timers = new Map<string, ReturnType<typeof setTimeout>>();
  let committedValues: Record<string, unknown> = {};
  let activePlugin = "";

  function clearAllTimers() {
    for (const timer of timers.values()) clearTimeout(timer);
    timers.clear();
  }

  function fieldByKey(key: string): PluginConfigField | undefined {
    return untracked(() => (props.fields || []).find((f) => f.key === key));
  }

  function flushPendingForPlugin(targetPlugin: string) {
    if (!targetPlugin || timers.size === 0) return;
    const keys = Array.from(timers.keys());
    clearAllTimers();
    const values: Record<string, unknown> = {};
    const secrets: Record<string, string> = {};
    const curVals = untracked(draftValues);
    const curSecs = untracked(draftSecrets);
    let hasChanges = false;

    for (const key of keys) {
      const field = fieldByKey(key);
      if (!field) continue;
      if (field.type === "secret") {
        const typed = (curSecs[key] || "").trim();
        if (typed !== "") {
          secrets[key] = typed;
          hasChanges = true;
        } else {
          pendingKeys.delete(key);
        }
      } else if (curVals[key] !== committedValues[key]) {
        values[key] = toWireValue(field, curVals[key]);
        hasChanges = true;
      } else {
        pendingKeys.delete(key);
      }
    }
    if (hasChanges) {
      void sendSave(targetPlugin, { values, secrets }, keys);
    }
  }

  cleanup(() => {
    flushPendingForPlugin(activePlugin);
    clearAllTimers();
  });

  effect(() => {
    const name = props.pluginName;
    const fields = props.fields || [];
    const values = props.values;
    void props.secrets;
    untracked(() => {
      if (name !== activePlugin) {
        flushPendingForPlugin(activePlugin);
        clearAllTimers();
        pendingKeys.clear();
        activePlugin = name;
        const init = initialDraftValues(fields, values);
        committedValues = { ...init };
        batch(() => {
          draftValues.set({ ...init });
          draftSecrets.set({});
        });
        return;
      }
      const nextCommitted = initialDraftValues(fields, values);
      committedValues = { ...nextCommitted };
      draftValues.update((cur) => {
        let changed = false;
        const merged = { ...cur };
        for (const field of fields) {
          if (field.type === "secret" || pendingKeys.has(field.key)) continue;
          if (merged[field.key] !== nextCommitted[field.key]) {
            merged[field.key] = nextCommitted[field.key];
            changed = true;
          }
        }
        return changed ? merged : cur;
      });
    });
  });

  async function sendSave(targetPlugin: string, payload: PluginConfigSavePayload, keys: string[]) {
    const sentVals: Record<string, unknown> = {};
    const sentSecs: Record<string, string> = {};
    const curVals = untracked(draftValues);
    const curSecs = untracked(draftSecrets);
    for (const k of keys) {
      sentVals[k] = curVals[k];
      sentSecs[k] = curSecs[k] ?? "";
    }
    const ok = await props.onSave(targetPlugin, payload);
    if (targetPlugin !== activePlugin) return;
    batch(() => {
      for (const k of keys) {
        if (timers.has(k)) continue;
        const stillSameVal = untracked(draftValues)[k] === sentVals[k];
        const stillSameSec = (untracked(draftSecrets)[k] ?? "") === sentSecs[k];
        if (stillSameVal && stillSameSec) {
          pendingKeys.delete(k);
          if (ok && k in payload.values) {
            committedValues[k] = sentVals[k];
          }
          if (ok && k in payload.secrets && payload.secrets[k] !== "") {
            draftSecrets.update((prev) => ({ ...prev, [k]: "" }));
          }
        }
      }
    });
  }

  function cancelKeyTimer(key: string) {
    const existing = timers.get(key);
    if (existing) {
      clearTimeout(existing);
      timers.delete(key);
    }
  }

  function saveValueNow(field: PluginConfigField, nextVal: unknown) {
    const targetPlugin = activePlugin;
    cancelKeyTimer(field.key);
    pendingKeys.add(field.key);
    draftValues.update((prev) => ({ ...prev, [field.key]: nextVal }));
    if (nextVal === committedValues[field.key]) {
      pendingKeys.delete(field.key);
      return;
    }
    void sendSave(targetPlugin, { values: { [field.key]: toWireValue(field, nextVal) }, secrets: {} }, [field.key]);
  }

  function scheduleValueSave(field: PluginConfigField, nextVal: unknown) {
    const targetPlugin = activePlugin;
    cancelKeyTimer(field.key);
    pendingKeys.add(field.key);
    draftValues.update((prev) => ({ ...prev, [field.key]: nextVal }));
    if (nextVal === committedValues[field.key]) {
      pendingKeys.delete(field.key);
      return;
    }
    if (nextVal === "" && field.type !== "text") {
      void sendSave(targetPlugin, { values: { [field.key]: toWireValue(field, nextVal) }, secrets: {} }, [field.key]);
      return;
    }
    timers.set(
      field.key,
      setTimeout(() => {
        timers.delete(field.key);
        const latest = untracked(draftValues)[field.key];
        if (latest === committedValues[field.key]) {
          pendingKeys.delete(field.key);
          return;
        }
        void sendSave(targetPlugin, { values: { [field.key]: toWireValue(field, latest) }, secrets: {} }, [field.key]);
      }, DEBOUNCE_MS),
    );
  }

  function flushKey(field: PluginConfigField) {
    if (!timers.has(field.key)) return;
    const targetPlugin = activePlugin;
    cancelKeyTimer(field.key);
    if (field.type === "secret") {
      const typed = (untracked(draftSecrets)[field.key] || "").trim();
      if (typed === "") {
        pendingKeys.delete(field.key);
        return;
      }
      void sendSave(targetPlugin, { values: {}, secrets: { [field.key]: typed } }, [field.key]);
      return;
    }
    const latest = untracked(draftValues)[field.key];
    if (latest === committedValues[field.key]) {
      pendingKeys.delete(field.key);
      return;
    }
    void sendSave(targetPlugin, { values: { [field.key]: toWireValue(field, latest) }, secrets: {} }, [field.key]);
  }

  function scheduleSecretSave(field: PluginConfigField, val: string) {
    const targetPlugin = activePlugin;
    cancelKeyTimer(field.key);
    draftSecrets.update((prev) => ({ ...prev, [field.key]: val }));
    const trimmed = val.trim();
    if (trimmed === "") {
      pendingKeys.delete(field.key);
      return;
    }
    pendingKeys.add(field.key);
    timers.set(
      field.key,
      setTimeout(() => {
        timers.delete(field.key);
        const latest = (untracked(draftSecrets)[field.key] || "").trim();
        if (latest === "") {
          pendingKeys.delete(field.key);
          return;
        }
        void sendSave(targetPlugin, { values: {}, secrets: { [field.key]: latest } }, [field.key]);
      }, DEBOUNCE_MS),
    );
  }

  function clearSecretNow(field: PluginConfigField) {
    const targetPlugin = activePlugin;
    cancelKeyTimer(field.key);
    pendingKeys.add(field.key);
    draftSecrets.update((prev) => ({ ...prev, [field.key]: "" }));
    void sendSave(targetPlugin, { values: {}, secrets: { [field.key]: "" } }, [field.key]);
  }

  return (
    <View class="gap-3.5" testID="plugins-config-section">
      <If when={props.error}>
        <Text role="alert" class="text-xs text-(--text-xs) leading-(--leading-18) text-danger" testID="plugins-config-error">
          {props.error ?? ""}
        </Text>
      </If>

      <View class="gap-3.5">
        <Each of={props.fields} key={(field) => field.key}>
          {(field) => (
            <If
              when={field().type === "boolean"}
              else={
                <If
                  when={field().type === "select"}
                  else={
                    <If
                      when={field().type === "secret"}
                      else={
                        <TextField
                          label={fieldTitle(field())}
                          hint={field().type === "number" ? numberHint(field()) : field().description}
                          placeholder={
                            field().placeholder ||
                            (field().default !== undefined && field().default !== null ? String(field().default) : "")
                          }
                          multiline={field().type === "text"}
                          rows={field().type === "text" ? 3 : undefined}
                          keyboardType={field().type === "number" ? "numeric" : undefined}
                          value={String(draftValues()[field().key] ?? "")}
                          clearable={field().type !== "text" && Boolean(String(draftValues()[field().key] ?? ""))}
                          disabled={props.disabled}
                          onChange={(val) => scheduleValueSave(field(), val)}
                          onBlur={() => flushKey(field())}
                          onSubmit={() => flushKey(field())}
                          trailing={
                            field().type === "path" ? (
                              <Button
                                variant="plain"
                                size="sm"
                                iconOnly
                                icon="PhFolderOpen"
                                title={t("todo_workspace_dir_browse")}
                                disabled={props.disabled}
                                testID={`plugin-config-${field().key}-browse`}
                                onPress={() =>
                                  props.onBrowsePath(field().key, String(draftValues()[field().key] ?? ""), (dir) =>
                                    saveValueNow(field(), dir),
                                  )
                                }
                                class="mr-1"
                              />
                            ) : undefined
                          }
                          testID={`plugin-config-${field().key}`}
                        />
                      }
                    >
                      <View class="gap-1">
                        <View class="flex-row items-center justify-between gap-2">
                          <Text class="text-xs text-(--text-xs) font-medium text-subtle">{fieldTitle(field())}</Text>
                          <If
                            when={
                              props.secrets?.[field().key]?.configured &&
                              !(draftSecrets()[field().key] || "").trim()
                            }
                          >
                            <Button
                              variant="plain"
                              size="xxs"
                              label={t("settings_plugins_secret_clear")}
                              disabled={props.disabled}
                              onPress={() => clearSecretNow(field())}
                              testID={`plugin-config-${field().key}-clear`}
                            />
                          </If>
                        </View>
                        <SecretInput
                          value={draftSecrets()[field().key] ?? ""}
                          onChange={(val) => scheduleSecretSave(field(), val)}
                          status={props.secrets?.[field().key] ?? null}
                          placeholder={field().placeholder}
                          disabled={props.disabled}
                          testID={`plugin-config-${field().key}`}
                        />
                        <If when={field().description}>
                          <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground">
                            {field().description}
                          </Text>
                        </If>
                      </View>
                    </If>
                  }
                >
                  <SelectField
                    label={fieldTitle(field())}
                    hint={field().description}
                    placeholder={field().placeholder}
                    items={(field().options ?? []).map((opt) => ({ value: opt.value, label: opt.label || opt.value }))}
                    value={String(draftValues()[field().key] ?? "") || null}
                    disabled={props.disabled}
                    onChange={(val) => saveValueNow(field(), val)}
                    testID={`plugin-config-${field().key}`}
                  />
                </If>
              }
            >
              <View class="flex-row items-start justify-between gap-4" testID={`plugin-config-${field().key}`}>
                <View class="min-w-0 flex-1 gap-0.5">
                  <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-20) text-foreground">
                    {fieldTitle(field())}
                  </Text>
                  <If when={field().description}>
                    <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">
                      {field().description}
                    </Text>
                  </If>
                </View>
                <View class="pt-0.5">
                  <SettingSwitch
                    checked={Boolean(draftValues()[field().key])}
                    disabled={props.disabled}
                    accessibilityLabel={fieldTitle(field())}
                    testID={`plugin-config-${field().key}-switch`}
                    onChange={(val) => saveValueNow(field(), val)}
                  />
                </View>
              </View>
            </If>
          )}
        </Each>
      </View>
    </View>
  );
}
