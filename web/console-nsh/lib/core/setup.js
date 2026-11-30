import { localStore, sessionStore } from "../platform";
import { consoleUserNameMissing, consoleUserNameSupported } from "./console-user";
import { endpointApiFetch, runtimeApiFetchForEndpoint } from "./context";
import { endpointRoutePath } from "./endpoint-routes";
import { CONSOLE_LOCAL_ENDPOINT_REF, visibleEndpoints } from "./endpoints";
import { loadPersonaRecord } from "./persona-profile";
import { invalidateResource, loadResource, resourceKey } from "./resources";
import { SETUP_REQUIRED_MARKDOWN_FILES } from "./setup-contract";

const SETUP_DEFERRED_STATE_FILES = new Set(["HEARTBEAT.md", "cron.yaml"]);
const SETUP_STAGE_SESSION_PREFIX = "mistermorph_console_setup_stage_v1:";
const SETUP_REPAIR_STAGE_BY_KEY = {
  config: "llm",
  identity: "persona",
  soul: "soul",
};
let setupStageSessionPrimed = false;

function normalizeEndpointItem(item) {
  return {
    endpoint_ref: typeof item?.endpoint_ref === "string" ? item.endpoint_ref.trim() : "",
    name: typeof item?.name === "string" ? item.name : "",
    url: typeof item?.url === "string" ? item.url : "",
    mode: typeof item?.mode === "string" ? item.mode : "",
    connected: item?.connected === true,
    can_submit: item?.can_submit === true,
    agent_name: typeof item?.agent_name === "string" ? item.agent_name : "",
    submit_endpoint_ref:
      typeof item?.submit_endpoint_ref === "string" ? item.submit_endpoint_ref.trim() : "",
  };
}

function buildConsoleSetupState(items) {
  const endpoints = visibleEndpoints(items).map(normalizeEndpointItem);
  const connectedEndpoints = endpoints.filter((item) => item.connected === true);
  const chatReadyEndpoints = endpoints.filter((item) => item.connected === true && item.can_submit === true);
  const consoleLocalEndpoint =
    endpoints.find((item) => item.endpoint_ref === CONSOLE_LOCAL_ENDPOINT_REF) || null;
  const requiresSetup =
    chatReadyEndpoints.length === 0 &&
    consoleLocalEndpoint?.connected === true &&
    consoleLocalEndpoint?.can_submit !== true;

  return {
    endpoints,
    connectedEndpoints,
    chatReadyEndpoints,
    consoleLocalEndpoint,
    requiresSetup,
    primaryChatReadyEndpoint: chatReadyEndpoints[0] || null,
  };
}

function consoleSetupTargetEndpointRef(state) {
  const local = state?.consoleLocalEndpoint;
  if (local?.connected === true && local?.can_submit === true && local?.endpoint_ref) {
    return local.endpoint_ref;
  }
  return state?.primaryChatReadyEndpoint?.endpoint_ref || "";
}

function setupStagePath(stage, endpointRef = CONSOLE_LOCAL_ENDPOINT_REF) {
  if (stage === "repair") {
	return endpointRoutePath(endpointRef, "/troubleshooting");
  }
  if (stage === "user") {
    return endpointRoutePath(endpointRef, "/setup/user");
  }
  if (stage === "appearance") {
    return endpointRoutePath(endpointRef, "/setup/appearance");
  }
  if (stage === "persona") {
    return endpointRoutePath(endpointRef, "/setup/persona");
  }
  if (stage === "soul") {
    return endpointRoutePath(endpointRef, "/setup/soul");
  }
  if (stage === "done") {
    return endpointRoutePath(endpointRef, "/setup/done");
  }
  return endpointRoutePath(endpointRef, "/setup/llm");
}

