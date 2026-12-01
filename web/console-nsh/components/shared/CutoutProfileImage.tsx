// A round profile image with a notch cut out of it where a badge or a status mark sits: what lies behind
// (the paper and its grid, a row's hover or selection tint) shows through the gap, as the Vue
// console's CSS masks do (OverviewView.css .endpoint-overview-portrait, ContactsView.css
// .contacts-index-kind .contact-profile-image). Masks of that shape are web-only in nsh, so the profile image is
// drawn on a Canvas clipped to the disc and then to everything but the notch (an evenodd path),
// which every platform draws. Its content: an image cropped to cover the disc, or a drawing of
// its own (a logo, an initial) while there is no image. A faint inner hairline keeps a pale
// profile image from melting into the paper; the notch cuts it too.
import type { CanvasRenderingContext2D, ImageAsset, StyleProp, ViewStyle } from "nsh";
import { Canvas, Path2D, View } from "nsh";
import { createImageUse, ImageOf, type ImageUse } from "./usableImage";

/** The notch: a circle (`r`) or a rounded box (`w`, `h`, `radius`), in the profile image's points. */
export type Notch = { x: number; y: number; r: number } | { x: number; y: number; w: number; h: number; radius?: number };

export interface CutoutProfileImageProps {
  /** The profile image's diameter in points. */
  size: number;
  /** The image (natively not a `blob:` URL: no native canvas draws one), cropped to cover the disc; while it loads (or fails, or without one) `paint` draws instead. */
  src?: string | ImageAsset | null;
  /** In place of `src`: the image, followed by its owner. */
  image?: ImageUse;
  /** Draws the profile image without an image, in a `size` square (already clipped). */
  paint?: (cx: CanvasRenderingContext2D, size: number) => void;
  /** The notch cut out of the profile image; none draws a whole disc. */
  notch?: Notch | null;
  /** The disc's fill under the image or the drawing. */
  background?: string;
  /** The inner hairline's colour (Vue: color-mix(in srgb, --q-c-dark 9%, transparent)). */
  hairline?: string;
  /** The image could not be loaded, or cannot be shown. */
  onError?: () => void;
  class?: string;
  style?: StyleProp<ViewStyle>;
  testID?: string;
}

export const PROFILE_IMAGE_HAIRLINE = "rgba(24, 24, 50, 0.09)";

export function CutoutProfileImage(props: CutoutProfileImageProps) {
  // The canvas's own loads report nothing, so a view beside it, not seen, says when the image can be
  // drawn and how large it is (the crop needs that).
  const image = props.image ?? createImageUse(() => props.src, { onFailed: () => props.onError?.() });

  const draw = (cx: CanvasRenderingContext2D) => {
    const size = props.size;
    const half = size / 2;
    const notch = props.notch;
    const picture = image.usable();
    cx.save();
    cx.beginPath();
    cx.arc(half, half, half, 0, Math.PI * 2);
    cx.clip();
    if (notch) {
      // Everything around the notch: a box past the disc, and the notch inside it (evenodd).
      const around = new Path2D();
      around.rect(-1, -1, size + 2, size + 2);
      if ("r" in notch) {
        around.moveTo(notch.x + notch.r, notch.y);
        around.arc(notch.x, notch.y, notch.r, 0, Math.PI * 2);
      } else {
        around.roundRect(notch.x, notch.y, notch.w, notch.h, notch.radius ?? 0);
      }
      cx.clip(around, "evenodd");
    }
    if (props.background) {
      cx.fillStyle = props.background;
      cx.fillRect(0, 0, size, size);
    }
    if (picture) {
      // object-fit: cover, centred.
      const scale = Math.max(size / picture.width, size / picture.height);
      const sw = size / scale;
      const sh = size / scale;
      cx.drawImage(picture.src, (picture.width - sw) / 2, (picture.height - sh) / 2, sw, sh, 0, 0, size, size);
    } else {
      props.paint?.(cx, size);
    }
    if (props.hairline !== "none") {
      cx.strokeStyle = props.hairline ?? PROFILE_IMAGE_HAIRLINE;
      cx.lineWidth = 1;
      cx.beginPath();
      cx.arc(half, half, half - 0.5, 0, Math.PI * 2);
      cx.stroke();
    }
    cx.restore();
  };

  return (
    <View
      accessibilityElementsHidden
      class={`overflow-hidden ${props.class ?? ""}`}
      style={[{ width: props.size, height: props.size, flexShrink: 0 }, props.style]}
    >
      <ImageOf use={image} hidden class="absolute left-0 top-0" style={{ width: props.size, height: props.size, objectFit: "cover" }} />
      <Canvas accessibilityElementsHidden style={{ width: props.size, height: props.size }} testID={props.testID} draw={draw} />
    </View>
  );
}
