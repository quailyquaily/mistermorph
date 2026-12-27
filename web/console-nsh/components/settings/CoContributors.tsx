// Credits' co-contributors: the people whose requests were accepted and built (they did not
// necessarily write the code), as a wall of tiles on a page of its own, with the picked person's
// requests and the commits that built them beside it.
//
// Addresses, under the Credits section's own:
//   /settings/credits/co-contributors        the wall
//   /settings/credits/co-contributors/<id>   the wall with that person open
// An id that names no one opens the wall; a page name that is not this one opens Credits.
//
// Layout, as Contacts' library: on wide windows the wall takes the section's place (a back button
// in its card's head returns to Credits) and the person opens in a panel at the right, which
// comes in from the right (24pt, fading) while the wall makes room, its tiles easing to their new
// places; another person turns the panel's contents over; closing (its button, Escape, the same
// tile again) sends it out as the wall takes the room back. On phones the wall and the person are
// levels of the Settings page that slide (pages/settings/SettingsPage.tsx).
//
// The wall's order is the reader's choice, kept on the device: most requests first (the default),
// by name, or by when a person's first request was accepted, oldest or newest first.
import type { JSX } from "nsh";
import { batch, computed, createMotion, effect, LayoutAnimation, Scroll, signal, Text, untracked, View } from "nsh";
import { apiFetch, endpointState } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { localStore, openExternal } from "../../lib/platform";
import { currentRoute, navigate } from "../../lib/router";
import { isMobile } from "../../lib/shell";
import { CARD_CORNERS, CONTINUOUS } from "../corners";
import { MOTION_EASE, MOTION_EXIT_EASE, MOTION_SLOW, motionMs, SCROLLBAR } from "../motion";
import { SettingsCard } from "../settings-page/parts";
import { createImageUse, ImageOf } from "../shared/usableImage";
import { elev3 } from "../elevation";
import { bindPaneEscape, Button, Icon, POPUP_RADIUS, SelectField } from "../ui";
import { t } from "./DialogShell";

export const CO_CONTRIBUTORS_VIEW = "co-contributors";
export const CO_SORT_STORAGE_KEY = "mistermorph.credits.coContributorSort";

export interface CreditCommit {
  sha: string;
  url: string;
}

export interface CoRequest {
  id: string;
  summary: string;
  scope: string;
  accepted_at: string;
  /** Null while the first commit that built the request is not verified. */
  first_implementation: CreditCommit | null;
  follow_ups: CreditCommit[];
}

export interface CoContributor {
  id: string;
  name: string;
  link: string;
  image: string;
  requests: CoRequest[];
}

export type CoSort = "requests" | "name" | "oldest" | "newest";
const CO_SORTS: CoSort[] = ["requests", "name", "oldest", "newest"];

const text = (value: unknown) => (typeof value === "string" ? value.trim() : "");

function normalizeCommit(value: any): CreditCommit | null {
  const sha = text(value?.sha);
  const url = text(value?.url);
  return sha && url ? { sha, url } : null;
}

/** The API's `co_contributors` as the page uses them. A response without the field (an older server) has none. */
export function normalizeCoContributors(value: unknown): CoContributor[] {
  if (!Array.isArray(value)) return [];
  const people: CoContributor[] = [];
  for (const item of value) {
    const id = text(item?.id);
    const name = text(item?.name);
    if (!id || !name) continue;
    const requests: CoRequest[] = [];
    for (const request of Array.isArray(item?.requests) ? item.requests : []) {
      const summary = text(request?.summary);
      if (!summary) continue;
      requests.push({
        id: text(request?.id) || String(requests.length),
        summary,
        scope: text(request?.scope),
        accepted_at: text(request?.accepted_at),
        first_implementation: normalizeCommit(request?.first_implementation),
        follow_ups: (Array.isArray(request?.follow_ups) ? request.follow_ups : []).map(normalizeCommit).filter(Boolean) as CreditCommit[],
      });
    }
    if (requests.length) people.push({ id, name, link: text(item?.link), image: text(item?.image), requests });
  }
  return people;
}

/** When a person's first request was accepted (YYYY-MM-DD), "" when no request says. */
function firstAccepted(person: CoContributor) {
  let first = "";
  for (const request of person.requests) {
    if (request.accepted_at && (!first || request.accepted_at < first)) first = request.accepted_at;
  }
  return first;
}

