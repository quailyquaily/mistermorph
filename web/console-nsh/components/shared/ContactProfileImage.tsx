// ContactProfileImage shows a contact's profile image, or its initial. The profile image is the contact's own, stored by
// its runtime and downloaded through /api/proxy/download when the profile image is created (a List creates
// its rows as they scroll into view), or imageURL, an image the Console already holds (an Agent Link
// contact's agent profile image, a data URL), which takes precedence.
//
// Ported from web/console/src/components/ContactProfileImage.js. The Vue version waited for an
// IntersectionObserver; nsh has none, so the download starts when the profile image is made, and a
// module-level cache keeps recycled List rows from downloading the same profile image again.
//
// Until there is an image that can be shown (none, still loading, failed, nothing in it: see
// usableImage.tsx) it is a placeholder: the initial on the theme's `profile image` fill in its
// `profile-image-foreground`, both following a change of theme. A photo keeps its white backing in every
// theme.
import { Buffer } from "buffer";
import { cleanup, computed, effect, platform, signal, Text, token, untracked, View } from "nsh";
import { CutoutProfileImage } from "./CutoutProfileImage";
import { createImageUse, ImageOf, type ImageSource } from "./usableImage";
import { runtimeApiDownloadForEndpoint } from "../../lib/core/context.js";

export interface ContactProfileImageProps {
  /** The contact: its `profile_image_url` is the runtime path of its profile image. */
  item: { profile_image_url?: string | null; [key: string]: unknown } | null | undefined;
  /** An image the Console already holds; wins over the contact's own profile image. */
  imageURL?: string;
  /** The name whose first letter shows when there is no image. */
  name?: string;
  /** The endpoint the contact belongs to (its profile image is downloaded from there). */
  endpointRef: string;
  /** `list` (40 points), `detail` (64 points), or a diameter of its own in points (the Contacts
   * library's cards and panel). */
  size?: "list" | "detail" | number;
  /** A round notch cut out of the profile image where a badge sits (its centre and radius, in points): the
   * row behind shows through the gap instead of the badge wearing a ring. Drawn on a canvas
   * (CutoutProfileImage), so every platform cuts it. */
  notch?: { x: number; y: number; r: number };
  class?: string;
  testID?: string;
}

/** What lies behind a photo (a transparent one shows it), in every theme. */
const PHOTO_BACKING = "#ffffff";
const CACHE_LIMIT = 200;
// endpointRef + "\u0000" + path -> its URL (imageURL), oldest first.
const downloaded = new Map<string, string>();
// The downloads that gave no usable image: the next one of each asks the server again, where the
// browser's own cache (the profile images are kept a week) would give the same bytes back.
const broken = new Set<string>();

/**
 * A URL of the downloaded bytes. In a browser an object URL; natively their data URL, since nsh's
 * native canvases draw no `blob:` image (FT217: a notched profile image was its white backing and nothing
 * on it: `Image.getSize`, which it trusted then, does read a blob's header).
 */
async function imageURL(blob: Blob) {
  if (platform.os === "web") return URL.createObjectURL(blob);
  return `data:${blob.type || "image/jpeg"};base64,${Buffer.from(await blob.arrayBuffer()).toString("base64")}`;
}

function release(url: string) {
  if (url.startsWith("blob:")) URL.revokeObjectURL(url);
}

function remember(key: string, url: string) {
  downloaded.delete(key);
  downloaded.set(key, url);
  while (downloaded.size > CACHE_LIMIT) {
    const oldest = downloaded.keys().next().value as string;
    const stale = downloaded.get(oldest);
    downloaded.delete(oldest);
    if (stale) release(stale);
  }
}

/** Forgets the download `url` of `key`, whose bytes are no image; a newer one of the same profile image stays. */
function forget(key: string, url: ImageSource) {
  if (!key || downloaded.get(key) !== url) return;
  downloaded.delete(key);
  broken.add(key);
  release(String(url));
}

/** The first letter of `name`, upper-cased, or "?". */
export function contactInitial(name: string | undefined | null) {
  return Array.from(String(name || "").trim())[0]?.toUpperCase() || "?";
}