// Setup opened again from Settings, on an agent that is set up already: the address says so and names
// where it was opened from (`?reentry=device`: General, of this device's settings), so a reload stays
// in it. It is a walk through every step, set up or not; an address without it is the ordinary Setup.
// `?reentry=settings` is the mark of the earlier entry, in Models: its links still work, and go back there.
const SETUP_REENTRY_QUERY = "reentry";
const SETUP_REENTRY_DEVICE = "device";
// The places Setup goes back to. Nothing else in the address is: never a path from it.
const SETUP_REENTRY_RETURNS = new Map([
  [SETUP_REENTRY_DEVICE, "/settings/general"],
  ["settings", "/settings/agent"],
]);

function isRepairRoute(routeLike) {
  const repair = routeLike?.query?.repair;
  return typeof repair === "string" && repair.trim() !== "";
}

// Where Setup was opened again from: "device", "settings" (an earlier link), or "" for the ordinary Setup.
function setupReentryOrigin(routeLike) {
  const mark = routeLike?.query?.[SETUP_REENTRY_QUERY];
  const origin = typeof mark === "string" ? mark.trim() : "";
  return !isRepairRoute(routeLike) && SETUP_REENTRY_RETURNS.has(origin) ? origin : "";
}

function isSetupReentryRoute(routeLike) {
  return setupReentryOrigin(routeLike) !== "";
}

// The first step setup shows when it is opened again: the name page where the server keeps a name
// for the Console's user (lib/core/console-user.js), else the appearance.
function setupReentryFirstStage() {
  return consoleUserNameSupported() ? "user" : "appearance";
}

// Where General opens setup again for `endpointRef`: its first step, editable, with the marker.
function setupReentryPath(endpointRef) {
  const ref = typeof endpointRef === "string" ? endpointRef.trim() : "";
  if (!ref) {
    return "";
  }
  return `${setupStagePath(setupReentryFirstStage(), ref)}?${SETUP_REENTRY_QUERY}=${SETUP_REENTRY_DEVICE}`;
}

// Where setup opened from Settings goes back to: the same agent's settings, at the section with the entry.
function setupReentryReturnPath(endpointRef, origin = SETUP_REENTRY_DEVICE) {
  const ref = typeof endpointRef === "string" ? endpointRef.trim() : "";
  const page = SETUP_REENTRY_RETURNS.get(origin);
  return ref && page ? endpointRoutePath(ref, page) : "";
}

// One step opened from the last page's list (`?edit=overview`): saving goes back to that page, and
// nothing comes before or after it. A repair of a step is not such an edit.
const SETUP_EDIT_QUERY = "edit";
const SETUP_EDIT_OVERVIEW = "overview";

function isSetupOverviewEditRoute(routeLike) {
  const stage = routeLike?.meta?.setupStage;
  return (
    !isRepairRoute(routeLike) && Boolean(stage) && stage !== "done" && routeLike?.query?.[SETUP_EDIT_QUERY] === SETUP_EDIT_OVERVIEW
  );
}

// The address's query for a step edited from the last page, and for going on without that mark.
function setupEditQuery(query) {
  return { ...query, [SETUP_EDIT_QUERY]: SETUP_EDIT_OVERVIEW };
}

function withoutSetupEdit(query) {
  const { [SETUP_EDIT_QUERY]: _edit, ...rest } = query || {};
  return rest;
}

// Setup's entry, /setup, opened by a person starts at the first page (pages/setup/setup-state.ts).
// A flow that only comes back to Setup, as a finished repair does, marks its link: it goes on at
// the first unfinished step, or the last page when nothing is left.
const SETUP_RESUME_QUERY = "resume";

function setupResumePath(endpointRef = CONSOLE_LOCAL_ENDPOINT_REF) {
  return `${endpointRoutePath(endpointRef, "/setup")}?${SETUP_RESUME_QUERY}=1`;
}

function isSetupResumeRoute(routeLike) {
  return typeof routeLike?.query?.[SETUP_RESUME_QUERY] === "string" && routeLike.query[SETUP_RESUME_QUERY] !== "";
}