const byName = (a: CoContributor, b: CoContributor) => a.name.localeCompare(b.name, undefined, { sensitivity: "base" }) || a.id.localeCompare(b.id);

/** The wall in the order asked for; people who tie are in name order, so the wall is the same on every visit. */
export function sortCoContributors(people: CoContributor[], sort: CoSort): CoContributor[] {
  const list = [...people];
  if (sort === "name") return list.sort(byName);
  if (sort === "requests") return list.sort((a, b) => b.requests.length - a.requests.length || byName(a, b));
  // By date: a person with no date goes last either way.
  const direction = sort === "newest" ? -1 : 1;
  return list.sort((a, b) => {
    const x = firstAccepted(a);
    const y = firstAccepted(b);
    if (x === y) return byName(a, b);
    if (!x) return 1;
    if (!y) return -1;
    return x < y ? -direction : direction;
  });
}

/** A request's commits lead with the newest request first on a person's own page. */
export function sortRequests(requests: CoRequest[]) {
  return [...requests].sort((a, b) => (a.accepted_at === b.accepted_at ? 0 : a.accepted_at < b.accepted_at ? 1 : -1));
}

/** The first seven digits of a commit's SHA, as Git abbreviates it. */
export const shortSHA = (sha: string) => sha.slice(0, 7);

export const requestCountText = (count: number) =>
  count === 1 ? t("settings_credits_requests_one") : t("settings_credits_requests_many", { count: String(count) });

/* ---------- what the server sent, and the address ---------- */

/** The co-contributors the Credits section loaded (SettingsCreditsPanel), for the wall and the person's pane. */
export const coContributors = signal<CoContributor[]>([]);
/** Whether Credits has loaded (an address that names a person waits for it before it is judged). */
export const coContributorsLoaded = signal(false);

let loadingCredits: Promise<void> | null = null;
/**
 * Loads the co-contributors where the Credits section has not (a phone opened on the wall's or a
 * person's address shows no section under it). A failed load leaves the wall empty.
 */
export function ensureCoContributors() {
  if (untracked(coContributorsLoaded) || loadingCredits) return;
  loadingCredits = (apiFetch("/settings/credits") as Promise<any>)
    .then((data) =>
      batch(() => {
        coContributors.set(normalizeCoContributors(data?.co_contributors));
        coContributorsLoaded.set(true);
      }),
    )
    .catch(() => undefined)
    .finally(() => {
      loadingCredits = null;
    });
}

/** Forgets what was loaded (the Settings page going away: another agent's Credits may differ). */
export function resetCoContributors() {
  batch(() => {
    coContributors.set([]);
    coContributorsLoaded.set(false);
  });
}

const param = (name: string) => {
  const value = currentRoute()?.params?.[name] as unknown;
  return String((Array.isArray(value) ? value[0] : value) || "").trim();
};
const onCredits = () => param("section") === "credits";

/** Whether the address is the wall's (with or without a person). */
export const coWallOpen = () => onCredits() && param("view") === CO_CONTRIBUTORS_VIEW;
/** The person the address names, "" for none. */
export const coPersonID = () => (coWallOpen() ? param("item") : "");
export const coPerson = computed(() => {
  const id = coPersonID();
  return id ? coContributors().find((person) => person.id === id) || null : null;
});

function path(view = false, id = "") {
  const tail = view ? `/${CO_CONTRIBUTORS_VIEW}${id ? `/${encodeURIComponent(id)}` : ""}` : "";
  return endpointRoutePath(endpointState.selectedRef, `/settings/credits${tail}`);
}

/** From Credits to the wall. */
export const openCoWall = () => void navigate(path(true));
/** From the wall back to Credits: the wall's entry in the history is replaced, so Back does not return to it. */
export const closeCoWall = () => navigate(path(), { replace: true });
/** Back from the person to the wall, the same way. */
export const closeCoPerson = () => navigate(path(true), { replace: true });

/**
 * A press on a tile: opens that person; another person while one is open takes its place in the
 * history; the open person's own tile closes it (wide windows, where the wall stays in view).
 */
