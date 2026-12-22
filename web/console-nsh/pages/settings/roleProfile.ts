// What a role of a role set runs on, on the Persona page: the Jobs page's profile picker
// (components/todo/TodoSelect with todo-model's list, tabs and chosen item), over a role's one
// field. A job keeps a model profile and a coding agent apart (`llm_profile`, `coder`); a role has
// `model_profile` alone, which holds a profile's name, or a coding agent as the picker's own value
// for one ("coder:<backend>", lib/coderTopics), or "" for the model of whoever starts the helper.
// The runtime reads the same value (agent.RoleProfileCoder).
//
// Nothing here knows the Jobs page: the functions are todo-model's, given the Settings page's data.
import { coderBackendOfProfileValue, coderProfileValue } from "../../lib/coderTopics";
import { modelVendorMeta } from "../../lib/core/model-vendor.js";
import type { TodoMenuItem } from "../../components/todo/todo-state";
import * as model from "../../components/todo/todo-model.js";
import { t } from "./i18n";

/** A role's `model_profile` as the picker's functions take a job: a profile or a coding agent. */
export function roleProfileTask(modelProfile: unknown): { llm_profile: string; coder: string } {
  const value = typeof modelProfile === "string" ? modelProfile.trim() : "";
  const coder = coderBackendOfProfileValue(value);
  return coder ? { llm_profile: "", coder } : { llm_profile: value, coder: "" };
}

/** The `model_profile` of a role after the picker's `value` is chosen; "" for the default. */
export function roleProfileAfterChoice(modelProfile: unknown, value: string): string {
  const task = roleProfileTask(modelProfile);
  model.updateTaskModelOrCoder(task, value);
  return task.coder ? coderProfileValue(task.coder as Parameters<typeof coderProfileValue>[0]) : task.llm_profile;
}

/**
 * The picker's rows, as the Jobs page lists them: the default, the profiles by name, then the
 * coding agents the machine has. `defaultModel` is the model under "Default".
 */
export function roleProfileItems(
  defaultModel: string,
  profiles: { name: string; model: string }[],
  availableCoders: Record<string, boolean>,
): TodoMenuItem[] {
  const items = model.llmProfileMenuItems(
    defaultModel,
    model.normalizeLLMProfiles(profiles),
    modelVendorMeta,
    availableCoders,
  ) as TodoMenuItem[];
  // The row for no choice: a role's own word for it (the helper keeps the model it would have had).
  return items.map((item) => (item.value === "" ? { ...item, title: t("settings_role_model_default") } : item));
}

/** The tabs over the rows: models and coding agents, when the list has both. */
export function roleProfileTabs(items: TodoMenuItem[]) {
  return model.llmProfileTabs(items) as { id: string; label: string }[] | undefined;
}

/**
 * The row shown as chosen. A profile the list no longer has shows as unavailable and a coding
 * agent the machine no longer has by its name, as on the Jobs page: the role keeps its value.
 */
export function roleProfileItem(items: TodoMenuItem[], modelProfile: unknown): TodoMenuItem {
  return model.llmProfileItem(items, roleProfileTask(modelProfile)) as TodoMenuItem;
}

/** Whether the role is on a coding agent: the trigger then shows the agent's mark, as a job's does. */
export function roleProfileIsCoder(modelProfile: unknown): boolean {
  return roleProfileTask(modelProfile).coder !== "";
}

/** The coding agents of a /stats/coder/quota or /todo/tasks answer's map, by backend. */
export function availableCodersOf(raw: unknown): Record<string, boolean> {
  const out: Record<string, boolean> = {};
  if (raw && typeof raw === "object") {
    for (const [key, value] of Object.entries(raw as Record<string, unknown>)) {
      if (value === true) out[String(key).trim().toLowerCase()] = true;
    }
  }
  return out;
}