async function fetchConsoleSetupIntegrity(options = {}) {
  const endpointRef = String(options.endpointRef || "").trim() || CONSOLE_LOCAL_ENDPOINT_REF;
  return loadResource(
    resourceKey("setup", "integrity", endpointRef),
    async () => {
      const data = await endpointApiFetch(endpointRef, "/setup/integrity");
      return Array.isArray(data?.items) ? data.items : [];
    },
    {
      cache: true,
      force: options.force === true,
    }
  );
}

function blockingSetupIntegrityItems(items) {
  return Array.isArray(items)
    ? items.filter(
        (item) =>
          item &&
          typeof item.key === "string" &&
          typeof item.stage === "string" &&
          (item.status === "malformed" || item.status === "unreadable")
      )
    : [];
}

function repairStageForKey(key) {
  const normalized = typeof key === "string" ? key.trim() : "";
  return SETUP_REPAIR_STAGE_BY_KEY[normalized] || "";
}

function repairRouteForKey(key) {
  return setupStagePath(repairStageForKey(key));
}

function isAllowedRepairSetupRoute(routeLike, items) {
  const path = typeof routeLike?.path === "string" ? routeLike.path.trim() : "";
  const repairKey = typeof routeLike?.query?.repair === "string" ? routeLike.query.repair.trim() : "";
  if (!path || !repairKey) {
    return false;
  }
  const expectedPath = repairRouteForKey(repairKey);
  if (!expectedPath || path !== expectedPath) {
    return false;
  }
  return blockingSetupIntegrityItems(items).some((item) => item.key === repairKey);
}

async function consoleStateFileInfo(fileName, endpointRef = CONSOLE_LOCAL_ENDPOINT_REF) {
  const ref = typeof endpointRef === "string" ? endpointRef.trim() : "";
  if (!ref) {
    return null;
  }
  try {
    const name = encodeURIComponent(String(fileName || "").trim());
    const data = await runtimeApiFetchForEndpoint(ref, `/state/files/${name}`);
    const content = typeof data?.content === "string" ? data.content : "";
    return {
      exists: true,
      content,
    };
  } catch (err) {
    if (err?.status === 404) {
      return {
        exists: false,
        content: "",
      };
    }
    return null;
  }
}

async function consoleStateFilesIndex(endpointRef = CONSOLE_LOCAL_ENDPOINT_REF) {
  const ref = typeof endpointRef === "string" ? endpointRef.trim() : "";
  if (!ref) {
    return null;
  }
  try {
    const data = await runtimeApiFetchForEndpoint(ref, "/state/files", {
      perfSource: "setup-readiness",
    });
    const items = Array.isArray(data?.items) ? data.items : [];
    const index = new Map();
    for (const item of items) {
      const name = typeof item?.name === "string" ? item.name.trim() : "";
      if (!name) {
        continue;
      }
      index.set(name, {
        exists: item?.exists === true,
        path: typeof item?.path === "string" ? item.path : "",
        group: typeof item?.group === "string" ? item.group : "",
      });
    }
    return index;
  } catch {
    return null;
  }
}

async function ensureConsoleDeferredSetupFiles(endpointRef = CONSOLE_LOCAL_ENDPOINT_REF, stateFilesIndex) {
  const ref = typeof endpointRef === "string" ? endpointRef.trim() : "";
  if (!ref) {
    return null;
  }
  const index = stateFilesIndex === undefined ? await consoleStateFilesIndex(ref) : stateFilesIndex;
  if (!index) {
    return null;
  }
  for (const file of SETUP_REQUIRED_MARKDOWN_FILES) {
    const name = typeof file?.name === "string" ? file.name.trim() : "";
    if (!name) {
      continue;
    }
    if (!SETUP_DEFERRED_STATE_FILES.has(name)) {
      continue;
    }
    if (index.get(name)?.exists === true) {
      continue;
    }
    try {
      await runtimeApiFetchForEndpoint(ref, `/state/files/${encodeURIComponent(name)}`, {
        method: "PUT",
        perfSource: "setup-readiness",
        body: {
          content: typeof file?.content === "string" ? file.content : "",
        },
      });
      index.set(name, { ...(index.get(name) || {}), exists: true });
    } catch {
      // Leave missing if the runtime cannot write yet.
    }
  }
  return index;
}