export function pressCoPerson(id: string) {
  const open = untracked(coPersonID);
  if (open === id) {
    if (!untracked(isMobile)) void closeCoPerson();
    return;
  }
  void navigate(path(true, id), { replace: Boolean(open) });
}

/**
 * Where the address leads when it names nothing that exists: a page of Credits that is not the
 * wall, or a person no one is (once Credits has loaded). Returns the address to show instead.
 */
export function coAddressFix(): string {
  if (!onCredits()) return "";
  const view = param("view");
  if (!view) return "";
  if (view !== CO_CONTRIBUTORS_VIEW) return path();
  const id = param("item");
  if (id && coContributorsLoaded() && !coContributors().some((person) => person.id === id)) return path(true);
  return "";
}

/* ---------- motion ---------- */

// Until when a change of the wall's columns is part of the panel's coming or going.
let glideUntil = 0;

/** The wall's tiles ease to their places in the next commit (the panel taking or giving back its room). */
function easeWall() {
  const ms = motionMs(MOTION_SLOW);
  if (ms <= 0) return;
  glideUntil = Date.now() + 600;
  LayoutAnimation.configureNext({
    duration: ms,
    create: { type: "easeInEaseOut", property: "opacity" },
    update: { type: "easeInEaseOut" },
    delete: { type: "easeInEaseOut", property: "opacity" },
  });
}

/* ---------- pieces ---------- */

/** An explicit https profile image, else a GitHub profile link's picture (not a repository's owner), or "" when missing or failed. */
export function contributorProfileImageURL(item: { id?: string; link?: string; image?: string }, broken: Record<string, boolean>) {
  if (broken[String(item?.id)]) return "";
  const explicit = typeof item?.image === "string" ? item.image.trim() : "";
  if (explicit) {
    try {
      const url = new URL(explicit);
      if (url.protocol === "https:") return explicit;
    } catch {
      // Fall through to link derivation when explicit image is malformed.
    }
  }
  const link = typeof item?.link === "string" ? item.link.trim() : "";
  if (!link) return "";
  try {
    const url = new URL(link);
    if (url.hostname !== "github.com" && url.hostname !== "www.github.com") return "";
    const segments = url.pathname.split("/").filter(Boolean);
    if (segments.length !== 1) return "";
    return `https://github.com/${segments[0]}.png?size=160`;
  } catch {
    return "";
  }
}

export function contributorInitials(name: unknown) {
  const parts = String(name || "").trim().split(/\s+/).filter(Boolean);
  if (!parts.length) return "?";
  if (parts.length === 1) return Array.from(parts[0]).slice(0, 2).join("").toUpperCase();
  return parts
    .slice(0, 2)
    .map((part) => Array.from(part)[0] || "")
    .join("")
    .toUpperCase();
}

// Profile images that cannot be shown, by the entry's id (contributors and co-contributors have their own ids) and link.
const brokenProfileImages = signal<Record<string, boolean>>({});
const markBroken = (key: string) => {
  if (!key || untracked(brokenProfileImages)[key]) return;
  brokenProfileImages.update((current) => ({ ...current, [key]: true }));
};

/** A person's round profile image: the picture once it can be shown, else the initials on the muted fill. */
export function CreditProfileImage(props: { id: string; name: string; link: string; image?: string; size?: number; testID?: string }) {
  const size = () => props.size ?? 44;
  const key = () => `${props.id}\u0000${props.image || ""}\u0000${props.link}`;
  const image = createImageUse(() => contributorProfileImageURL({ id: key(), link: props.link, image: props.image }, brokenProfileImages()), {
    onFailed: () => markBroken(untracked(key)),
  });
  return (
    <View
      testID={props.testID}
      class="shrink-0 items-center justify-center overflow-hidden rounded-full bg-muted"
      style={{ width: size(), height: size() }}
    >
      <If when={!image.usable()}>
        <Text class="font-mono text-xs text-(--text-xs) font-semibold tracking-[0.04em] text-subtle">{contributorInitials(props.name)}</Text>
      </If>
      <ImageOf use={image} class="absolute left-0 top-0" accessibilityLabel={props.name} style={{ width: size(), height: size() }} />
      <View class="pointer-events-none absolute left-0 top-0 rounded-full border border-line/72" style={{ width: size(), height: size() }} />
    </View>
  );
}

