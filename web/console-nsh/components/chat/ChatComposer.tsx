// The chat's message field (the Vue console's ChatComposer): a growing text field that sends on
// Enter (on desktops; Shift+Enter for a new line), `/` commands and `$` skills offered as you type
// (arrows, Enter or Tab, Escape), Up and Down through what you sent before, attached files with
// their upload state, the add menu (upload files, attach a workspace or manage them), the model picker, voice
// input, and Send, which stays Send while a reply runs (a message sent then steers it). With nothing
// to send, Send's button is the way into a voice conversation, where the agent has one.
//
// Not ported: the coloured overlay that marked command and skill tokens inside the text (a native
// text field draws its own text; nothing can be laid exactly over it).
import type { InputRef, JSX, ViewRef } from "nsh";
import { batch, Canvas, cleanup, computed, createAnimatedValue, Easing, effect, Image, Keyboard, keymap, platform, reduceMotion, signal, Text, token, untracked, View } from "nsh";
import { Button as BaseButton, Input } from "nsh/base";
import { BorderBeam } from "../motion/BorderBeam";
import { mix, withAlpha } from "../motion/color";
import { bezier, MOTION_NORMAL, MOTION_SLOW } from "../motion/tokens";
import { LogoMark } from "../shared/LogoMark";
import { PopoverPicker } from "../shared/PopoverPicker";
import { ICONS } from "../icons";
import {
  Button,
  afterLayerGone,
  BusyBeam,
  HAND_OFF_AFTER_CLOSE,
  busyLook,
  CircleButton,
  circleButtonClass,
  circleIconColor,
  Icon,
  popupOpen,
  Tip,
  TipButton,
  trackPopup,
  type CircleButtonVariant,
  type IconName,
  mobilePopups,
} from "../ui";
import {
  buildComposerSuggestionItems,
  composerSuggestionInsertText,
  composerTriggerContext,
  replaceComposerSuggestionToken,
} from "../../lib/core/chat-composer-suggestions.js";
import { translate } from "../../lib/core/context.js";
import { coderBackendOfProfileValue } from "../../lib/coderTopics";
import { glassEnabled, glassStyle } from "../../lib/glass";
import { isMobile } from "../../lib/shell";
import { SystemBackScope } from "../../lib/systemBack";
import { shortcutsEligible } from "../../lib/shortcutPolicy";
import { textPoints } from "../../lib/stores/index.js";
import { COMPOSER_FOCUS, COMPOSER_LINE_HEIGHT, COMPOSER_QUOTE_BAR_CLASS, COMPOSER_RADIUS, COMPOSER_RADIUS_CLASS, COMPOSER_TRANSITION, COMPOSER_VOICE_BAR_CLASS, composerActionsClass, composerFieldBox, composerFrameClass, composerHeldBox, composerHeldShape, composerLeadClass, composerRowClass } from "./composerField";
import { editQuoteLine } from "../../lib/core/chat-message-edit.js";
import { COMPOSER_INPUT_CLASS, ComposerFieldSlot, composerPlaceholderShown } from "./ComposerFieldSlot";
import { ComposerMeasure, INITIAL_MEASURES } from "./ComposerMeasure";
import { ComposerSpeakBar } from "./ComposerSpeakBar";
import { followComposerLayout, ONE_ROW, type ComposerHold, type ComposerLayout } from "./composerRows";
import { provideComposerStop, type ComposerStop } from "./composerStop";
import { AttachSourceSheet, type AttachSource, type AttachSourceLabels } from "./AttachSourceSheet";
import { draftFilePillClass, fileIcon } from "./filePill";
import { draftFilePreviewable } from "./filePreview";
import { droppedURIs } from "./fileDrop";
import { pastedContent, type PastedContent } from "./filePaste";
import { createHeldPastes, type PasteInsertion } from "./heldPaste";
import { insertSpaced } from "./insertSpaced";

/** The gap between the composer's edge and a list beyond it (the profile picker's, the add menu's). */
const POPUP_GAP = 8;
/** The place of the controls that open those lists, in the frame in both layouts: 38pt tall, above
 *  the row's 8pt bottom padding and the frame's 1pt border. */
const CONTROL_SIZE = 38;
const CONTROL_FROM_BOTTOM = CONTROL_SIZE + 8 + 1;
/** The width of what stands in for the add button where there is none. */
const ATTACH_HIDDEN_WIDTH = 8;
/** How long the empty composer stays expanded once no one is at it: past the moment between a menu
 *  closing and the field taking the focus back, which would collapse it and expand it again. */
const COLLAPSE_DELAY_MS = 100;

// A press on Send can be the first of a double one, and the runtime takes the message before the
// second lands: by then the same button is the way into a voice conversation. A press there this
// soon after one that sent starts none. The time is kept for all composers: with a new topic's first
// message the landing's goes and the conversation's takes its place.
const TALK_AFTER_SEND_MS = 500;
let lastSendPress = -Infinity;

/** How long the speak bar takes no press after it came, or was given the focus by the page: a tap
 *  meant for the field it replaced, or the second Enter of two, records nothing. */
export const SPEAK_GUARD_MS = 500;

export interface ComposerFileItem {
  id: string;
  name: string;
  status: "uploading" | "ready" | "failed" | string;
  error?: string;
  sourceFile?: unknown;
  [key: string]: unknown;
}

export interface ComposerProfileItem {
  id: string;
  title: string;
  subtitle?: string;
  value: string;
  image?: any;
  icon?: string;
  group?: string;
}

export interface ComposerHandle {
  /**
   * Focuses the surface that shows: the field, or in Voice mode the speak bar of an empty composer
   * (which surface is decided as the focus is applied, once the draft has settled). `typing`: the
   * person asked to type, so the field shows and takes the focus whatever the mode (the keyboard
   * button, the page's shortcut); the focus the page gives by itself never asks for it.
   */
  focus: (options?: { preserveSelection?: boolean; typing?: boolean }) => void;
  /** Whether the field has the focus now (untracked): the text field, never the speak bar. */
  focused: () => boolean;
  /**
   * Puts text at the caret (at the end without the focus), spaced from the words beside it
   * (insertSpaced). `focus: false` leaves the focus where it is (dictated words on a touch screen,
   * which would raise the keyboard); the field takes it otherwise.
   */
  insertText: (text: string, options?: { focus?: boolean }) => void;
  closeSuggestions: () => void;
}

