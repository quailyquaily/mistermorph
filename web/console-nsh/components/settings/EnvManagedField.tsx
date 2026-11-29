// A field whose value comes from an environment variable (the Vue console's EnvManagedField): a
// locked, read-only box with the variable's name (and value, for a field that is not secret).
// Pressing it copies the name. Children sit at its end, such as the secret picker's button. It is
// as tall as a regular field (TextField), and a long name is cut short rather than pushing them out.
import type { JSX } from "nsh";
import { cleanup, signal, Text, View } from "nsh";
import { translate } from "../../lib/core/context.js";
import { copyText } from "../../lib/platform";
import { FIELD_HEIGHT, Icon, Tip, TipButton } from "../ui";
import { CONTROL_CORNERS } from "../corners";

/** The locked box: a text field's height and continuous corners, on the muted fill. */
export const ENV_FIELD_FRAME = `${FIELD_HEIGHT} flex-row items-center gap-0.5 ${CONTROL_CORNERS} border border-line-faint bg-muted pr-1 hover:border-line`;

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

export interface EnvManagedFieldProps {
  /** "NAME" or "NAME=value". */
  name: string;
  /** Replaces the tooltip (the Vue `title` attribute). */
  title?: string;
  children?: JSX.Element;
  class?: string;
  testID?: string;
}

export function EnvManagedField(props: EnvManagedFieldProps) {
  const copied = signal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(timer));

  const variable = () => String(props.name || "").split("=")[0].trim();
  const label = () => String(props.name || "").trim() || t("settings_env_managed_tag");
  const title = () =>
    copied()
      ? t("settings_env_managed_copied")
      : props.title || t("settings_env_managed_title", { name: variable() || t("settings_env_managed_tag") });

  const copy = async () => {
    if (!variable()) return;
    try {
      await copyText(variable());
    } catch (error) {
      console.warn("[EnvManagedField] copy failed", error);
      return;
    }
    copied.set(true);
    clearTimeout(timer);
    timer = setTimeout(() => copied.set(false), 1600);
  };

  return (
    <View
      testID={props.testID}
      class={`${ENV_FIELD_FRAME} ${props.class ?? ""}`}
    >
      <TipButton
        onPress={() => void copy()}
        accessibilityLabel={title()}
        tooltip={
          <Tip text={title()} />
        }
        class="flex-1 min-w-0 flex-row items-center gap-2 py-2 pl-3 pr-2"
      >
        <Icon name="PhLockSimple" size={15} color="muted-foreground" />
        <Text class="min-w-0 flex-1 font-mono text-xs text-(--text-xs) text-subtle" style={{ numberOfLines: 1 }}>
          {label()}
        </Text>
        <Text class={`shrink-0 font-mono text-xs text-(--text-xs) uppercase tracking-wide ${copied() ? "text-ok" : "text-muted-foreground"}`}>
          {copied() ? t("settings_env_managed_copied") : t("settings_env_managed_tag")}
        </Text>
      </TipButton>
      {props.children}
    </View>
  );
}