/** The tiles' grid: three in a row on phones; on wide windows as many 132pt tiles as fit, 10pt apart. */
export function creditGridColumns(width: number, phone: boolean) {
  if (phone) return 3;
  return width > 0 ? Math.max(1, Math.min(12, Math.floor((width + 10) / 142))) : 4;
}

/**
 * A tile of the Credits grids: the profile image over the name, and a line under it when `note` is given.
 * `external` marks a tile that leaves the app (a profile link) with the arrow at its corner.
 */
export function CreditTile(props: {
  id: string;
  name: string;
  link: string;
  image?: string;
  note?: string;
  external?: boolean;
  selected?: boolean;
  label: string;
  onPress: () => void;
  testID?: string;
}) {
  return (
    <View
      role={props.external ? "link" : "button"}
      accessibilityLabel={props.label}
      accessibilityState={props.external ? undefined : { selected: Boolean(props.selected) }}
      onPress={() => props.onPress()}
      testID={props.testID}
      class={`min-h-29 min-w-0 items-center justify-center gap-2 ${CARD_CORNERS} border ${isMobile() ? "px-1.5" : "px-3"} py-3.5 transition-colors duration-160 hover:border-blue/35 hover:bg-hover focus:border-blue/35 focus:bg-hover ${
        props.selected ? "border-blue/45 bg-selection" : "border-line/70 bg-paper/96"
      }`}
    >
      <If when={props.external}>
        <View class="absolute right-2.5 top-2.5">
          <Icon name="PhArrowSquareOut" size={12} color="muted-foreground" />
        </View>
      </If>
      <CreditProfileImage id={props.id} name={props.name} link={props.link} image={props.image} />
      <View class="max-w-full items-center gap-0.5">
        <Text class="max-w-full text-center text-sm text-(--text-sm) font-semibold leading-(--leading-18-9) text-foreground" style={{ numberOfLines: 2 }}>
          {props.name}
        </Text>
        <If when={props.note}>
          <Text class="max-w-full text-center text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground" style={{ numberOfLines: 1 }}>
            {props.note}
          </Text>
        </If>
      </View>
    </View>
  );
}

/** A grid of Credits tiles that counts its columns from its width. `onColumns` hears a change of the count before it shows. */
export function CreditGrid(props: { children?: JSX.Element; onColumns?: () => void; testID?: string }) {
  const width = signal(0);
  const columns = signal(creditGridColumns(0, untracked(isMobile)));
  effect(() => {
    const next = creditGridColumns(width(), isMobile());
    untracked(() => {
      if (next === columns()) return;
      props.onColumns?.();
      columns.set(next);
    });
  });
  return (
    <View
      class={`grid ${isMobile() ? "gap-2" : "gap-2.5"} grid-cols-${columns()}`}
      onLayout={(event) => width.set(event.bounds.size.width)}
      testID={props.testID}
    >
      {props.children}
    </View>
  );
}

/* ---------- Credits' row, the wall, the person ---------- */

/** Credits' way to the wall: one row, all of it a button. Nothing while there is no one. */
export function CoContributorsRow() {
  return (
    <If when={coContributors().length}>
      <View
        role="button"
        accessibilityLabel={t("settings_credits_co_title")}
        onPress={openCoWall}
        testID="settings-credits-co-open"
        class={`h-12 flex-row items-center gap-3 ${CARD_CORNERS} border border-line-soft bg-card ${isMobile() ? "px-3" : "px-4"} transition-colors duration-160 hover:border-blue/35 hover:bg-hover focus:border-blue/35 focus:bg-hover`}
      >
        <Text class="min-w-0 flex-1 text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{t("settings_credits_co_title")}</Text>
        <Icon name="PhCaretRight" size={16} color="muted-foreground" />
      </View>
    </If>
  );
}

function storedSort(): CoSort {
  const value = localStore.getItem(CO_SORT_STORAGE_KEY) as CoSort;
  return CO_SORTS.includes(value) ? value : "requests";
}