// consolePersonaRecord is the endpoint's persona (identity and soul), or null when it cannot be read.
async function consolePersonaRecord(endpointRef = CONSOLE_LOCAL_ENDPOINT_REF) {
  const ref = typeof endpointRef === "string" ? endpointRef.trim() : "";
  if (!ref) {
    return null;
  }
  try {
    return await loadPersonaRecord(
      (pathname, options) => runtimeApiFetchForEndpoint(ref, pathname, options),
      { perfSource: "setup-readiness" }
    );
  } catch {
    return null;
  }
}

async function consoleIdentityExists(endpointRef = CONSOLE_LOCAL_ENDPOINT_REF, personaRecord) {
  const record = personaRecord === undefined ? await consolePersonaRecord(endpointRef) : personaRecord;
  return record ? record.exists === true : null;
}

async function consoleSoulExists(endpointRef = CONSOLE_LOCAL_ENDPOINT_REF, personaRecord) {
  const record = personaRecord === undefined ? await consolePersonaRecord(endpointRef) : personaRecord;
  return record ? record.soulExists === true : null;
}

function setupReadinessSignature(items) {
  return JSON.stringify(
    visibleEndpoints(items).map((item) => {
      const normalized = normalizeEndpointItem(item);
      return [
        normalized.endpoint_ref,
        normalized.connected,
        normalized.can_submit,
        normalized.submit_endpoint_ref,
      ];
    })
  );
}

function setupStageSessionKey(cacheKey) {
  return `${SETUP_STAGE_SESSION_PREFIX}${cacheKey}`;
}

function readSetupStageSession(cacheKey) {
  try {
    const raw = sessionStore.getItem(setupStageSessionKey(cacheKey));
    if (!raw) {
      return null;
    }
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed.stage !== "string" || !parsed.setup) {
      return null;
    }
    return parsed;
  } catch {
    return null;
  }
}

function writeSetupStageSession(cacheKey, value) {
  try {
    sessionStore.setItem(setupStageSessionKey(cacheKey), JSON.stringify(value));
  } catch {
    // Storage can be unavailable in private browsing modes.
  }
}

function clearSetupStageSession() {
  setupStageSessionPrimed = false;
  try {
    const keys = sessionStore.keys().filter((key) => key.startsWith(SETUP_STAGE_SESSION_PREFIX));
    for (const key of keys) {
      sessionStore.removeItem(key);
    }
  } catch {
    // Ignore storage cleanup errors.
  }
}

async function resolveConsoleSetupStageUncached(items, endpointRef) {
  const setup = buildConsoleSetupState(items);
  let targetEndpointRef = endpointRef;
  if (targetEndpointRef) {
    const endpoint = setup.endpoints.find((item) => item.endpoint_ref === targetEndpointRef);
    if (!endpoint || endpoint.connected !== true || endpoint.can_submit !== true) {
      return { stage: "llm", setup };
    }
  } else {
    if (setup.requiresSetup) {
      return { stage: "llm", setup };
    }
    const local = setup.consoleLocalEndpoint;
    if (local?.connected !== true || local?.can_submit !== true) {
      return { stage: "ready", setup };
    }
    targetEndpointRef = local.endpoint_ref;
  }
  const personaRecord = await consolePersonaRecord(targetEndpointRef);
  const hasIdentity = await consoleIdentityExists(targetEndpointRef, personaRecord);
  if (hasIdentity !== true) {
    return { stage: "persona", setup };
  }
  const hasSoul = await consoleSoulExists(targetEndpointRef, personaRecord);
  if (hasSoul !== true) {
    return { stage: "soul", setup };
  }
  await ensureConsoleDeferredSetupFiles(targetEndpointRef);
  return { stage: "ready", setup };
}