export interface ChatComposerProps {
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
  placeholder?: string;
  sendDisabled?: boolean;
  /** One message's request is under way: Send is busy until the runtime answers it. */
  sending?: boolean;
  /**
   * A reply runs: the frame's border beam travels. Nothing else changes: Send stays Send, and a
   * message sent now goes as any other (the runtime steers the running task with it).
   */
  running?: boolean;
  attachActive?: boolean;
  attachDisabled?: boolean;
  /** This composer never takes a workspace or a file (the Jobs list's): it has no add button at all. */
  attachHidden?: boolean;
  /** One more button of the composer's toolbar, after Send (the Jobs list's Add): a 38pt circle as Send is. */
  actionsEnd?: JSX.Element;
  addLabel?: string;
  attachLabel?: string;
  manageLabel?: string;
  uploadLabel?: string;
  uploading?: boolean;
  fileItems?: ComposerFileItem[];
  fileLabels?: { files: string; preview: string; remove: string; uploading: string; failed: string; retry: string };
  sendLabel?: string;
  /**
   * Enter sends (Shift+Enter for a new line); `false` makes Enter a new line. Sending with Enter is
   * an application shortcut: wherever those are off (lib/shortcutPolicy.ts) Enter is a new line
   * whatever this says.
   */
  submitOnEnter?: boolean;
  inputHistory?: string[];
  commands?: any[];
  skills?: any[];
  skillsLoading?: boolean;
  skillsError?: string;
  suggestionLabels?: { commands: string; skills: string; loading: string; empty: string };
  llmProfileItems?: ComposerProfileItem[];
  llmProfileValue?: string;
  llmProfileLabel?: string;
  onLLMProfileChange?: (value: string) => void;
  /** Fixed badge shown in place of the LLM profile picker for a topic bound to a direct coding CLI. */
  profileBadge?: { title: string; image?: any; label?: string } | null;
  landing?: boolean;
  /** Hears the height of what lies under the frame (the padding): the room the conversation's fade
   *  keeps solid under a glass frame (pages/chat/ChatPage.tsx). */
  onFootRoom?: (height: number) => void;
  voiceAvailable?: boolean;
  voiceState?: "idle" | "recording" | "transcribing";
  voiceLabel?: string;
  voiceElapsed?: number;
  voicePreview?: string;
  /** null when there is no live preview. */
  voicePreviewEnabled?: boolean | null;
  voiceLabels?: { recording: string; transcribing: string; discard: string; previewOn: string; previewOff: string };
  /**
   * Voice mode (Settings › General's Composer mode), where voice input is to be had: the page has
   * checked both, and the composer reads no setting. An empty composer then shows the speak bar in
   * the field's place (ComposerSpeakBar.tsx), unless the person asked to type; a draft never hides.
   */
  voiceFirst?: boolean;
  /** The speak bar's words: idle, what a tap does while it records (and its short form), and the keyboard button's. */
  speakLabels?: { idle: string; stop: string; stopShort: string; keyboard: string };
  /**
   * What the draft belongs to (the agent and the conversation): when it changes, the person's
   * having asked to type ends with it.
   */
  draftScope?: string;
  /**
   * A voice conversation (components/chat/voiceConversation.ts): whether it is offered, its state
   * ("off" outside one), how loud the microphone is (0 to 1), and the words for its button and its
   * states (`status`, by state).
   */
  talkAvailable?: boolean;
  talkState?: "off" | "starting" | "listening" | "hearing" | "transcribing" | "thinking" | "speaking";
  talkLevel?: number;
  talkLabels?: { start: string; end: string; status: Record<string, string> };
  /**
   * Editing a sent message (FT140): its text, quoted on one line above the field with Cancel at the
   * right (the quote bar, the voice bar's shape); unset when nothing is being edited. Escape in the
   * field cancels too.
   */
  editQuote?: string;
  /** The quote bar's words: its title, Cancel, and the bar's name for screen readers. */
  editLabels?: { title: string; cancel: string; quote: string };
  onEditCancel?: () => void;
  /**
   * The conversation's message field: Escape in it (or the keys the user chose) stops its running
   * task (composerStop.ts). Every other composer is without it.
   */
  stop?: ComposerStop;
  /** `keyboardDismissed`: Send lowered the touch keyboard, and the field should stay unfocused. */
  onSubmit?: (options?: { keyboardDismissed?: boolean }) => void;
  onAttach?: () => void;
  /**
   * In place of attaching a workspace, the menu leads to managing them (Solo's): another page.
   * `sheet`: the menu is a sheet, on its way out.
   */
  onManage?: (menu: { sheet: boolean }) => void;
  /** The menu's Plugins entry: loads the agent's plugins in the conversation. None without it. */
  onPlugins?: (menu: { sheet: boolean }) => void;
  pluginsLabel?: string;
  onUpload?: () => void;
  /**
   * Touch screens: Upload files asks where from first (AttachSourceSheet: Gallery or File), then
   * this opens that picker. Without it, or on a desktop, Upload files is `onUpload` at once.
   */
  onUploadFrom?: (source: AttachSource) => void;
  uploadSourceLabels?: AttachSourceLabels;
  /**
   * The user pasted into the field: what the paste held (filePaste.ts), whatever the composer can
   * take now; the handler checks it and says why it takes none of its files. The paste's text goes
   * into the field as before; held (`holdPasteText`), it comes as `insertion`, which the handler puts
   * in or drops.
   */
  onPasteContent?: (content: PastedContent, insertion?: PasteInsertion) => void;
  /**
   * The field reports its pastes and puts no text in by itself (heldPaste.ts), where the platform
   * can put text in later: the desktop app (filePaste.ts `pasteIntentAvailable`). Set once.
   */
  holdPasteText?: boolean;
  /**
   * Files or directories dragged in from the system's file manager were dropped on the composer
   * (fileDrop.ts): their `file:` URLs, in the order of the drop. Set only where the host can read
   * them (the desktop app): without it the frame listens to no drop at all. The frame is the drop
   * target, so a drop anywhere else on the page is not the composer's.
   */
  onDropFiles?: (uris: string[]) => void;
  /** What the frame says while files are dragged over it; it claims nothing about what they are. */
  dropLabel?: string;
  /**
   * The workspace chosen for the next message and not sent yet (Attach Workspace, or a dropped
   * directory): its path as shown, what it is (`label`, for screen readers and the tooltip) and
   * the name of its remove button.
   */
  workspaceItem?: { path: string; label: string; removeLabel: string } | null;
  onRemoveWorkspace?: () => void;
  onRetryFile?: (item: ComposerFileItem) => void;
  onVoice?: () => void;
  onVoiceCancel?: () => void;
  onVoicePreviewToggle?: () => void;
  /** Starts or ends the voice conversation. */
  onTalk?: () => void;
  onPreviewFile?: (item: ComposerFileItem) => void;
  onRemoveFile?: (item: ComposerFileItem) => void;
  onRequestCommands?: () => void;
  onRequestSkills?: () => void;
  onReady?: (handle: ComposerHandle) => void;
  testID?: string;
}

type TokenName = Parameters<typeof token>[0];

function sameContext(a: any, b: any) {
  return a?.type === b?.type && a?.query === b?.query && a?.start === b?.start && a?.end === b?.end;
}

/**
 * The voice button's look in each voice state: idle, the outlined circle button (a hairline ring,
 * no fill: Send alone is the filled one) with that variant's glyph; recording, the danger circle
 * (red) with the glyph written on it; transcribing, the busy primary button (Send's while sending:
 * a soft box, an ink glyph, the beam). `look` names it for the glyph's testID.
 */
export function voiceButtonLook(state: "idle" | "recording" | "transcribing" | undefined): {
  look: "idle" | "recording" | "busy";
  variant: CircleButtonVariant;
  tint: TokenName;
  busy: boolean;
} {
  if (state === "recording") return { look: "recording", variant: "danger", tint: "on-accent", busy: false };
  if (state === "transcribing") return { look: "busy", variant: "plain", tint: busyLook("primary").text, busy: true };
  return { look: "idle", variant: "outlined", tint: circleIconColor("outlined"), busy: false };
}

/** The glyphs' side in points, their icons' grid, and the stroke on that grid. */
const SEND_GLYPH = 14;
const GLYPH_GRID = 256;
const GLYPH_STROKE = 16;

/**
 * The paper plane and the waveform, stroke for stroke, on the icons' own grid
 * (assets/icons/paper-plane-tilt.svg, waveform.svg): the plane is its four edges and its crease, the
 * waveform five bars. `plane` is a stroke's points, its upper end first; an edge starts and ends in
 * the middle of the plane's rounded corners. `bar` is the bar it becomes: its x, top and bottom.
 */
export const SEND_GLYPH_STROKES: readonly { plane: readonly (readonly [number, number])[]; bar: readonly [number, number, number] }[] = [
  // The left wing's back edge, from its tip in to the crease.
  { plane: [[16, 97.6], [20.6, 105.5], [108, 148]], bar: [48, 96, 160] },
  // The long upper edge, from the nose to the left wing's tip.
  { plane: [[221.7, 34.3], [213.8, 32.3], [21.8, 90.5], [16, 97.6]], bar: [88, 32, 224] },
  // The crease.
  { plane: [[160, 96], [108, 148]], bar: [128, 64, 192] },
  // The lower wing's back edge, from the crease out to its tip.
  { plane: [[108, 148], [150.5, 235.4], [158.4, 240]], bar: [168, 96, 160] },
  // The long right edge, from the nose to the lower wing's tip.
  { plane: [[221.7, 34.3], [223.7, 42.2], [165.5, 234.2], [158.4, 240]], bar: [208, 80, 176] },
];

/** The glyph's testID: the icon it draws and the button's look, for tests (no headless image query). */
function sendGlyphID(wave: boolean, look: string) {
  return `${wave ? "chat-composer-talk-icon.PhWaveform" : "chat-composer-send-icon.PhPaperPlaneTilt"}.${look}`;
}

/** How far along each stroke its points are, by their distances: where they go on the bar. */
function shares(points: readonly (readonly [number, number])[]) {
  const along = [0];
  for (let i = 1; i < points.length; i += 1) along.push(along[i - 1] + Math.hypot(points[i][0] - points[i - 1][0], points[i][1] - points[i - 1][1]));
  return along.map((length) => length / along[along.length - 1]);
}

// The curve of the circle's own change of fill (circleButtonClass's `transition-colors`): the glyph's
// colour goes with the fill, in its time (MOTION_NORMAL), and its shape takes a little longer.
const GLYPH_CURVE: [number, number, number, number] = [0.4, 0, 0.2, 1];
const GLYPH_EASE = Easing.bezier(...GLYPH_CURVE);
const glyphProgress = bezier(...GLYPH_CURVE);

/**
 * The glyph of the composer's last button: the paper plane of Send or the waveform of a voice
 * conversation, one drawing whose strokes move from the one to the other in place, and from colour
 * to colour meanwhile. Turned back on its way, it goes back from where it is. Reduced motion: the
 * other glyph at once.
 */
export function SendTalkGlyph(props: {
  wave: boolean;
  tone: TokenName;
  /** The button's look, for the testID. */
  look: string;
  /** Hears how to read the shape, 0 the plane and 1 the waveform (tests). */
  probe?: (read: () => Promise<number>) => void;
}) {
  const shape = createAnimatedValue(untracked(() => props.wave) ? 1 : 0);
  // The glyph's colour: the one it had at 0, its tone's at 1; and when it began to change.
  const paint = createAnimatedValue(1);
  const colour = (tone: TokenName) => withAlpha(String(token(tone)));
  const tones = signal(untracked(() => ({ from: colour(props.tone), to: props.tone })));
  let paintedAt = -Infinity;
  let drawn = untracked(() => props.wave);
  effect(() => {
    const wave = props.wave;
    if (wave === drawn) return;
    drawn = wave;
    if (untracked(reduceMotion)) shape.set(wave ? 1 : 0);
    else void shape.timing(wave ? 1 : 0, { duration: MOTION_SLOW, easing: GLYPH_EASE });
  });
  effect(() => {
    const tone = props.tone;
    const last = untracked(tones);
    if (tone === last.to) return;
    const now = performance.now();
    const done = glyphProgress(Math.min(1, (now - paintedAt) / MOTION_NORMAL));
    paintedAt = now;
    tones.set({ from: untracked(() => mix(last.from, colour(last.to), done)), to: tone });
    if (untracked(reduceMotion)) {
      paint.set(1);
      return;
    }
    paint.set(0);
    void paint.timing(1, { duration: MOTION_NORMAL, easing: GLYPH_EASE });
  });
  cleanup(() => {
    void shape.stop();
    void paint.stop();
  });
  props.probe?.(() => shape.getValue());

  const between = (plane: number, bar: number) => shape.interpolate({ inputRange: [0, 1], outputRange: [plane, bar] });
  const strokes = SEND_GLYPH_STROKES.map(({ plane, bar: [x, top, bottom] }) => {
    const along = shares(plane);
    return plane.map((point, i) => [between(point[0], x), between(point[1], top + (bottom - top) * along[i])] as const);
  });
  return (
    <Canvas
      accessibilityElementsHidden
      testID={sendGlyphID(props.wave, props.look)}
      style={{ width: SEND_GLYPH, height: SEND_GLYPH, pointerEvents: "none" }}
      draw={(cx, size) => {
        cx.scale(size.width / GLYPH_GRID, size.height / GLYPH_GRID);
        cx.lineWidth = GLYPH_STROKE;
        cx.lineCap = "round";
        cx.lineJoin = "round";
        cx.strokeStyle = paint.interpolate({ inputRange: [0, 1], outputRange: [tones().from, colour(tones().to)] });
        // One path, so the strokes' ends, which lie on each other in the plane, are drawn once.
        cx.beginPath();
        for (const [[x, y], ...rest] of strokes) {
          cx.moveTo(x, y);
          for (const [nextX, nextY] of rest) cx.lineTo(nextX, nextY);
        }
        cx.stroke();
      }}
    />
  );
}

