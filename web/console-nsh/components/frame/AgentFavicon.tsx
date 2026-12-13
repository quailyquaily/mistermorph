// The browser tab's icon and title (web only): the selected agent's profile image, as the agent switcher
// shows it (the persona's profile image, else the endpoint's), or the app icon when it has none, and the
// agent's name (the persona's, else the endpoint's `agent_name`), or the app's own title when it has none.
// The page draws the icon (host.js, morph.favicon) and keeps the app icon while a profile image loads or
// when one fails; this part says which image and when. Mounted once by the frame (Shell), on every page
// but the shellless ones (login, troubleshooting), which show the app icon and the app's title. The
// standalone pages (overview, setup) show the app's title too.
import { cleanup, computed, effect, untracked } from "nsh";
import { runtimeEndpointByRef } from "../../lib/core/context.js";
import { APP_TITLE, setDocumentTitle, setFavicon } from "../../lib/platform";
import { inStandalone, selectedEndpointItem } from "../../lib/shell";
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

/**
 * The agent's name the tab shows, "" for the app's own title: the persona's name while the store holds
 * the selected endpoint's (not the one switched away from), else the endpoint's own `agent_name`.
 */
export function agentTabName(input: {
  personaName: string;
  personaEndpointRef: string;
  selectedRef: string;
  endpointAgentName: string;
}): string {
  const persona = String(input.personaName || "").trim();
  if (persona && input.personaEndpointRef === input.selectedRef) return persona;
  return String(input.endpointAgentName || "").trim();
}

/** The selected endpoint's own profile image URL, "" when it has none (the switcher then shows the logo). */
function endpointProfileImageURL() {
  const image = selectedEndpointItem()?.image;
  // The logo stands in as an asset, not a URL.
  return typeof image === "string" ? image : "";
}

export function AgentFavicon() {
  const { personaName, personaProfileImageURL, personaEndpointRef } = usePersonaSummary();
  const url = computed(() =>
    agentFaviconURL({
      personaURL: personaProfileImageURL(),
      personaEndpointRef: personaEndpointRef(),
      selectedRef: selectedPersonaEndpointRef(),
      endpointProfileImageURL: endpointProfileImageURL(),
    }),
  );
  const name = computed(() =>
    inStandalone()
      ? ""
      : agentTabName({
          personaName: personaName(),
          personaEndpointRef: personaEndpointRef(),
          selectedRef: selectedPersonaEndpointRef(),
          endpointAgentName: runtimeEndpointByRef(selectedPersonaEndpointRef())?.agent_name ?? "",
        }),
  );
  let sentURL: string | null = null;
  // The page opens with the app's own title: nothing to send until there is a name.
  let sentName = "";
  const showName = (next: string) => {
    if (next === sentName) return;
    sentName = next;
    // Never an empty title: the app's own comes back when the name goes.
    setDocumentTitle(next || APP_TITLE);
  };
  effect(() => {
    const nextURL = url();
    const nextName = name();
    untracked(() => {
      if (nextURL !== sentURL) {
        sentURL = nextURL;
        setFavicon(nextURL);
      }
      showName(nextName);
    });
  });
  cleanup(() => {
    setFavicon("");
    showName("");
  });
  return null;
}
