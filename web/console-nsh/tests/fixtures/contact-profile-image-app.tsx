// A test entry for tests/contact-profile-image.test.tsx and tests/web/contact-profile-image.test.tsx: the shared
// contact profile image without a photo at the sizes the console shows it in, plain and notched, on the
// surfaces it sits on, and two profile images (plain and notched) whose contact changes in place, as a
// recycled row's does. Every theme has a button; downloads answer in the app (no network).
import { mount, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import { ContactProfileImage } from "../../components/shared/ContactProfileImage";
import { IMAGES } from "./profile-images";
import { themeState } from "../../lib/stores/index.js";
import { THEMES } from "../../lib/core/themes.js";
import { KindProfileImage } from "../../pages/contacts/ContactCard";

const RED = IMAGES.photo;
const bytesOf = (url: string) => Uint8Array.from(atob(url.split(",")[1]), (c) => c.charCodeAt(0));

/** The downloads of `/held` profile images, answered when the test says. */
const held: (() => void)[] = [];
/** The downloads asked for, each as its endpoint, its profile image and how it may use the browser's cache. */
const requests = signal<string[]>([]);
/** The object URLs made of downloads (a canvas of a native app draws none). */
const objectURLs = signal(0);
const createObjectURL = URL.createObjectURL;
URL.createObjectURL = (blob: Blob) => {
  objectURLs.update((count) => count + 1);
  return createObjectURL.call(URL, blob);
};
/** What `/mended` answers from now on is whole. */
let mended = false;
(globalThis as any).fetch = async (url: string, init?: { cache?: string }) => {
  const query = new URL(String(url), "http://console.test").searchParams;
  const uri = query.get("uri") || "";
  requests.update((list) => [...list, `${query.get("endpoint")} ${uri} ${init?.cache}`]);
  const bytes = uri.startsWith("/empty") ? new Uint8Array(0) : bytesOf(uri.startsWith("/damaged") || (uri.startsWith("/mended") && !mended) ? IMAGES.damaged : RED);
  if (uri.startsWith("/fails")) return { ok: false, status: 404, text: async () => "gone", headers: new Headers() };
  if (uri.startsWith("/held")) await new Promise<void>((resolve) => held.push(resolve));
  return { ok: true, status: 200, blob: async () => new Blob([bytes], { type: "image/png" }) };
};

interface Subject {
  name: string;
  path?: string;
  image?: string;
}
const SUBJECTS: Record<string, Subject> = {
  ada: { name: "Ada" },
  blank: { name: "  " },
  held: { name: "Held", path: "/held" },
  fails: { name: "Fails", path: "/fails" },
  photo: { name: "Photo", image: RED },
  broken: { name: "Broken", image: IMAGES.broken },
  damaged: { name: "Damaged", image: IMAGES.damaged },
  clear: { name: "Clear", image: IMAGES.clear },
  partial: { name: "Partial", image: IMAGES.partial },
  stored: { name: "Stored", path: "/stored" },
  empty: { name: "Empty", path: "/empty" },
  "damaged-download": { name: "Download", path: "/damaged" },
  mended: { name: "Mended", path: "/mended" },
};
const subject = signal<Subject>(SUBJECTS.ada);
const endpoint = signal("ep");

/** The sizes: the list, the compact card, the card, the panel. */
const SIZES: { id: string; size: "list" | "detail" | number }[] = [
  { id: "list", size: "list" },
  { id: "compact", size: 44 },
  { id: "detail", size: "detail" },
  { id: "panel", size: 88 },
];
const NAMES: { id: string; name: string | undefined }[] = [
  { id: "ada", name: "ada lovelace" },
  { id: "cjk", name: "林黛玉" },
  { id: "blank", name: "   " },
  { id: "none", name: undefined },
];
const SURFACES = ["bg-background", "bg-card", "bg-popover", "bg-selection"];
const notchOf = (size: "list" | "detail" | number) => {
  const d = size === "list" ? 40 : size === "detail" ? 64 : size;
  return { x: d - (6 * d) / 64, y: d - (6 * d) / 64, r: (9 * d) / 64 };
};

mount(() => (
  <View class="flex-1 gap-2 bg-background p-3">
    <View class="flex-row flex-wrap gap-2">
      <Each of={THEMES} key={(theme) => theme.id}>
        {(theme) => (
          <Button testID={`theme-${theme().id}`} onPress={() => themeState.setTheme(theme().id)}>
            <Text class="text-foreground">{theme().name}</Text>
          </Button>
        )}
      </Each>
      <Each of={Object.keys(SUBJECTS)} key={(id) => id}>
        {(id) => (
          <Button testID={`subject-${id()}`} onPress={() => subject.set(SUBJECTS[id()])}>
            <Text class="text-foreground">{id()}</Text>
          </Button>
        )}
      </Each>
      <Button testID="release" onPress={() => held.splice(0).forEach((resolve) => resolve())}>
        <Text class="text-foreground">release</Text>
      </Button>
      <Button testID="mend" onPress={() => (mended = true)}>
        <Text class="text-foreground">mend</Text>
      </Button>
      <Button testID="other-endpoint" onPress={() => endpoint.update((ref) => (ref === "ep" ? "ep2" : "ep"))}>
        <Text class="text-foreground">endpoint</Text>
      </Button>
    </View>
    <Text class="text-xs text-foreground">{`requests: ${requests().join(", ")}`}</Text>
    <Text class="text-xs text-foreground">{`object URLs: ${objectURLs()}`}</Text>
    <View testID="ground" class="flex-row gap-3 bg-background">
      <ContactProfileImage
        testID="row"
        item={{ profile_image_url: subject().path }}
        imageURL={subject().image}
        name={subject().name}
        endpointRef={endpoint()}
        size="detail"
      />
      <ContactProfileImage
        testID="row-notched"
        item={{ profile_image_url: subject().path }}
        imageURL={subject().image}
        name={subject().name}
        endpointRef={endpoint()}
        size="detail"
        notch={notchOf("detail")}
      />
      <KindProfileImage item={{ contact_id: "a", nickname: "Grace", kind: "human" } as any} size={64} />
      <KindProfileImage item={{ contact_id: "b", nickname: "Helper", kind: "agent" } as any} size={44} />
    </View>
    <Each of={SURFACES} key={(surface) => surface}>
      {(surface) => (
        <View class={`flex-row flex-wrap items-center gap-2 p-2 ${surface()}`}>
          <Each of={SIZES} key={(item) => item.id}>
            {(item) => (
              <Each of={NAMES} key={(entry) => entry.id}>
                {(entry) => (
                  <View class="flex-row gap-2">
                    <ContactProfileImage
                      testID={surface() === "bg-background" ? `plain-${item().id}-${entry().id}` : undefined}
                      item={null}
                      name={entry().name}
                      endpointRef=""
                      size={item().size}
                    />
                    <ContactProfileImage
                      testID={surface() === "bg-background" ? `notched-${item().id}-${entry().id}` : undefined}
                      item={null}
                      name={entry().name}
                      endpointRef=""
                      size={item().size}
                      notch={notchOf(item().size)}
                    />
                  </View>
                )}
              </Each>
            )}
          </Each>
        </View>
      )}
    </Each>
  </View>
));