/** The wall: every co-contributor as a tile, in the order chosen. */
export function CoContributorWall() {
  const sort = signal<CoSort>(storedSort());
  const setSort = (value: string) => {
    if (!CO_SORTS.includes(value as CoSort)) return;
    sort.set(value as CoSort);
    localStore.setItem(CO_SORT_STORAGE_KEY, value);
  };
  const people = computed(() => sortCoContributors(coContributors(), sort()));
  const sortField = (size: "md" | "xs") => (
    <SelectField
      size={size}
      class={size === "xs" ? "w-44" : ""}
      value={sort()}
      onChange={setSort}
      items={CO_SORTS.map((value) => ({ value, label: t(`settings_credits_co_sort_${value}`) }))}
      testID="settings-credits-co-sort"
    />
  );
  // The wide wall's card names the page and leads back to Credits; a phone's bar does both.
  return (
    <SettingsCard
      title={isMobile() ? undefined : t("settings_credits_co_title")}
      lead={
        isMobile() ? undefined : (
          <Button variant="plain" size="xs" iconOnly icon="PhArrowLeft" title={t("settings_credits_title")} onPress={() => void closeCoWall()} testID="settings-credits-co-back" />
        )
      }
      actions={isMobile() ? undefined : sortField("xs")}
      testID="settings-credits-co-wall"
    >
      <If when={isMobile()}>{sortField("md")}</If>
      <CreditGrid
        testID="settings-credits-co-grid"
        onColumns={() => {
          // The second step of the panel's coming or going: the tiles change rows.
          if (Date.now() < glideUntil) easeWall();
        }}
      >
        <Each of={people()} key={(person) => person.id}>
          {(person) => (
            <CreditTile
              id={`co:${person().id}`}
              name={person().name}
              link={person().link}
              image={person().image}
              note={requestCountText(person().requests.length)}
              selected={!isMobile() && coPersonID() === person().id}
              label={person().name}
              onPress={() => pressCoPerson(person().id)}
              testID={`co-contributor-${person().id}`}
            />
          )}
        </Each>
      </CreditGrid>
    </SettingsCard>
  );
}

function CommitLink(props: { commit: CreditCommit }) {
  return (
    <Text
      role="link"
      accessibilityLabel={`${t("settings_credits_open_commit")}: ${shortSHA(props.commit.sha)}`}
      onPress={() => openExternal(props.commit.url)}
      class="shrink-0 font-mono text-xs text-(--text-xs) leading-(--leading-19) text-blue hover:underline"
    >
      {shortSHA(props.commit.sha)}
    </Text>
  );
}

/** Whether a person's id says more than their name: not the same words, case aside (the shipped
 *  credits give everyone their name as id), so the page never prints the name twice. */
export function idDiffers(person: Pick<CoContributor, "id" | "name">) {
  const id = person.id.trim();
  return id !== "" && id.toLowerCase() !== person.name.trim().toLowerCase();
}

/** A person: who they are, and each request with the commit that first built it (none while that is not verified). */
export function CoContributorBody(props: { person: CoContributor; onClose?: () => void }) {
  const pad = () => (isMobile() ? "px-3" : "px-4");
  return (
    <View testID="co-contributor-detail">
      <View class={`flex-row items-center gap-3.5 ${pad()} py-4`}>
        <CreditProfileImage id={`co:${props.person.id}`} name={props.person.name} link={props.person.link} image={props.person.image} />
        <View class="min-w-0 flex-1 gap-1">
          {/* A phone's bar carries the name. */}
          <If when={!isMobile()}>
            <Text role="header" class="text-sm text-(--text-sm) font-semibold leading-(--leading-18-9) text-foreground">{props.person.name}</Text>
          </If>
          {/* Their id, quiet and mono, when it says more than the name (on a phone, under the bar's name). */}
          <If when={idDiffers(props.person)}>
            <Text
              class="font-mono text-xs text-(--text-xs) leading-(--leading-16-2) text-muted-foreground"
              style={{ numberOfLines: 1 }}
              testID="co-contributor-person-id"
            >
              {props.person.id}
            </Text>
          </If>
        </View>
        <View class="flex-row items-center gap-1">
          <If when={props.person.link}>
            <Button variant="plain" size="xs" iconOnly icon="PhArrowSquareOut" title={t("settings_credits_open_profile")} onPress={() => openExternal(props.person.link)} testID="co-contributor-link" />
          </If>
          <If when={props.onClose}>
            <Button variant="plain" size="xs" iconOnly icon="PhX" title={t("action_close")} onPress={() => props.onClose?.()} testID="co-contributor-close" />
          </If>
        </View>
      </View>
      <Each of={sortRequests(props.person.requests)} key={(request) => request.id}>
        {(request) => (
          <View class={`flex-row items-start gap-3 border-t border-line-soft ${pad()} py-3`} testID={`co-request-${request().id}`}>
            <Text class="min-w-0 flex-1 text-(--text-13) font-normal leading-(--leading-19) text-foreground">{request().summary}</Text>
            <If when={request().first_implementation}>{(first) => <CommitLink commit={first()} />}</If>
          </View>
        )}
      </Each>
    </View>
  );
}

