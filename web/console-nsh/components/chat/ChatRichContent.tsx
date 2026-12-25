// A message's text: Markdown, with each ```artifact block (path= and dir_name= lines) shown as an
// artifact preview card, and each ```canvas block (a plugin= line) as the way to that plugin's
// canvas beside the conversation. Ported from web/console/src/components/ChatRichContent.js.
import type { JSX } from "nsh";
import { platform, View } from "nsh";
import type { TextViewClasses } from "nsh/base";
import { ArtifactPreviewCard, type ArtifactFields, type ArtifactPreviews } from "./ArtifactPreviewCard";
import { ChatMarkdown } from "./ChatMarkdown";
import { Button } from "../ui";
import { t } from "../knowledge/parts";
import { canvasBlockPlugin } from "../../lib/pluginCanvas";

export interface RichSegment {
  key: string;
  kind: "markdown" | "artifact" | "canvas";
  source?: string;
  artifact?: ArtifactFields;
  /** The plugin a canvas block names. */
  plugin?: string;
}

function parseArtifactFields(raw: string): ArtifactFields | null {
  const fields: Record<string, string> = {};
  for (const line of String(raw || "").split(/\r?\n/u)) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const idx = trimmed.indexOf("=");
    if (idx <= 0) continue;
    const key = trimmed.slice(0, idx).trim().toLowerCase();
    let value = trimmed.slice(idx + 1).trim();
    if ((value.startsWith('"') && value.endsWith('"')) || (value.startsWith("'") && value.endsWith("'"))) {
      value = value.slice(1, -1);
    }
    if (key) fields[key] = value;
  }
  return fields.path && fields.dir_name ? fields : null;
}

/** The Markdown, artifact and canvas parts of a text, in order. */
export function splitArtifactSegments(source: string): RichSegment[] {
  const text = String(source || "");
  if (!text) return [];
  const segments: RichSegment[] = [];
  const re = /(^|\n)(`{3,}|~{3,})[ \t]*(artifact|canvas)[^\n]*\n([\s\S]*?)\n\2[ \t]*(?=\n|$)/gu;
  let lastIndex = 0;
  let index = 0;
  for (const match of text.matchAll(re)) {
    const prefix = match[1] || "";
    const blockStart = (match.index ?? 0) + prefix.length;
    const blockEnd = (match.index ?? 0) + match[0].length;
    const before = text.slice(lastIndex, blockStart);
    if (before.trim()) {
      segments.push({ key: `markdown:${index}`, kind: "markdown", source: before });
      index += 1;
    }
    const plugin = match[3] === "canvas" ? canvasBlockPlugin(match[4]) : "";
    const artifact = match[3] === "artifact" ? parseArtifactFields(match[4]) : null;
    if (plugin) {
      segments.push({ key: `canvas:${index}:${plugin}`, kind: "canvas", plugin });
    } else if (artifact) {
      segments.push({ key: `artifact:${index}:${artifact.path}`, kind: "artifact", artifact });
    } else {
      segments.push({ key: `markdown:${index}`, kind: "markdown", source: text.slice(blockStart, blockEnd) });
    }
    index += 1;
    lastIndex = blockEnd;
  }
  const rest = text.slice(lastIndex);
  if (rest.trim()) segments.push({ key: `markdown:${index}`, kind: "markdown", source: rest });
  return segments;
}

/** Whether a text has an artifact block (the reply whose preview opens by itself). */
export function hasArtifactBlock(raw: string) {
  return /(^|\n)(`{3,}|~{3,})[ \t]*artifact[^\n]*\n/iu.test(String(raw || ""));
}

// On Android a tap on selectable text stays in the text (nsh's TextBox), and never reaches the view
// around it, so in the phone apps text in something pressed is not selectable. On the web and the
// desktop a drag selects and a click presses.
const TAPS_STAY_IN_TEXT = platform.os === "android" || platform.os === "ios";

/**
 * Keeps the presses on controls of its own (a disabled one's too, which would go to the view
 * around) from the view they are in. It is no control itself.
 */
function ownPresses(content: () => JSX.Element) {
  return (
    <View role="group" focusable={false} accessible={false} class="cursor-auto" onPress={() => {}} testID="chat-rich-own-presses">
      {content()}
    </View>
  );
}

export function ChatRichContent(props: {
  source: string;
  /** The key of the message, for the state of its artifact cards. */
  ownerKey: string;
  endpointRef: string;
  fallbackTopicID?: string;
  autoPreview?: boolean;
  streaming?: boolean;
  previews: ArtifactPreviews;
  class?: string;
  /** Overrides `ChatMarkdown`'s document text size token (e.g. a Solo summary matching its card title). */
  markdownTextClass?: string;
  /** Overrides `ChatMarkdown`'s part classes (already merged via `markdownClasses`). */
  markdownClasses?: TextViewClasses;
  /** Shows a plugin's canvas beside the conversation; without it a canvas block stays as written. */
  onOpenCanvas?: (plugin: string) => void;
  /**
   * It is in a view that opens something when pressed (a work thread's card): presses on its text
   * are that view's, those on its links and buttons, and anywhere on an artifact card, its own.
   */
  inPressable?: boolean;
}) {
  const artifactCard = (segment: () => RichSegment) => (
    <ArtifactPreviewCard
      artifact={segment().artifact ?? {}}
      endpointRef={props.endpointRef}
      fallbackTopicID={props.fallbackTopicID}
      autoPreview={props.autoPreview}
      stateKey={`${props.ownerKey}|${segment().key}`}
      previews={props.previews}
    />
  );
  const canvasButton = (segment: () => RichSegment) => (
    <View class="flex-row">
      <Button
        variant="outlined"
        size="sm"
        icon="PhPuzzlePiece"
        label={t("chat_canvas_card", { name: segment().plugin ?? "" })}
        onPress={() => props.onOpenCanvas?.(segment().plugin ?? "")}
        testID="chat-canvas-open"
      />
    </View>
  );
  // A canvas block nothing here can open (another agent's words) is shown as it was written.
  const segments = () =>
    splitArtifactSegments(props.source).map((segment) =>
      segment.kind === "canvas" && !props.onOpenCanvas
        ? { key: segment.key, kind: "markdown" as const, source: "```\nplugin=" + (segment.plugin ?? "") + "\n```" }
        : segment,
    );
  return (
    <View class={`${props.markdownClasses ? "gap-2" : "gap-3"} ${props.class ?? ""}`}>
      <Each of={segments()} key={(segment) => segment.key}>
        {(segment) => (
          <If
            when={segment().kind === "artifact"}
            else={
              <If
                when={segment().kind === "canvas"}
                else={
                  <ChatMarkdown
                    source={segment().source ?? ""}
                    streaming={props.streaming}
                    textClass={props.markdownTextClass}
                    classes={props.markdownClasses}
                    selectable={!(props.inPressable && TAPS_STAY_IN_TEXT)}
                  />
                }
              >
                <If when={props.inPressable} else={canvasButton(segment)}>
                  {ownPresses(() => canvasButton(segment))}
                </If>
              </If>
            }
          >
            <If when={props.inPressable} else={artifactCard(segment)}>
              {ownPresses(() => artifactCard(segment))}
            </If>
          </If>
        )}
      </Each>
    </View>
  );
}
