// The browser tab's icon (web only): the selected agent's profile image, as the agent switcher shows it
// (the persona's profile image, else the endpoint's), or the app icon when it has none. The page draws it
// (host.js, morph.favicon) and keeps the app icon while a profile image loads or when one fails; this
// part says which image and when. Mounted once by the frame (Shell), on every page but the
// shellless ones (login, troubleshooting), which show the app icon.
import { cleanup, computed, effect, untracked } from "nsh";
import { setFavicon } from "../../lib/platform";
import { selectedEndpointItem } from "../../lib/shell";
import { selectedPersonaEndpointRef, usePersonaSummary } from "./personaSummary";

/**
 * The image the tab shows, "" for the app icon: the persona's profile image while the store holds the
 * selected endpoint's (not the one switched away from), else the endpoint's own `profile_image_url`.
 */
export function agentFaviconURL(input: {
  personaURL: string;
  personaEndpointRef: string;
  selectedRef: string;
  endpointProfileImageURL: string;
}): string {
  const persona = String(input.personaURL || "").trim();
  if (persona && input.personaEndpointRef === input.selectedRef) return persona;
  return String(input.endpointProfileImageURL || "").trim();
}

/** The selected endpoint's own profile image URL, "" when it has none (the switcher then shows the logo). */
function endpointProfileImageURL() {
  const image = selectedEndpointItem()?.image;
  // The logo stands in as an asset, not a URL.
  return typeof image === "string" ? image : "";
}

export function AgentFavicon() {
  const { personaProfileImageURL, personaEndpointRef } = usePersonaSummary();
  const url = computed(() =>
    agentFaviconURL({
      personaURL: personaProfileImageURL(),
      personaEndpointRef: personaEndpointRef(),
      selectedRef: selectedPersonaEndpointRef(),
      endpointProfileImageURL: endpointProfileImageURL(),
    }),
  );
  let sent: string | null = null;
  effect(() => {
    const next = url();
    if (next === sent) return;
    sent = next;
    untracked(() => setFavicon(next));
  });
  cleanup(() => setFavicon(""));
  return null;
}