// The first question of Setup is how to address the Console's user (stage "user"). A Setup that
// is not finished starts there while no name is saved; a finished one is never sent back for it,
// so a Console set up before the question existed keeps working without a name. The name is the
// Console's (lib/core/console-user.js), read by the router's guard on every navigation, so it is
// laid over the cached stage here and not cached with it.
function withConsoleUserStage(state) {
  if (state && state.stage !== "ready" && consoleUserNameMissing()) {
    return { ...state, stage: "user" };
  }
  return state;
}

// The appearance (stage "appearance": the theme and the font size) is this device's own and no part
// of what an agent needs: it is never what makes a Setup unfinished, and a finished one is never
// sent back for it. A Setup with nothing of the agent set up starts there, once on each device, so
// that the rest of it is read in the size chosen. Under the "mistermorph" prefix (host.js).
const SETUP_APPEARANCE_STORAGE_KEY = "mistermorph.setupAppearance";

/** Continuing from the appearance step: this device is not shown it again on its own. */
function markSetupAppearanceDone() {
  localStore.setItem(SETUP_APPEARANCE_STORAGE_KEY, "1");
}

/** Whether the appearance step was continued from on this device. The default theme and size do not say so. */
function isSetupAppearanceDone() {
  return localStore.getItem(SETUP_APPEARANCE_STORAGE_KEY) === "1";
}

/** `stage`, or the appearance step before it where a Setup is to start there. */
function setupEntryStage(stage) {
  return stage === "llm" && !isSetupAppearanceDone() ? "appearance" : stage;
}

/**
 * Whether a Setup page may not be opened yet because the name has not been asked: a step of a
 * Setup that starts at the name page, other than that page and the entry that leads to it.
 */
function isSetupStageBeforeUserName(pagePath, stage) {
  if (stage !== "user") {
    return false;
  }
  const path = typeof pagePath === "string" ? pagePath.trim() : "";
  return path.startsWith("/setup/") && path !== "/setup/user";
}

async function resolveConsoleSetupStage(items, options = {}) {
  return withConsoleUserStage(await resolveConsoleSetupStageCached(items, options));
}

async function resolveConsoleSetupStageCached(items, options = {}) {
  const endpointRef = String(options.endpointRef || "").trim();
  const cacheKey = resourceKey(
    "setup",
    "stage",
    endpointRef,
    setupReadinessSignature(items),
  );
  const forceFresh = options.force === true || setupStageSessionPrimed !== true;
  return loadResource(
    cacheKey,
    async () => {
      if (!forceFresh) {
        const cached = readSetupStageSession(cacheKey);
        if (cached) {
          return cached;
        }
      }
      const value = await resolveConsoleSetupStageUncached(items, endpointRef);
      setupStageSessionPrimed = true;
      writeSetupStageSession(cacheKey, value);
      return value;
    },
    {
      cache: true,
      force: forceFresh,
    }
  );
}

function invalidateConsoleSetupReadiness() {
  clearSetupStageSession();
  invalidateResource(resourceKey("setup"));
}

export {
  buildConsoleSetupState,
  blockingSetupIntegrityItems,
  consoleIdentityExists,
  consoleSoulExists,
  consoleSetupTargetEndpointRef,
  consoleStateFileInfo,
  fetchConsoleSetupIntegrity,
  invalidateConsoleSetupReadiness,
  isAllowedRepairSetupRoute,
  isSetupAppearanceDone,
  isSetupOverviewEditRoute,
  isSetupReentryRoute,
  isSetupResumeRoute,
  isSetupStageBeforeUserName,
  markSetupAppearanceDone,
  repairRouteForKey,
  resolveConsoleSetupStage,
  SETUP_APPEARANCE_STORAGE_KEY,
  setupEditQuery,
  setupEntryStage,
  setupReentryFirstStage,
  setupReentryOrigin,
  setupReentryPath,
  setupReentryReturnPath,
  setupResumePath,
  setupStagePath,
  SETUP_RESUME_QUERY,
  withoutSetupEdit,
};
