// A test entry for tests/contact-avatar.test.tsx and tests/web/contact-avatar.test.tsx: the shared
// contact avatar without a photo at the sizes the console shows it in, plain and notched, on the
// surfaces it sits on, and two avatars (plain and notched) whose contact changes in place, as a
// recycled row's does. Every theme has a button; downloads answer in the app (no network).
import { mount, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import { ContactAvatar } from "../../components/shared/ContactAvatar";
import { themeState } from "../../lib/stores/index.js";
import { THEMES } from "../../lib/core/themes.js";
import { KindAvatar } from "../../pages/contacts/ContactCard";

const RED = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAwAAAAICAIAAABChommAAAAFUlEQVR4nGM8oaHBQAgwEVQx7BUBAEynASjuhSTPAAAAAElFTkSuQmCC";

/** The downloads of `/held` avatars, answered when the test says. */
const held: (() => void)[] = [];
(globalThis as any).fetch = async (url: string) => {
  const uri = new URL(String(url), "http://console.test").searchParams.get("uri") || "";
  if (uri.startsWith("/fails")) return { ok: false, status: 404, text: async () => "gone", headers: new Headers() };
  if (uri.startsWith("/held")) await new Promise<void>((resolve) => held.push(resolve));
  return { ok: true, status: 200, blob: async () => new Blob([Uint8Array.from(atob(RED.split(",")[1]), (c) => c.charCodeAt(0))], { type: "image/png" }) };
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
  broken: { name: "Broken", image: "data:image/png;base64,AAAA" },
};
const subject = signal<Subject>(SUBJECTS.ada);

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
    <View class="flex-row gap-2">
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
    </View>
    <View testID="ground" class="flex-row gap-3 bg-background">
      <ContactAvatar
        testID="row"
        item={{ avatar_url: subject().path }}
        imageURL={subject().image}
        name={subject().name}
        endpointRef="ep"
        size="detail"
      />
      <ContactAvatar
        testID="row-notched"
        item={{ avatar_url: subject().path }}
        imageURL={subject().image}
        name={subject().name}
        endpointRef="ep"
        size="detail"
        notch={notchOf("detail")}
      />
      <KindAvatar item={{ contact_id: "a", nickname: "Grace", kind: "human" } as any} size={64} />
      <KindAvatar item={{ contact_id: "b", nickname: "Helper", kind: "agent" } as any} size={44} />
    </View>
    <Each of={SURFACES} key={(surface) => surface}>
      {(surface) => (
        <View class={`flex-row flex-wrap items-center gap-2 p-2 ${surface()}`}>
          <Each of={SIZES} key={(item) => item.id}>
            {(item) => (
              <Each of={NAMES} key={(entry) => entry.id}>
                {(entry) => (
                  <View class="flex-row gap-2">
                    <ContactAvatar
                      testID={surface() === "bg-background" ? `plain-${item().id}-${entry().id}` : undefined}
                      item={null}
                      name={entry().name}
                      endpointRef=""
                      size={item().size}
                    />
                    <ContactAvatar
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