export function ContactProfileImage(props: ContactProfileImageProps) {
  // The download's answer, and what it is of (an answer of another endpoint's or profile image's is none).
  const source = signal({ key: "", url: "" });
  let requestID = 0;

  // Computed, so a new contact object with the same profile image (a reloaded list) does not reload it.
  const directURL = computed(() => String(props.imageURL || "").trim());
  const profileImagePath = computed(() => (directURL() ? "" : String(props.item?.profile_image_url || "").trim()));
  const endpoint = computed(() => String(props.endpointRef || "").trim());
  const downloadKey = computed(() => (endpoint() && profileImagePath() ? `${endpoint()}\u0000${profileImagePath()}` : ""));
  const image = createImageUse(() => directURL() || (downloadKey() && source().key === downloadKey() ? source().url : ""), {
    scope: endpoint,
    onFailed: (src) => forget(untracked(source).key, src),
  });
  const photo = () => Boolean(image.usable());
  const fill = () => (photo() ? PHOTO_BACKING : String(token("profile-image")));
  const dimension = () => (typeof props.size === "number" ? props.size : props.size === "detail" ? 64 : 40);

  async function load(key: string, endpointRef: string, path: string, ticket: number) {
    const cached = downloaded.get(key);
    if (cached) {
      source.set({ key, url: cached });
      return;
    }
    try {
      const blob = (await runtimeApiDownloadForEndpoint(endpointRef, path, { cache: broken.has(key) ? "reload" : "force-cache" })) as Blob;
      if (!(blob?.size > 0)) throw new Error("the profile image is empty");
      broken.delete(key);
      const url = await imageURL(blob);
      remember(key, url);
      if (ticket === requestID) source.set({ key, url });
    } catch (error) {
      if (ticket === requestID) console.warn("contact profile image", path, (error as Error)?.message);
    }
  }

  effect(() => {
    const key = downloadKey();
    untracked(() => {
      requestID += 1;
      source.set({ key: "", url: "" });
      if (key) void load(key, endpoint(), profileImagePath(), requestID);
    });
  });
  cleanup(() => {
    requestID += 1;
  });

  const initial = () => (
    <Text
      class={`font-semibold leading-none text-profile-image-foreground ${typeof props.size === "number" ? "" : props.size === "detail" ? "text-(--text-22)" : "text-(--text-15)"}`}
      // A diameter of its own: the initial at the same share of it as the 64pt profile image's 22pt.
      style={typeof props.size === "number" ? { fontSize: Math.round(props.size * 0.34) } : undefined}
    >
      {contactInitial(props.name)}
    </Text>
  );
  // With a notch, the disc (its fill, the image, the hairline) is drawn cut; the initial sits on
  // it, clear of the notch.
  if (props.notch) {
    return (
      <View
        testID={props.testID}
        accessibilityElementsHidden
        class={`items-center justify-center ${props.class ?? ""}`}
        style={{ width: dimension(), height: dimension(), minWidth: dimension() }}
      >
        <CutoutProfileImage
          size={dimension()}
          image={image}
          background={fill()}
          notch={props.notch}
          class="absolute left-0 top-0"
          // For tests: the fill drawn now (a canvas's drawing cannot be read headless).
          testID={props.testID ? `${props.testID}-disc.${fill()}` : undefined}
        />
        <If when={!photo()}>{initial()}</If>
      </View>
    );
  }
  return (
    <View
      testID={props.testID}
      accessibilityElementsHidden
      class={`items-center justify-center overflow-hidden rounded-full ${props.class ?? ""}`}
      style={{
        width: dimension(),
        height: dimension(),
        minWidth: dimension(),
        backgroundColor: fill(),
        // A faint inner hairline keeps a pale profile image from melting into the row.
        boxShadow: "inset 0 0 0 1px rgba(24, 24, 50, 0.09)",
      }}
    >
      <If when={!photo()}>{initial()}</If>
      <ImageOf use={image} class="absolute left-0 top-0" style={{ width: dimension(), height: dimension(), objectFit: "cover" }} />
    </View>
  );
}