const PANEL_WIDTH = 372;
const PANEL_INSET = 12;

/**
 * The person's panel at the right of the wall (wide windows): floating paper with the popups'
 * corners, as Contacts' panel. Put it last in the row that holds the section; while it goes out it
 * leaves the row and fades over the wall, which has its room back already.
 */
export function CoContributorPanel() {
  // What the panel shows, kept while it goes out; whether it is going out.
  const shown = signal<CoContributor | null>(null);
  const leaving = signal(false);
  const motion = createMotion();
  effect(() => {
    const person = isMobile() ? null : coPerson();
    untracked(() => {
      const before = shown();
      if (person) {
        const opening = !before || leaving();
        batch(() => {
          leaving.set(false);
          shown.set(person);
        });
        if (!opening) return;
        // The wall makes room as the panel comes in.
        easeWall();
        const ms = motionMs(280);
        if (ms <= 0) return;
        motion.opacity.set(0);
        motion.translateX.set(24);
        void motion.play(
          { keyframes: { opacity: [{ value: 0, easing: MOTION_EASE }, 1], translateX: [{ value: 24, easing: MOTION_EASE }, 0] } },
          { duration: ms },
        );
      } else if (before && !leaving()) {
        const ms = motionMs(200);
        if (ms <= 0 || isMobile()) {
          shown.set(null);
          return;
        }
        easeWall();
        leaving.set(true);
        void motion
          .play(
            { keyframes: { opacity: [{ value: 1, easing: MOTION_EXIT_EASE }, 0], translateX: [{ value: 0, easing: MOTION_EXIT_EASE }, 20] } },
            { duration: ms },
          )
          .then(() => {
            if (!untracked(leaving)) return;
            batch(() => {
              leaving.set(false);
              shown.set(null);
            });
          });
      }
    });
  });

  // Another person while the panel is open: its contents turn over (a quick fade, a 4pt rise).
  const bodyMotion = createMotion();
  let bodyID = "";
  effect(() => {
    const id = shown()?.id || "";
    untracked(() => {
      const before = bodyID;
      bodyID = id;
      if (!before || !id || before === id || leaving()) return;
      const ms = motionMs(220);
      if (ms <= 0) return;
      bodyMotion.opacity.set(0.35);
      bodyMotion.translateY.set(4);
      void bodyMotion.play(
        { keyframes: { opacity: [{ value: 0.35, easing: MOTION_EASE }, 1], translateY: [{ value: 4, easing: MOTION_EASE }, 0] } },
        { duration: ms },
      );
    });
  });

  bindPaneEscape(
    () => void closeCoPerson(),
    () => !isMobile() && Boolean(coPerson()),
  );

  return (
    <If when={isMobile() ? null : shown()}>
      {(person) => (
        <View
          class={leaving() ? "absolute bottom-0 right-0 top-0" : ""}
          accessibilityLabel={person().name}
          style={{ width: PANEL_WIDTH + PANEL_INSET, paddingTop: PANEL_INSET, paddingBottom: PANEL_INSET, paddingRight: PANEL_INSET, ...motion.style }}
          testID="co-contributor-panel"
        >
          <View class={`flex-1 overflow-hidden ${CONTINUOUS} border border-line-faint bg-dialog`} style={{ borderRadius: POPUP_RADIUS, boxShadow: elev3() }}>
            <Scroll class="flex-1" scrollbar={SCROLLBAR} contentClass="grow">
              <View class="grow" style={bodyMotion.style}>
                <CoContributorBody person={person()} onClose={() => void closeCoPerson()} />
              </View>
            </Scroll>
          </View>
        </View>
      )}
    </If>
  );
}