/**
 * The composer's frame while files are dragged over it: a ring on its border and one line saying
 * that a drop lands here. Put it last inside the frame (a `relative` box with a 1pt border): it
 * reaches out by the border's width to lie on it, and takes no pointer.
 */
export function ComposerDropMark(props: { label?: string }) {
  return (
    <View
      accessibilityElementsHidden
      class={`absolute items-center justify-center ${COMPOSER_RADIUS_CLASS} border-2 border-blue`}
      style={{ left: -1, top: -1, right: -1, bottom: -1, pointerEvents: "none" }}
      testID="chat-composer-drop-mark"
    >
      <If when={props.label}>
        <View class="rounded-full border border-line-faint bg-card px-3 py-1">
          <Text class="text-sm text-(--text-sm) font-medium text-foreground">{props.label}</Text>
        </View>
      </If>
    </View>
  );
}

export function ChatComposer(props: ChatComposerProps) {
  let field: InputRef | undefined;
  const selection = signal({ start: 0, end: 0 });
  const focused = signal(false);
  // An input method's composition under way: its text is not in the draft yet on every platform.
  const composing = signal(false);
  const suggestionContext = signal<any>(null);
  // The candidate chosen with the arrows, for the list it was chosen in (suggestionIdentity).
  const suggestionIndex = signal({ identity: "", index: 0 });
  const historyIndex = signal(-1);
  const measures = signal(INITIAL_MEASURES);
  let applyingHistory = false;

  const value = () => String(props.value ?? "");
  let fieldText = untracked(value);
  const history = () => (Array.isArray(props.inputHistory) ? props.inputHistory : []).map((item) => String(item ?? "").trim()).filter(Boolean);
  const labels = () => props.suggestionLabels ?? { commands: "Commands", skills: "Skills", loading: "Loading...", empty: "No matches" };
  const fileLabels = () =>
    props.fileLabels ?? { files: "Attached files", preview: "Preview file", remove: "Remove from task", uploading: "Uploading...", failed: "Upload failed", retry: "Retry upload" };
  const editLabels = () =>
    props.editLabels ?? { title: "Editing", cancel: "Cancel", quote: `Editing your message: ${editQuoteLine(props.editQuote)}` };
  const voiceLabels = () =>
    props.voiceLabels ?? { recording: "Listening...", transcribing: "Transcribing...", discard: "Discard recording", previewOn: "Show live text", previewOff: "Hide live text" };
  const isEmpty = computed(() => value() === "");
  const trimmedEmpty = computed(() => value().trim() === "");
  const suggestionItems = computed((): any[] =>
    suggestionContext() === null ? [] : (buildComposerSuggestionItems as (options: unknown) => any[])({ context: suggestionContext(), commands: props.commands, skills: props.skills }),
  );
  // What the list says while it has no candidates: the skills' loading or their load error. Else
  // nothing; commands have neither (they fall back to the built-in list).
  const suggestionFeedback = computed(() => {
    if (suggestionContext()?.type !== "skill") return "";
    if (props.skillsLoading) return labels().loading;
    return String(props.skillsError ?? "");
  });
  // The token before the caret is a `/` or `$` one (the context stays while it is), but the popup
  // shows only with something in it: candidates, or the skills' feedback. A path (`/home/x`) or a
  // token nothing matches shows nothing and leaves every key to the field and the page.
  const suggestionsVisible = computed(() => suggestionContext() !== null && (suggestionItems().length > 0 || suggestionFeedback() !== ""));
  // The candidates as one sequence with their context: a new token, a narrower query or a list
  // that arrived meanwhile starts again at the first, never at a candidate chosen before.
  const suggestionIdentity = () => {
    const context = suggestionContext();
    if (!context) return "";
    const keys = suggestionItems().map((item) => String(item.key));
    return JSON.stringify([context.type, context.query, context.start, context.end, keys]);
  };
  const activeIndex = () => {
    const count = suggestionItems().length;
    const chosen = suggestionIndex();
    if (count === 0 || chosen.identity !== suggestionIdentity()) return 0;
    return Math.min(chosen.index, count - 1);
  };
  const suggestionTitle = () => (suggestionContext()?.type === "skill" ? labels().skills : labels().commands);
  const voiceActive = () => props.voiceState === "recording" || props.voiceState === "transcribing";
  const speakLabels = () => props.speakLabels ?? { idle: "Tap to speak", stop: "Stop and transcribe", stopShort: "Stop", keyboard: "Type instead" };
  // Voice mode. The person asked to type: the keyboard button or the page's shortcut
  // (focus({ typing: true })), a press on the field, or input in it. The focus alone is not asking:
  // the page gives it by itself after every send. Never stored; it ends with a send, with another
  // conversation, and when the empty field is no longer in use (below).
  const typing = signal(false);
  // The speak bar shows in the field's place: Voice mode, nothing in the draft and nothing being
  // composed, the person not typing, and no sent message being edited. A draft is never hidden.
  const barShown = computed(() => !!props.voiceFirst && isEmpty() && !composing() && !typing() && props.editQuote === undefined);
  const voiceElapsedText = () => {
    const total = Math.max(0, Math.floor(Number(props.voiceElapsed) || 0));
    return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, "0")}`;
  };
  const voiceStatusText = () =>
    props.voicePreview || (props.voiceState === "transcribing" ? voiceLabels().transcribing : voiceLabels().recording);
  const profiles = () => props.llmProfileItems ?? [];
  const selectedProfile = () => {
    const current = String(props.llmProfileValue ?? "").trim();
    return profiles().find((item) => String(item.value ?? "").trim() === current) ?? profiles()[0] ?? null;
  };
  // A profile's mark, in the menu and on the picker: its model vendor's logo, else a chip, in a
  // filled circle.
  const profileGlyph = (profile: ComposerProfileItem | null | undefined, testID: string) => (
    <LogoMark src={profile?.image} shape="circle" size={22} testID={testID} />
  );
  const profileTitle = () => {
    const label = String(props.llmProfileLabel ?? "").trim();
    const chosen = String(selectedProfile()?.title ?? "").trim();
    return label && chosen ? `${label}: ${chosen}` : label || chosen;
  };
  // In use: the field has the focus, one of the composer's menus is open, the voice is heard or
  // transcribed, or a sent message is being edited.
  const profileSheetOpen = signal(false);
  const addOpen = signal(false);
  const talkOn = computed(() => props.talkState !== undefined && props.talkState !== "off");
  const inUse = computed(() => focused() || addOpen() || profileSheetOpen() || voiceActive() || talkOn() || props.editQuote !== undefined);
  const expanded = signal(untracked(inUse));
  effect(() => {
    if (inUse()) {
      expanded.set(true);
      return;
    }
    if (!untracked(expanded)) return;
    const timer = setTimeout(() => expanded.set(false), COLLAPSE_DELAY_MS);
    cleanup(() => clearTimeout(timer));
  });
  // The empty field no longer in use: the person is not typing any more, and in Voice mode the bar
  // is back.
  effect(() => {
    if (!expanded() && isEmpty()) typing.set(false);
  });
  effect(() => {
    props.draftScope;
    typing.set(false);
  });
  // Leaving an edit with an empty draft ends typing too, even if the edit box was cleared first.
  let wasEditing = untracked(() => props.editQuote !== undefined);
  effect(() => {
    const editing = props.editQuote !== undefined;
    if (wasEditing && !editing && untracked(isEmpty)) typing.set(false);
    wasEditing = editing;
  });
  // The speak bar is one line in every state: while it shows, nothing expands the composer (not the
  // recording it makes, which has its time and its discard in the bar, nor a menu opened beside it).
  const rowsExpanded = () => expanded() && !barShown();
  // One row while the draft is empty and the composer is not in use; else the field goes above the
  // controls, across the whole row (composerRows.ts).
  const layout = signal<ComposerLayout>(ONE_ROW);
  // Two rows still in the one row's shape, for the frames before they ease to their own.
  const held = signal<ComposerHold | null>(null);
  const heldShape = () => {
    const hold = held();
    return hold ? composerHeldShape(hold, props.attachHidden ? ATTACH_HIDDEN_WIDTH : undefined, textPoints(COMPOSER_LINE_HEIGHT)) : null;
  };
  const multiRow = () => layout().rows === "two";
  // On one row the field is as tall as the controls with its line on their centre line
  // (composerField.ts); above them it is as tall as its text across the row.
  const fieldBox = () => {
    const hold = held();
    const line = textPoints(COMPOSER_LINE_HEIGHT);
    return hold ? composerHeldBox(hold, line) : composerFieldBox(multiRow(), layout().height, undefined, line);
  };
  // One line, cut with an ellipsis, over the field's first line (ComposerFieldSlot.tsx).
  const placeholderShown = computed(() => composerPlaceholderShown(props.placeholder, isEmpty() ? "" : "x", composing()));
  // The frame eases from one shape to the next, the field at one width; the history above moves with it.
  followComposerLayout(layout, value, measures, () => textPoints(COMPOSER_LINE_HEIGHT), rowsExpanded, held);
  // Enter sends where application shortcuts are on (lib/shortcutPolicy.ts) and is a new line where
  // they are off; while suggestions show it picks one, everywhere (the list is a popup).
  const enterSends = () => props.submitOnEnter !== false && shortcutsEligible();
  const submitBehavior = () => (enterSends() || suggestionsVisible() ? "submit" : "newline");

  function closeSuggestions() {
    suggestionContext.set(null);
    suggestionIndex.set({ identity: "", index: 0 });
  }

  function syncSuggestions(text: string, cursor: number) {
    if (props.disabled) {
      closeSuggestions();
      return;
    }
    const next = composerTriggerContext(text, Math.min(cursor, text.length), props.commands);
    if (!next) {
      closeSuggestions();
      return;
    }
    if (!sameContext(untracked(suggestionContext), next)) suggestionIndex.set({ identity: "", index: 0 });
    suggestionContext.set(next);
    if (next.type === "command") props.onRequestCommands?.();
    else if (next.type === "skill") props.onRequestSkills?.();
  }

  function resetHistory() {
    historyIndex.set(-1);
  }

  function setCaret(offset: number) {
    setTimeout(() => {
      field?.focus();
      field?.setSelection(offset, offset);
    }, 0);
  }

  // The focus goes to the field a moment after it is asked for. A composer gone by then (its topic
  // or its pane left) or turned read-only (a send under way) raises no keyboard.
  let gone = false;
  cleanup(() => {
    gone = true;
  });
  // The speak bar's button, and whether the keyboard focus is in the bar.
  let speakButton: ViewRef | undefined;
  // The bar takes no press before this (SPEAK_GUARD_MS).
  let speakGuardUntil = -Infinity;
  const guardSpeak = () => {
    speakGuardUntil = performance.now() + SPEAK_GUARD_MS;
  };
  function focusField(options: { preserveSelection?: boolean }) {
    field?.focus();
    if (!options.preserveSelection) {
      const length = untracked(value).length;
      field?.setSelection(length, length);
    }
  }
  function focus(options: { preserveSelection?: boolean; typing?: boolean } = {}) {
    if (props.disabled) return;
    // The field shows at once; its focus comes a moment later, as every focus here does (nsh gives
    // a view the focus with its next commit, never inside the press that asked: checked in Chrome).
    if (options.typing) typing.set(true);
    setTimeout(() => {
      if (gone || props.disabled || untracked(leaving)) {
        if (options.typing && !untracked(inUse)) typing.set(false);
        return;
      }
      // The surface that shows now, the draft settled: the bar's focus is the page's own, never a
      // press, and the bar records nothing for a moment after it.
      if (untracked(barShown)) {
        guardSpeak();
        speakButton?.focus();
        return;
      }
      focusField(options);
      // Asked to type and the field did not take the focus (no window focus, say): the empty
      // field is not in use, and the bar comes back as after any field left alone.
      if (options.typing) {
        setTimeout(() => {
          if (!gone && !untracked(inUse) && !untracked(expanded) && untracked(isEmpty)) typing.set(false);
        }, COLLAPSE_DELAY_MS);
      }
    }, 0);
  }
  // The bar taking the field's place: it takes no press for a moment, and the focus the field had
  // (the page's own, after a send or as the conversation opened) moves to it. The field under the
  // bar holds no focus: its keyboard goes down, and a key typed lands nowhere unseen.
  effect(() => {
    if (!barShown()) return;
    untracked(() => {
      guardSpeak();
      if (!focused()) return;
      field?.blur();
      setTimeout(() => {
        if (gone || props.disabled || untracked(leaving) || !untracked(barShown)) return;
        guardSpeak();
        speakButton?.focus();
      }, 0);
    });
  });
  function speak() {
    if (performance.now() < speakGuardUntil) return;
    if ((props.disabled && props.voiceState !== "recording") || props.voiceState === "transcribing" || untracked(talkOn)) return;
    props.onVoice?.();
  }

  // The pastes whose text waits for what they are found to be.
  const heldPastes = createHeldPastes({
    value: () => untracked(value),
    composing: () => untracked(composing),
    select: ({ start, end }) => field?.setSelection(start, end),
    insertText: (text) => {
      if (!gone) field?.insertText(text);
    },
  });
  const holdsPastes = untracked(() => !!props.holdPasteText && !!props.onPasteContent);
  effect(() => heldPastes.changed(value()));
  effect(() => {
    if (!composing()) setTimeout(() => !untracked(composing) && heldPastes.composed(), 0);
  });

  // Words put into the draft without the focus (dictated on a touch screen), for a screen reader.
  const announced = signal("");
  effect(() => {
    if (isEmpty()) announced.set("");
  });
  function insertText(raw: string, options: { focus?: boolean } = {}) {
    const text = String(raw ?? "");
    if (!text) return;
    resetHistory();
    const current = untracked(value);
    let start = current.length;
    let end = current.length;
    if (untracked(focused)) {
      const range = untracked(selection);
      start = Math.min(range.start, current.length);
      end = Math.min(Math.max(range.end, start), current.length);
    }
    const next = insertSpaced(current, start, end, text);
    props.onChange(next.value);
    if (options.focus === false && !untracked(focused)) {
      // The focus stays where it is, so a screen reader is told the words (the live region below).
      announced.set(text);
      return;
    }
    setCaret(next.caret);
  }

  function applySuggestion(item = suggestionItems()[activeIndex()]) {
    if (!item) return;
    const text = untracked(value);
    const context = composerTriggerContext(text, Math.min(untracked(selection).end, text.length), props.commands) || untracked(suggestionContext);
    if (!context) {
      closeSuggestions();
      return;
    }
    const insert = composerSuggestionInsertText(item.insertText || item.value || item.title);
    const next = replaceComposerSuggestionToken(text, context, insert);
    if (openModelCommand(next)) return;
    resetHistory();
    props.onChange(next);
    closeSuggestions();
    setCaret(context.start + insert.length);
  }

  function applyHistory(index: number, text: string) {
    applyingHistory = true;
    batch(() => {
      historyIndex.set(index);
      props.onChange(text);
    });
    applyingHistory = false;
    setCaret(text.length);
  }

  function historyStep(direction: "up" | "down") {
    const items = history();
    if (!items.length || props.disabled) return;
    const current = untracked(value);
    const index = untracked(historyIndex);
    const browsing = index >= 0 && current === items[index];
    if (!browsing && (current !== "" || direction === "down")) {
      resetHistory();
      return;
    }
    const next = direction === "up" ? (browsing ? Math.min(index + 1, items.length - 1) : 0) : Math.max(index - 1, -1);
    if (browsing && next === index) return;
    if (next < 0) {
      resetHistory();
      applyingHistory = true;
      props.onChange("");
      applyingHistory = false;
      return;
    }
    applyHistory(next, items[next]);
  }

  // The suggestion list is a popup while its keys are bound (below): Escape is its own then.
  // Not for the composer of a pane or a page going out: its keys are no longer anyone's.
  const shown = SystemBackScope();
  const leaving = () => shown !== null && !shown();
  trackPopup(() => focused() && !props.disabled && !leaving() && suggestionsVisible());
  const browsingHistory = computed(() => {
    const index = historyIndex();
    if (index < 0) return false;
    return value() === history()[index];
  });
  const hasHistory = computed(() => history().length > 0);
  const canStepHistoryUp = computed(() => hasHistory() && (isEmpty() || browsingHistory()));
  // The keys the field lends: the suggestion list's while it shows, else Up and Down through the
  // messages sent before while the field is empty or showing one of them.
  effect(() => {
    if (!focused() || props.disabled || leaving()) return;
    if (suggestionsVisible()) {
      const move = (step: number) => {
        const count = suggestionItems().length;
        if (count > 0) suggestionIndex.set({ identity: untracked(suggestionIdentity), index: (untracked(activeIndex) + step + count) % count });
      };
      cleanup(
        keymap.bind(
          {
            up: () => move(-1),
            down: () => move(1),
            tab: () => applySuggestion(),
            escape: () => closeSuggestions(),
          },
          { when: "always" },
        ),
      );
      return;
    }
    // The sent messages are an application shortcut (lib/shortcutPolicy.ts): where those are off,
    // Up and Down stay the field's own (the caret's).
    if (!shortcutsEligible()) return;
    const up = canStepHistoryUp();
    const down = browsingHistory();
    if (up) cleanup(keymap.bind("up", () => historyStep("up"), { when: "always" }));
    if (down) cleanup(keymap.bind("down", () => historyStep("down"), { when: "always" }));
  });

  // Escape leaves an edit, from the field or anywhere on the page (a web field's first Escape only
  // lets go of the focus). A popup over the page takes Escape instead, the suggestion list too
  // (trackPopup above): the binding is dropped meanwhile. Not while the edit is being sent.
  effect(() => {
    // An application shortcut too: off where those are (the edit's own Cancel button stays).
    if (!shortcutsEligible() || props.editQuote === undefined || props.sending || popupOpen() || leaving()) return;
    cleanup(keymap.bind("escape", () => props.onEditCancel?.(), { when: "always" }));
  });

  // Escape in the field stops the conversation's running task, where nothing else has the key.
  provideComposerStop({
    stop: () => props.stop,
    free: () => shortcutsEligible() && focused() && !props.disabled && !leaving() && !composing() && !suggestionsVisible(),
    editing: () => props.editQuote !== undefined,
  });

  // Typing other text leaves the sent message being browsed.
  effect(() => {
    const index = historyIndex();
    if (index < 0) return;
    const text = value();
    untracked(() => {
      if (!applyingHistory && index >= 0 && text !== history()[index]) resetHistory();
    });
  });

  effect(() => {
    if (props.disabled) untracked(closeSuggestions);
  });

  // The text the field itself reported last. A value from elsewhere (another topic's draft, an
  // edit's text, a send clearing the field) is not the text the token was found in: the
  // suggestions close, and the next keystroke or caret move finds the token again.
  effect(() => {
    const text = value();
    if (text === fieldText) return;
    fieldText = text;
    untracked(closeSuggestions);
    // Emptied from elsewhere (a send, an edit ended): the person's typing ended with it. Not by a
    // step through the sent messages back to the empty draft, which is typing still.
    if (text === "" && !applyingHistory) typing.set(false);
  });

  props.onReady?.({ focus, focused: () => untracked(focused), insertText, closeSuggestions });

  // On phones and touch screens the add menu and the model picker are the shared floating paper at
  // the foot of the screen (PopoverPicker's `sheet`; design/mobile-popups.md), where the software
  // keyboard is: on touch screens the keyboard goes down as one opens, as phones do for a popup
  // opened from a text field (the model picker's filter can raise it again: the paper then stands
  // on it). The text and its caret stay; the field takes the focus
  // back when the sheet closes without leading elsewhere (cancelled, a model chosen), so typing goes
  // on. Upload and Attach go on to a picker or a dialog, and leave the keyboard down. The desktops'
  // popups open at their trigger; the field takes the focus back after them too.
  const touchScreen = () => !platform.desktop;
  let refocusAfterSheet = false;
  function sheetOpened() {
    // On every screen: a list with a search field (the profile picker) takes the focus as it opens
    // (nsh 0.5), and the field gets it back once the list is gone.
    refocusAfterSheet = untracked(focused);
    if (touchScreen()) Keyboard.dismiss();
  }
  function sheetClosed() {
    if (!refocusAfterSheet) return;
    // After the item's onSelect, whichever order the menu reports them in.
    setTimeout(() => {
      if (!refocusAfterSheet) return;
      refocusAfterSheet = false;
      focus({ preserveSelection: true });
    }, 0);
  }
  function leaveFromSheet(action: () => void) {
    refocusAfterSheet = false;
    action();
  }

  trackPopup(profileSheetOpen);
  // The profile picker's and the add menu's lists open beyond the whole composer (as a dock's panel
  // over the dock): what they clear above and below their button is the frame around it
  // (PopoverPicker). Both sit at the frame's foot the same way, in both layouts.
  const frameHeight = signal(0);
  // The frame is glass over a conversation (not on the landing, where nothing scrolls behind it).
  const glass = () => !props.landing && glassEnabled();
  const boxHeight = signal(0);
  effect(() => {
    const below = boxHeight() > 0 && frameHeight() > 0 ? Math.max(0, boxHeight() - frameHeight()) : 0;
    untracked(() => props.onFootRoom?.(below));
  });
  const composerClearance = () => ({
    top: Math.max(0, frameHeight() - CONTROL_FROM_BOTTOM),
    bottom: CONTROL_FROM_BOTTOM - CONTROL_SIZE,
  });
  function profileSheetOpenChange(open: boolean) {
    profileSheetOpen.set(open);
    if (open) sheetOpened();
    else sheetClosed();
  }

  function openModelCommand(text: string) {
    if (text.trim().toLowerCase() !== "/model" || props.profileBadge || !profiles().length) return false;
    resetHistory();
    props.onChange("");
    closeSuggestions();
    profileSheetOpenChange(true);
    return true;
  }

  function onSubmitKey() {
    if (openModelCommand(untracked(value))) return;
    if (untracked(suggestionsVisible)) {
      if (suggestionItems().length) applySuggestion();
      return;
    }
    if (!untracked(enterSends)) return;
    props.onSubmit?.();
  }

  // Upload files on a touch screen asks Gallery or File first (the system's photo or document
  // picker); the keyboard stays down through it, as for the pickers. Cancelled, nothing changes.
  // On iOS the picker opens once the paper has gone (afterLayerGone: a picker presented while the
  // paper is dismissed went with it); elsewhere at once, from the press (a browser needs that).
  const sourceSheetOpen = signal(false);
  let chosenSource: AttachSource | null = null;
  function upload() {
    chosenSource = null;
    if (touchScreen() && props.onUploadFrom) sourceSheetOpen.set(true);
    else props.onUpload?.();
  }
  function chooseSource(source: AttachSource) {
    sourceSheetOpen.set(false);
    if (HAND_OFF_AFTER_CLOSE) chosenSource = source;
    else props.onUploadFrom?.(source);
  }
  function sourceSheetGone() {
    const source = chosenSource;
    chosenSource = null;
    if (source) afterLayerGone(() => props.onUploadFrom?.(source));
  }

  const addItems = () => [
    { id: "chat-composer-upload-files", label: props.uploadLabel || "", icon: "PhPaperclip" as IconName, onSelect: () => leaveFromSheet(upload) },
    props.onManage
      ? { id: "chat-composer-manage-workspaces", label: props.manageLabel || "", icon: "PhCube" as IconName, onSelect: () => leaveFromSheet(() => props.onManage?.({ sheet: touchScreen() || mobilePopups() })) }
      : { id: "chat-composer-add-workspace", label: props.attachLabel || "", icon: "PhCube" as IconName, onSelect: () => leaveFromSheet(() => props.onAttach?.()) },
    ...(props.onPlugins
      ? [{ id: "chat-composer-plugins", label: props.pluginsLabel || "", icon: "PhPuzzlePiece" as IconName, onSelect: () => leaveFromSheet(() => props.onPlugins?.({ sheet: touchScreen() || mobilePopups() })) }]
      : []),
  ];

  // The add button: a bare "+" in a 38pt circle (circleButtonClass, the menu's trigger draws its
  // own box), its label for screen readers only (the Vue console's `.chat-composer-add-menu`); the
  // line-soft fill while the menu is open or a workspace is attached. `named`: it carries the label
  // and testID itself (the touch screens' menu); PopoverPicker's trigger carries them on desktops.
  const addTrigger = (named = true): JSX.Element => (
    <View
      class={`${circleButtonClass({ size: "md" })} aria-expanded:bg-segment ${props.attachActive || addOpen() ? "bg-segment" : ""}`}
      accessibilityLabel={named ? props.addLabel : undefined}
      testID={named ? "chat-composer-add" : undefined}
    >
      <Icon name="PhPlus" size={14} color={props.attachActive ? "foreground" : "subtle"} />
    </View>
  );

  const addControl = () => (
    <If
      when={!props.attachDisabled && !props.uploading}
      else={
        // Uploading, it is a busy plain button (BusyBeam, busyLook).
        <View
          class={`${circleButtonClass({ size: "md" })} ${props.uploading ? "" : "opacity-50"}`}
          accessibilityLabel={props.addLabel}
          accessibilityState={{ busy: !!props.uploading }}
          testID="chat-composer-add"
        >
          <Icon name="PhPlus" size={14} color={props.uploading ? busyLook("plain").text : "subtle"} />
          <BusyBeam busy={!!props.uploading} variant="plain" short radius={19} testID="chat-composer-add-beam" />
        </View>
      }
    >
      {/* The shared popover beyond the composer (as the profile picker's), its tail to the
          button; on phones and touch screens its rows on the shared floating paper. */}
        <PopoverPicker
          items={addItems().map((item) => ({ value: item.id, title: item.label, icon: <Icon name={item.icon} size={16} color="subtle" /> }))}
          onChange={(id) => addItems().find((item) => item.id === id)?.onSelect()}
          // Each item goes on to a picker or a dialog: the field does not take the focus back as
          // the paper closes, before the item runs.
          onCommand={() => {
            refocusAfterSheet = false;
          }}
          trigger={() => addTrigger(false)}
          accessibilityLabel={props.addLabel ?? ""}
          sheet={touchScreen() ? true : undefined}
          placement="top"
          align="start"
          clearance={composerClearance()}
          gap={POPUP_GAP}
          widthClass="w-60"
          open={addOpen()}
          onOpenChange={(open) => {
            addOpen.set(open);
            if (open) sheetOpened();
            else sheetClosed();
          }}
          testID="chat-composer-add"
        />
    </If>
  );

  // The composer's last button: one circle, Send with something to send and the way into a voice
  // conversation without (where the agent has one, `talkAvailable`), its glyph moving from the
  // paper plane to the waveform and back in place (SendTalkGlyph). It goes by its look, not by
  // swapping parts (the Vue console's `.chat-composer-send`), so it keeps its place and its focus.
  //
  // Send: nothing to send, a hairline ring with a muted plane; ready, filled ink with a light one.
  // A running reply changes neither: Send is never Stop. While a message is being sent it is a busy
  // primary button (BusyBeam, busyLook).
  // The conversation: the mic's outlined circle with the waveform. In a conversation it is the filled
  // one whatever the draft, and a press ends it. The mic recording or transcribing, it is not
  // offered: the button is Send.
  const sendBusy = () => !!props.sending;
  const hasFiles = computed(() => (props.fileItems ?? []).length > 0);
  const hasReadyFiles = computed(() => {
    const items = props.fileItems ?? [];
    return items.some((item) => item.status === "ready") && !items.some((item) => item.status !== "ready");
  });
  const sendEmpty = computed(() => trimmedEmpty() && !hasReadyFiles());
  const talks = computed(() => !sendBusy() && (talkOn() || (!!props.talkAvailable && trimmedEmpty() && !hasFiles() && !voiceActive())));
  // On touch screens a tap on Send lowers the keyboard, as messaging apps do, so the reply is not
  // under it; the draft stays the parent's to clear or keep. The parent is told, so that it does not
  // give the field the focus back after the send, whatever the window's width (a tablet lays the
  // chat out as a desktop does). Enter and the desktops leave the keyboard as it is.
  function send() {
    if (openModelCommand(untracked(value))) return;
    lastSendPress = performance.now();
    if (!touchScreen()) {
      props.onSubmit?.();
      return;
    }
    Keyboard.dismiss();
    props.onSubmit?.({ keyboardDismissed: true });
  }
  function talk() {
    if (performance.now() - lastSendPress < TALK_AFTER_SEND_MS) return;
    // As Send does: the voice mode has no field, and the keyboard would stand over its foot.
    if (touchScreen()) Keyboard.dismiss();
    props.onTalk?.();
  }
  const sendVariant = computed((): CircleButtonVariant => {
    if (sendBusy()) return "plain";
    return (talks() ? talkOn() : !sendEmpty()) ? "primary" : "outlined";
  });
  const sendTone = computed((): TokenName => {
    if (sendBusy()) return busyLook("primary").text;
    return !talks() && sendEmpty() ? "muted-foreground" : circleIconColor(sendVariant());
  });
  const sendTint = computed(() => token(sendTone()) as string);
  const sendLook = computed(() => {
    if (talks()) return talkOn() ? "on" : "idle";
    return sendBusy() ? "busy" : sendEmpty() ? "empty" : "ready";
  });
  const sendControl = () => (
    <CircleButton
      onPress={() => (untracked(talks) ? talk() : send())}
      disabled={talks() ? props.disabled && !talkOn() : props.sendDisabled || sendBusy()}
      busy={sendBusy()}
      selected={talks() ? talkOn() : undefined}
      title={(talks() ? (talkOn() ? props.talkLabels?.end : props.talkLabels?.start) : props.sendLabel) ?? ""}
      testID={talks() ? "chat-composer-talk" : "chat-composer-send"}
      // The composer's own 38pt controls (composerField.ts), not the default round button.
      size="md"
      // Filled, it is the solid primary circle (its finish; faded while it cannot send).
      variant={sendVariant()}
      class={sendBusy() ? `border ${busyLook("primary").box}` : ""}
    >
      <View class="absolute inset-0 items-center justify-center">
        {/* Without a conversation to offer it is the plane's icon, always. Once there is one (the
            agent is asked as the page opens), the glyph is there in the shape it has then: only a
            change of the draft moves it. */}
        <If
          when={props.talkAvailable || talkOn()}
          else={
            <Image
              src={ICONS.PhPaperPlaneTilt}
              accessibilityElementsHidden
              testID={sendGlyphID(false, sendLook())}
              class="overflow-hidden absolute transition duration-[260ms]"
              style={{ width: SEND_GLYPH, height: SEND_GLYPH, tintColor: sendTint() }}
            />
          }
        >
          <SendTalkGlyph wave={talks()} tone={sendTone()} look={sendLook()} />
        </If>
      </View>
      <BusyBeam busy={sendBusy()} short radius={19} testID="chat-composer-send-beam" />
    </CircleButton>
  );

  // The mic, an outlined circle button (a 38-point ring, a 14-point glyph) whose presses count 3
  // points around it: a 44-point target for a finger. While it records it is filled red
  // (voiceButtonLook), and is selected for screen readers (pressing it still stops); while the
  // recording is transcribed it is the busy primary button Send is while sending (BusyBeam,
  // busyLook). The glyph's testID names its look and tint, for tests (no headless image query).
  const voiceLook = () => voiceButtonLook(props.voiceState);
  const voiceTint = (): TokenName => voiceLook().tint;
  const voiceControl = () => (
    <CircleButton
      onPress={() => props.onVoice?.()}
      disabled={props.disabled || props.voiceState === "transcribing"}
      busy={voiceLook().busy}
      selected={props.voiceState === "recording"}
      title={props.voiceLabel ?? ""}
      hitSlop={3}
      // The composer's own 38pt controls (composerField.ts), not the default round button.
      size="md"
      testID="chat-composer-voice"
      variant={voiceLook().variant}
      class={voiceLook().busy ? `border ${busyLook("primary").box}` : ""}
    >
      <View>
        <Icon
          name="PhMicrophone"
          size={14}
          color={voiceTint()}
          testID={`chat-composer-voice-icon.PhMicrophone.${voiceLook().look}.${voiceTint()}`}
        />
      </View>
      <BusyBeam busy={voiceLook().busy} short radius={19} testID="chat-composer-voice-beam" />
    </CircleButton>
  );

  // In the mic's place while the speak bar shows: the way to the field, whose focus is made in the
  // press itself (focus({ typing: true })).
  const keyboardControl = () => (
    <CircleButton
      onPress={() => focus({ typing: true })}
      disabled={props.disabled}
      title={speakLabels().keyboard}
      icon="PhKeyboard"
      hitSlop={3}
      size="md"
      testID="chat-composer-keyboard"
      variant="outlined"
    />
  );

  // The bar's dot: red while the person is heard, growing with their voice; the pending colour
  // while their words and the reply are on their way; the accent while the agent speaks.
  const talkDot = () => {
    const state = props.talkState;
    if (state === "hearing") return "bg-danger";
    if (state === "speaking") return "bg-primary";
    return state === "listening" ? "bg-muted-foreground" : "bg-status-pending";
  };
  const talkDotScale = () => {
    const state = props.talkState;
    if (state !== "listening" && state !== "hearing") return 1;
    return 1 + Math.min(Math.max(Number(props.talkLevel) || 0, 0), 1) * 1.5;
  };

  // The profile picker's pill: the profile's mark, its name while the composer is empty on wide
  // windows (the mark alone at phone widths and once there is a draft, to leave the field room;
  // the label and tip still name the profile), and a caret.
  const profilePill = () => (
    <View
      class={`h-[38px] flex-row items-center gap-1.5 rounded-full pl-2 pr-3 transition-colors duration-[180ms] hover:bg-hover active:bg-press ${
        profileSheetOpen() ? "bg-hover" : ""
      }`}
    >
      <View testID={`chat-composer-profile-icon.${selectedProfile()?.image ? "image" : "PhCpu"}`}>{profileGlyph(selectedProfile(), "chat-composer-profile-logo")}</View>
      <If when={!isMobile() && trimmedEmpty()}>
        <Text testID="chat-composer-profile-name" class="max-w-40 text-xs text-(--text-xs) text-subtle line-clamp-1">
          {selectedProfile()?.title || props.llmProfileLabel || ""}
        </Text>
      </If>
      <Icon name="PhCaretDown" size={11} color="muted-foreground" class={`transition duration-180 ${profileSheetOpen() ? "rotate-180" : ""}`} />
    </View>
  );

  // Desktops: a popover beyond the composer, as the add menu opens (nsh's Select lays its list over
  // or under the trigger, as the system's drop-down does, whatever `placement` says): it clears the
  // frame above the picker (below it where the room above is short), its tail to the pill. Phones
  // and touch screens: the same rows on the shared floating paper.
  function ProfilePopover() {
    const groupOf = (item: ComposerProfileItem) =>
      item.group || (coderBackendOfProfileValue(item.value) ? "coders" : "models");
    const tabs = () => {
      const list = profiles();
      const hasCoders = list.some((item) => groupOf(item) === "coders");
      const hasModels = list.some((item) => groupOf(item) === "models");
      return hasCoders && hasModels
        ? [
            { id: "models", label: String(translate("models_title") || "Models") },
            { id: "coders", label: String(translate("stats_coders_title") || "Coding agents") },
          ]
        : undefined;
    };
    return (
      <PopoverPicker
        items={profiles().map((item) => ({
          value: String(item.value ?? ""),
          title: item.title,
          subtitle: item.subtitle,
          group: groupOf(item),
          icon: profileGlyph(item, `chat-composer-profile-logo-${item.value || "default"}`),
        }))}
        tabs={tabs()}
        value={String(selectedProfile()?.value ?? "")}
        onChange={(next) => props.onLLMProfileChange?.(next.trim())}
        trigger={() => profilePill()}
        accessibilityLabel={profileTitle()}
        label={String(props.llmProfileLabel ?? "").trim()}
        filterPlaceholder="Filter"
        disabled={props.disabled}
        sheet={touchScreen() ? true : undefined}
        placement="top"
        align="end"
        clearance={composerClearance()}
        gap={POPUP_GAP}
        open={profileSheetOpen()}
        onOpenChange={(open) => profileSheetOpenChange(open)}
        testID="chat-composer-profile"
      />
    );
  }

  const coderBadgePill = () => {
    const badge = props.profileBadge;
    if (!badge) return null;
    const tipText = badge.label ? `${badge.label}: ${badge.title}` : badge.title;
    return (
      <View
        role="text"
        accessibilityLabel={tipText}
        tooltip={<Tip text={tipText} />}
        class="h-[38px] flex-row items-center gap-1.5 rounded-full pl-2 pr-3"
        testID="chat-composer-coder-badge"
      >
        <LogoMark src={badge.image} shape="circle" size={22} testID="chat-composer-coder-badge-logo" />
        <If when={!isMobile() && trimmedEmpty()}>
          <Text testID="chat-composer-coder-badge-name" class="max-w-40 text-xs text-(--text-xs) text-subtle line-clamp-1">
            {badge.title}
          </Text>
        </If>
      </View>
    );
  };

  const actions = () => (
    <View class={composerActionsClass(multiRow(), held())}>
            {/* On a narrow screen the speak bar takes the picker's room. */}
            <If when={!(barShown() && isMobile())}>
              <If when={Boolean(props.profileBadge)} else={<If when={profiles().length > 1 || (profileSheetOpen() && profiles().length > 0)}><ProfilePopover /></If>}>
                {coderBadgePill()}
              </If>
            </If>
            {/* Voice, while there is voice input and no conversation, whatever the draft; beside it the
                button that is Send or the way into a conversation, always there. While the speak bar
                shows, the bar is the mic, and the keyboard button has the mic's place. */}
            <If when={props.voiceAvailable && !talkOn()}>
              <If when={barShown()} else={voiceControl()}>
                {keyboardControl()}
              </If>
            </If>
            {sendControl()}
            {props.actionsEnd}
    </View>
  );

  // Files dragged over the frame from the file manager. The platform says when the drag enters the
  // frame, leaves it (for another target, the rest of the page or the window; a cancelled drag
  // leaves too) and drops; the mark shows between an enter and whichever of the others comes
  // first. The listeners are there only with `onDropFiles`, set once: a composer without it is no
  // drop target, and a drop over it goes to whatever listens around it.
  const dropOver = signal(false);
  const dropTarget = untracked(() => props.onDropFiles)
    ? {
        onFileDragEnter: () => dropOver.set(true),
        onFileDragLeave: () => dropOver.set(false),
        onFileDrop: (event: unknown) => {
          dropOver.set(false);
          const uris = droppedURIs(event);
          if (uris.length) props.onDropFiles?.(uris);
        },
      }
    : {};

  return (
    <View
      class={`gap-2 ${props.landing ? "w-full" : "pb-2.5"}`}
      testID={props.testID}
      onLayout={({ bounds }) => boxHeight.set(bounds.size.height)}
    >
      <View
        class={composerFrameClass(isMobile(), glass())}
        style={{ ...COMPOSER_TRANSITION, ...(glass() ? glassStyle() : {}) }}
        focusWithinStyle={COMPOSER_FOCUS}
        testID={glass() ? "chat-composer-frame.glass" : "chat-composer-frame"}
        onLayout={({ bounds }) => frameHeight.set(bounds.size.height)}
        onPress={() => {
          // A press on the field, or on the frame around it, is the person at the field (no key
          // need follow): in Voice mode it stays the field. With the bar showing, the press is the
          // bar's own, and one beside it only moves the focus to the bar.
          if (!props.disabled && !untracked(barShown)) typing.set(true);
          focus({ preserveSelection: true });
        }}
        // A toolbar's: a press in the frame (its add button, the model picker, Send, a suggestion)
        // leaves the field the focus it has. Since nsh 0.7 a press elsewhere ends a field's
        // editing on the desktops and the web. The frame itself is no stop of Tab (a press on it
        // focuses the field); the buttons in it still are, each by its own `focusable`.
        focusable={false}
        {...dropTarget}
      >
        {/* The candidates are a listbox of options; the skills' feedback alone (loading, a load
            error) is text under the same title, not an empty listbox. */}
        <If when={suggestionsVisible() && suggestionItems().length === 0}>
          <View
            class="gap-0.5 border-b border-line-faint p-1.5"
            android={{ accessibilityLiveRegion: "polite" }}
            testID="chat-composer-suggestions"
          >
            <Text class="px-2 font-mono text-xs text-(--text-xs) uppercase text-muted-foreground">{suggestionTitle()}</Text>
            <Text class="px-2 py-1 text-xs text-(--text-xs) text-muted-foreground" testID="chat-composer-suggestions-feedback">
              {suggestionFeedback()}
            </Text>
          </View>
        </If>
        <If when={suggestionsVisible() && suggestionItems().length > 0}>
          <View role="listbox" accessibilityLabel={suggestionTitle()} class="gap-0.5 border-b border-line-faint p-1.5" testID="chat-composer-suggestions">
            <Text class="px-2 font-mono text-xs text-(--text-xs) uppercase text-muted-foreground">{suggestionTitle()}</Text>
            <Each of={suggestionItems()} key={(item) => item.key}>
              {(item, index) => (
                <BaseButton
                  role="option"
                  selected={index() === activeIndex()}
                  onPress={() => applySuggestion(item())}
                  accessibilityLabel={item().title}
                  class="flex-row items-baseline gap-2 rounded-(--radius-control) corner-squircle px-2 py-1 hover:bg-hover selected:bg-selection"
                >
                  <Text class="font-mono text-sm text-(--text-sm) text-foreground">{item().title}</Text>
                  <If when={item().description}>
                    <Text class="flex-1 text-xs text-(--text-xs) text-muted-foreground line-clamp-1">{item().description}</Text>
                  </If>
                </BaseButton>
              )}
            </Each>
          </View>
        </If>
        <If when={(props.fileItems ?? []).length || props.workspaceItem}>
          <View class="flex-row flex-wrap items-start gap-1.5 px-2.5 pt-2.5" accessibilityLabel={fileLabels().files} testID="chat-composer-files">
            {/* The workspace the next message will use, chosen and not yet sent: a pill before the
                files', a cube where they have a paperclip. */}
            <If when={props.workspaceItem}>
              <View class={draftFilePillClass(false)} testID="chat-composer-workspace">
                <View
                  role="text"
                  accessibilityLabel={`${props.workspaceItem?.label}: ${props.workspaceItem?.path}`}
                  tooltip={<Tip text={`${props.workspaceItem?.label}: ${props.workspaceItem?.path}`} />}
                  class="min-w-0 shrink flex-row items-center gap-1.5"
                >
                  <Icon name="PhCube" size={13} color="subtle" />
                  <Text class="max-w-60 text-xs text-(--text-xs) text-foreground line-clamp-1" testID="chat-composer-workspace-path">
                    {props.workspaceItem?.path}
                  </Text>
                </View>
                <Button
                  variant="plain"
                  size="xxs"
                  pill
                  iconOnly
                  icon="PhXCircle"
                  title={props.workspaceItem?.removeLabel}
                  disabled={props.disabled}
                  onPress={() => props.onRemoveWorkspace?.()}
                  testID="chat-composer-workspace-remove"
                />
              </View>
            </If>
            <Each of={props.fileItems ?? []} key={(item) => item.id}>
              {(item) => (
                // A pill (filePill.ts): the file's glyph and name preview it, while it can be (an image
                // on the device at once, any file once uploaded); Retry and Remove are buttons of
                // their own beside it, so neither is ever a press on the preview.
                <View class={draftFilePillClass(item().status === "failed")} testID={`chat-composer-file-${item().id}`}>
                  <TipButton
                    disabled={!draftFilePreviewable(item())}
                    onPress={() => draftFilePreviewable(item()) && props.onPreviewFile?.(item())}
                    accessibilityLabel={`${fileLabels().preview}: ${item().name}`}
                    tooltip={<Tip text={item().status === "uploading" ? fileLabels().uploading : item().status === "failed" ? item().error || fileLabels().failed : fileLabels().preview} />}
                    class="min-w-0 shrink flex-row items-center gap-1.5"
                    testID="chat-composer-file-preview"
                  >
                    <Icon
                      name={fileIcon(item().name, (item().sourceFile as { type?: string } | undefined)?.type)}
                      size={13}
                      color={item().status === "failed" ? "danger" : "subtle"}
                    />
                    <View class="min-w-0 shrink gap-px">
                      <Text class="max-w-48 text-xs text-(--text-xs) text-foreground line-clamp-1">{item().name}</Text>
                      <If when={item().status === "uploading" || item().status === "failed"}>
                        <Text class={`max-w-60 text-xs text-(--text-xs) ${item().status === "failed" ? "text-danger" : "text-muted-foreground"} line-clamp-2`}>
                          {item().status === "uploading" ? fileLabels().uploading : item().error || fileLabels().failed}
                        </Text>
                      </If>
                      {/* Stored, but not what the model is shown (an image over its size). */}
                      <If when={item().status === "ready" && item().note}>
                        <Text class="max-w-60 text-xs text-(--text-xs) text-warn-dark line-clamp-2" testID="chat-composer-file-note">
                          {String(item().note)}
                        </Text>
                      </If>
                    </View>
                  </TipButton>
                  {/* No Retry for a refusal the same bytes would meet again (a size over a limit). */}
                  <If when={item().status === "failed" && item().sourceFile && item().retryable !== false}>
                    <Button
                      variant="plain"
                      size="xxs"
                      pill
                      label={fileLabels().retry}
                      disabled={props.disabled || props.attachDisabled}
                      onPress={() => props.onRetryFile?.(item())}
                    />
                  </If>
                  <Button
                    variant="plain"
                    size="xxs"
                    pill
                    iconOnly
                    icon="PhXCircle"
                    title={`${fileLabels().remove}: ${item().name}`}
                    disabled={props.disabled}
                    onPress={() => props.onRemoveFile?.(item())}
                    testID="chat-composer-file-remove"
                  />
                </View>
              )}
            </Each>
          </View>
        </If>
        {/* The message being edited, on one line however long it is (cut with an ellipsis), Cancel at
            the right: the voice bar's shape, a pencil where its dot is. */}
        <If when={props.editQuote !== undefined}>
          <View class={COMPOSER_QUOTE_BAR_CLASS} testID="chat-composer-edit-quote">
            <Icon name="PhPencilSimple" size={13} color="blue" />
            <View
              role="text"
              accessibilityLabel={editLabels().quote}
              class="min-w-0 flex-1 flex-row items-center gap-2"
              testID="chat-composer-edit-quote-line"
            >
              <Text class="shrink-0 font-mono text-(--text-11) uppercase tracking-[0.04em] text-subtle">{editLabels().title}</Text>
              <Text class="min-w-0 flex-1 text-sm text-(--text-sm) text-muted-foreground line-clamp-1" testID="chat-composer-edit-quote-text">
                {editQuoteLine(props.editQuote)}
              </Text>
            </View>
            <Button
              variant="plain"
              size="xxs"
              label={editLabels().cancel}
              disabled={!!props.sending}
              onPress={() => props.onEditCancel?.()}
              class="shrink-0 rounded-full"
              testID="chat-composer-edit-cancel"
            />
          </View>
        </If>
        <If when={talkOn()}>
          {/* The conversation's bar, the voice bar's shape: what it does now. It takes no press. */}
          <View role="text" class={COMPOSER_VOICE_BAR_CLASS} testID="chat-composer-talk-strip">
            <View class="size-4 items-center justify-center">
              <View
                class={`size-2 rounded-full ${talkDot()}`}
                style={{ transform: [{ scale: talkDotScale() }], transitionProperty: "transform", transitionDuration: "120ms" }}
                testID={`chat-composer-talk-dot.${props.talkState}`}
              />
            </View>
            <Text class="flex-1 py-1 text-sm text-(--text-sm) text-foreground line-clamp-1">{props.talkLabels?.status[props.talkState ?? ""] ?? ""}</Text>
          </View>
        </If>
        {/* Not with the speak bar, which has the time and the discard itself, on its one line. */}
        <If when={voiceActive() && !barShown()}>
          <View role="text" class={COMPOSER_VOICE_BAR_CLASS} testID="chat-composer-voice-strip">
            <View class={`size-2 rounded-full ${props.voiceState === "recording" ? "bg-danger" : "bg-status-pending"}`} />
            <Text class="font-mono text-xs text-(--text-xs) text-subtle">{voiceElapsedText()}</Text>
            <Text class={`flex-1 text-sm text-(--text-sm) ${props.voicePreview ? "text-foreground" : "text-muted-foreground"} line-clamp-2`}>
              {voiceStatusText()}
            </Text>
            <If when={props.voicePreviewEnabled !== null && props.voicePreviewEnabled !== undefined && props.voiceState === "recording"}>
              <Button
                variant="plain"
                size="xxs"
                pill
                iconOnly
                icon={props.voicePreviewEnabled ? "PhEye" : "PhEyeSlash"}
                title={props.voicePreviewEnabled ? voiceLabels().previewOff : voiceLabels().previewOn}
                selected={props.voicePreviewEnabled === true}
                onPress={() => props.onVoicePreviewToggle?.()}
              />
            </If>
            <If when={props.voiceState === "recording"}>
              <Button variant="plain" size="xxs" pill iconOnly icon="PhX" title={voiceLabels().discard} onPress={() => props.onVoiceCancel?.()} />
            </If>
          </View>
        </If>
        {/* One row (add, the field, actions) while there is no draft and the composer is not in use;
            else the field goes above the controls across the whole width (composerRows.ts). The
            field stays the same element, so it keeps its focus, caret and composition;
            ComposerMeasure measures the draft across the row. Its slot draws the placeholder on one
            line (ComposerFieldSlot.tsx). */}
        <View class={composerRowClass(multiRow())} style={heldShape() ? { height: heldShape()?.height } : undefined} testID={props.onPasteContent ? "chat-composer-takes-files" : undefined}>
          <ComposerMeasure text={value()} onMeasure={(next) => measures.set(next)} />
          {/* The add button, in a view that is always there: before the field on one row, at the
              frame's foot on two. It and the actions are the same views in both layouts, before and
              after the field's slot. Were they made again as the rows change, a control that takes
              the keyboard focus from the empty field (Tab) would go as it got it, and one coming
              back before the slot made the row move the slot after it: a native move of a focused
              field drops its focus on the phones while the keyboard stays up. */}
          <View class={composerLeadClass(multiRow())} testID="chat-composer-lead">
            <If
              when={props.attachHidden}
              else={addControl()}
            >
              {/* Without the add button the text keeps clear of the pill's round end (28pt in, as a
                  list's names stand from its markers). */}
              <View style={{ width: ATTACH_HIDDEN_WIDTH }} accessibilityElementsHidden />
            </If>
          </View>
          <ComposerFieldSlot
            rows={layout().rows}
            placeholder={props.placeholder}
            shown={placeholderShown() && !barShown()}
            hidden={barShown()}
            onFieldTouch={() => {
              if (!props.disabled && !untracked(barShown)) typing.set(true);
            }}
            lineTop={fieldBox().paddingTop}
            held={heldShape()}
            testID="chat-composer-placeholder"
          >
            <Input
              ref={field}
              value={value()}
              multiline
              submitBehavior={submitBehavior()}
              returnKeyType={enterSends() ? "send" : "default"}
              placeholder={props.placeholder}
              // Under the speak bar it has no name for a screen reader to find (its slot hides it).
              accessibilityLabel={barShown() ? undefined : props.placeholder}
              readonly={props.disabled}
              autoCapitalize="sentences"
              testID="chat-composer-input"
              onFocus={() => focused.set(true)}
              onBlur={() => {
                focused.set(false);
                composing.set(false);
              }}
              onCompositionChange={({ composing: active, text }) => {
                composing.set(active && text !== "");
                if (active && text !== "") typing.set(true);
              }}
              onChange={({ value: next }) => {
                fieldText = next;
                typing.set(true);
                resetHistory();
                props.onChange(next);
                const range = untracked(selection);
                syncSuggestions(next, range.end > next.length || range.end === 0 ? next.length : range.end);
              }}
              onSelectionChange={({ start, end }) => {
                selection.set({ start, end });
                heldPastes.selected({ start, end });
                syncSuggestions(untracked(value), end);
              }}
              onSubmit={onSubmitKey}
              pasteBehavior={holdsPastes ? "report" : "insert"}
              onPaste={(event) => {
                const content = pastedContent(event);
                props.onPasteContent?.(content, holdsPastes && !content.inserted ? heldPastes.hold(content.text) : undefined);
              }}
              class={COMPOSER_INPUT_CLASS}
              style={fieldBox()}
            />
          </ComposerFieldSlot>
          {/* Voice mode's empty composer: the speak bar in the field's place, on the one row. */}
          <If when={barShown()}>
            <ComposerSpeakBar
              state={props.voiceState ?? "idle"}
              elapsed={voiceElapsedText()}
              preview={props.voicePreview}
              labels={{ idle: speakLabels().idle, stop: speakLabels().stop, stopShort: speakLabels().stopShort, transcribing: voiceLabels().transcribing, discard: voiceLabels().discard }}
              narrow={isMobile()}
              // A voice conversation has the microphone: the bar takes no press meanwhile.
              disabled={props.disabled || talkOn()}
              onPress={speak}
              onCancel={() => props.onVoiceCancel?.()}
              onButton={(button) => {
                speakButton = button;
              }}
            />
          </If>
          {actions()}
        </View>
        {/* Dictated words that came without moving the focus, said by a screen reader as they come
            (a polite live region, always there so that a change of its words is what is said; nothing
            is drawn, the draft shows them). */}
        <View
          class="absolute size-px overflow-hidden opacity-0"
          style={{ pointerEvents: "none" }}
          accessibilityLiveRegion="polite"
          android={{ accessibilityLiveRegion: "polite" }}
          testID="chat-composer-announced"
        >
          <If when={announced() !== ""}>
            <Text class="text-xs text-(--text-xs)">{announced()}</Text>
          </If>
        </View>
        {/* While files are dragged over the frame: a ring on its border and one line saying a drop
            lands here. It takes no pointer, so the frame under it stays the target. */}
        <If when={dropOver()}>
          <ComposerDropMark label={props.dropLabel} />
        </If>
        {/* While a task runs, the border beam travels the frame (design/ui-refresh.html §5); Send
            is untouched by it. */}
        <If when={props.running}>
          <BorderBeam length={96} radius={COMPOSER_RADIUS} testID="chat-composer-beam" />
        </If>
      </View>
      <AttachSourceSheet
        open={sourceSheetOpen()}
        onClose={() => sourceSheetOpen.set(false)}
        onClosed={sourceSheetGone}
        onChoose={chooseSource}
        labels={props.uploadSourceLabels}
      />
    </View>
  );
}
