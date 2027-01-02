// Include this file alongside the nsh type declarations when authoring a native Canvas.
declare module "morph/ui" {
  import type { JSX, Theme } from "nsh";
  import type { InputProps } from "nsh/base";

  /** Request playback in the host. Policy refusals arrive as media_error. */
  export function playMedia(kind: "audio" | "video", source: string | Blob): Promise<void>;
  export function stopMedia(): void;

  export interface Appearance {
    id: string;
    scheme: "light" | "dark";
    /** Console font size setting, from 1 to 5. */
    fontLevel: number;
    fontScale: number;
    /** Non-negative bottom clearance in px for floating host navigation, 0 when none. */
    bottomInset: number;
    cssVars: Theme["cssVars"];
  }
  /** Reactive. Null until the host replies to ready with init. */
  export function theme(): Appearance | null;
  /** Active palette or shared size, font or radius. Sizes include the px suffix. */
  export function token(name: string): string | number | undefined;

  interface Control {
    class?: string;
    testID?: string;
  }
  export function Button(props: Control & {
    label: string;
    variant?: "primary" | "outlined" | "plain" | "danger";
    disabled?: boolean;
    onPress: () => void;
  }): JSX.Element;
  export function Card(props: Control & { children?: JSX.Element }): JSX.Element;
  export function Input(props: Control & Pick<InputProps,
    "value" | "placeholder" | "readonly" | "maxLength" | "accessibilityLabel" |
    "onChange" | "onSubmit" | "submitBehavior"
  >): JSX.Element;
  export function Tabs(props: Control & {
    items: { id: string; label: string }[];
    value: string;
    onChange: (id: string) => void;
  }): JSX.Element;
  export function Checkbox(props: Control & {
    label: string;
    checked: boolean;
    disabled?: boolean;
    onChange: (checked: boolean) => void;
  }): JSX.Element;
  /** Fraction complete, clamped to [0, 1]. */
  export function Progress(props: Control & { value: number }): JSX.Element;
  export function Empty(props: Control & { title: string }): JSX.Element;
}
