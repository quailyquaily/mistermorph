// A line across the top of the window while what the person sends (a sudo password on an approval
// card, the Console password) crosses the network unencrypted (the Vue console's
// AppInsecureBanner). It says which hop: the page itself, or the Console's hop to the selected
// endpoint or the endpoint its chat submits to. The runtime does not check, so this is the only
// warning: closing it lasts until the page reloads, and it comes back when a different hop turns
// unencrypted. It shows the short message, with the full one (naming the SSH tunnel and VPN
// exceptions) as its tooltip. Its line, its cross and its motion are the incognito bar's (TopBar.tsx). A bar filled with a light
// orange (`warn-soft`), as the incognito bar is filled with the ink, with the frame's top corners rounded into it.
import { computed, signal, Text, View } from "nsh";
import { Tooltip } from "nsh/base";
import { endpointState, runtimeEndpointByRef, translate } from "../../lib/core/context.js";
import { isDesktopRuntime } from "../../lib/core/desktop-runtime.js";
import { insecureHops } from "../../lib/core/endpoints.js";
import { onRemoteServer, origin, secureContext } from "../../lib/platform";
import { TopBar, easeTopBar } from "./TopBar";
import { INCOGNITO_CORNER, incognitoBarShown } from "./IncognitoBar";

const t = translate as (key: string, vars?: Record<string, unknown>) => string;

// What the person closed, by which hops were unencrypted, for as long as the app runs: kept outside
// the component, so it stays closed when the frame swaps (login page to workspace).
const dismissedKey = signal("");

/** The bar's height on one line of text. */
const BAR_HEIGHT = 33;

/**
 * Whether the page is a secure context, as a browser decides it: HTTPS, or plain HTTP to this
 * machine (localhost, 127.0.0.0/8, ::1), which an SSH tunnel is. The host does not report
 * `window.isSecureContext`, so it is worked out from the page's origin.
 */
export function pageIsSecureContext(pageOrigin: string) {
  let parsed: URL;
  try {
    parsed = new URL(String(pageOrigin || "").trim());
  } catch {
    return true;
  }
  if (parsed.protocol !== "http:") return true;
  const host = parsed.hostname.toLowerCase().replace(/^\[|\]$/g, "");
  return host === "localhost" || host.endsWith(".localhost") || host === "::1" || /^127(\.\d{1,3}){3}$/.test(host);
}

/** Which hops are unencrypted now. */
function insecureNow() {
  const selected = runtimeEndpointByRef(endpointState.selectedRef);
  const submit = runtimeEndpointByRef(String(selected?.submit_endpoint_ref || ""));
  return (insecureHops as (options: Record<string, unknown>) => { page: boolean; endpoint: string })({
    desktop: isDesktopRuntime() && !onRemoteServer(),
    secureContext: secureContext() ?? pageIsSecureContext(origin()),
    endpointURLs: [selected?.url, submit?.url],
  });
}
function kindOf({ page, endpoint }: { page: boolean; endpoint: string }) {
  if (page && endpoint) return "both";
  if (page) return "page";
  return endpoint ? "endpoint" : "";
}
const keyOf = (hops: { page: boolean; endpoint: string }) => (kindOf(hops) ? `${kindOf(hops)}|${hops.endpoint}` : "");

/** Whether the bar shows: the frame under it rounds its top corners into it (components/Shell.tsx). */
export function insecureBannerShown() {
  const key = keyOf(insecureNow());
  return key !== "" && key !== dismissedKey();
}

/** The bar's fill, which also shows behind the frame's rounded corners. */
export const INSECURE_BAR_FILL = "bg-warn-soft";

export function InsecureBanner() {
  const hops = computed(insecureNow);
  const kind = () => kindOf(hops());
  const key = () => keyOf(hops());
  const visible = () => key() !== "" && key() !== dismissedKey();
  const text = () => t(`connection_insecure_${kind()}`, { host: hops().endpoint });
  const shortText = () => t(`connection_insecure_${kind()}_short`, { host: hops().endpoint });

  return (
    // Under the incognito bar this bar takes the frame's place: its own top corners are rounded
    // into that bar's ink, which shows behind them, so that bar keeps its arcs.
    <View class={incognitoBarShown() ? "bg-foreground" : ""} testID={`insecure-banner-ground${incognitoBarShown() ? ".ink" : ""}`}>
      <TopBar
        shown={visible()}
        height={BAR_HEIGHT}
        fill={INSECURE_BAR_FILL}
        inkClass="text-warn-soft-foreground"
        ink="warn-soft-foreground"
        pressClass="hover:bg-warn-soft-foreground/15 active:bg-warn-soft-foreground/25"
        icon="PhShieldWarning"
        text={shortText()}
        textLabel={text()}
        tooltip={
          <Tooltip class="max-w-96 bg-foreground px-2 py-1">
            <Text class="text-xs text-(--text-xs) text-paper">{text()}</Text>
          </Tooltip>
        }
        role="alert"
        closeLabel={t("action_close")}
        onClose={() => {
          easeTopBar();
          dismissedKey.set(key());
        }}
        rowClass={incognitoBarShown() ? INCOGNITO_CORNER : ""}
        testID="insecure-banner"
        closeTestID="insecure-banner-close"
      />
    </View>
  );
}
