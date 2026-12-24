// What went wrong with a request to the console, as a type: callers branch on `kind`, `status` and
// a host's diagnosis, never on the words of an error (which are a dependency's, and change with it).
//
// A request fails in one of two ways (`ApiError.kind`):
//   "network"  no answer came: the name did not resolve, nothing listened, the connection timed
//              out or was not trusted. `fetch` tells these apart only in its message, so a host
//              that can look itself says which (`connectionDiagnosis`, lib/platform.ts
//              `diagnoseConnection`); without one it stays "unreachable".
//   "http"     the server answered with a status that is not a success (`status`, and the `code`
//              some routes name).

/** The ways a connection fails that a host can tell apart. */
const CONNECTION_FAULTS = ["dns", "timeout", "refused", "tls"];

class ApiError extends Error {
  /**
   * @param {string} message What the server or the transport said: for the details, not for deciding.
   * @param {{ kind: "network" | "http", status?: number, code?: string, cause?: unknown }} facts
   */
  constructor(message, facts) {
    super(message);
    this.name = "ApiError";
    this.kind = facts.kind;
    if (facts.kind === "http") {
      this.status = facts.status;
    }
    // Some routes name the failure (for example "path_not_found"), so callers need not parse text.
    if (typeof facts.code === "string" && facts.code) {
      this.code = facts.code;
    }
    if (facts.cause !== undefined) {
      this.cause = facts.cause;
    }
  }
}

/** A request no answer came to: `cause` is what `fetch` (or reading its body) threw. */
function networkFailure(cause) {
  if (cause instanceof ApiError) {
    return cause;
  }
  const message = (cause && typeof cause.message === "string" && cause.message) || String(cause ?? "");
  return new ApiError(message || "network error", { kind: "network", cause });
}

/** An answer that is not a success: `parsed` is its body (`{ error, code }`). */
function httpFailure(status, parsed) {
  const said = parsed && typeof parsed.error === "string" ? parsed.error : "";
  return new ApiError(said || `HTTP ${status}`, { kind: "http", status, code: parsed?.code });
}

/**
 * A host's answer about a connection that failed (`morph.net.diagnose`), or null when it is not
 * one: `{ kind }` is one of CONNECTION_FAULTS, "http" (the server answers now: `status`) or
 * "unknown"; `detail` is the host's own words, for the details only.
 */
function connectionDiagnosis(answer) {
  if (!answer || typeof answer !== "object") {
    return null;
  }
  const kind = CONNECTION_FAULTS.includes(answer.kind) || answer.kind === "http" ? answer.kind : "unknown";
  const status = Number.isInteger(answer.status) && answer.status > 0 ? answer.status : 0;
  return { kind, status, detail: typeof answer.detail === "string" ? answer.detail : "" };
}

/**
 * Where a failed login belongs, and why:
 *   field "password"  the password itself, and nothing else: "required" (none typed) or
 *                     "rejected" (401);
 *   field "server"    everything else. "dns", "timeout", "refused" and "tls" as a host diagnosed
 *                     them, "unreachable" for a connection that failed some way no host told,
 *                     "config_unavailable" for a server that cannot read its saved password
 *                     (the code it names; it takes no logins until it is repaired),
 *                     "server_error" for a 5xx, and "unknown" for what is not recognised: any
 *                     other status (a 429 too: the server takes no logins for a while, which
 *                     says nothing of this password), or an error that is no ApiError at all.
 * `detail` is the raw error, for the collapsed details: never the message to show.
 *
 * @param {unknown} error
 * @param {{ kind: string, status: number, detail: string } | null} [diagnosis]
 */
function classifyLoginFailure(error, diagnosis = null) {
  if (!(error instanceof ApiError)) {
    const message = error && typeof error.message === "string" ? error.message : String(error ?? "");
    return { field: "server", reason: "unknown", status: 0, detail: message };
  }
  if (error.kind === "http") {
    const detail = error.message === `HTTP ${error.status}` ? error.message : `HTTP ${error.status}: ${error.message}`;
    if (error.status === 401) {
      return { field: "password", reason: "rejected", status: 401, detail };
    }
    if (error.code === "config_unavailable") {
      return { field: "server", reason: "config_unavailable", status: error.status, detail };
    }
    return { field: "server", reason: error.status >= 500 ? "server_error" : "unknown", status: error.status, detail };
  }
  const told = diagnosis && CONNECTION_FAULTS.includes(diagnosis.kind) ? diagnosis.kind : "unreachable";
  const words = [error.message, diagnosis?.detail].filter((text, at, all) => text && all.indexOf(text) === at);
  return { field: "server", reason: told, status: 0, detail: words.join("\n") };
}

/** Whether `address` (a URL, or a host with or without a port) is a Tailscale name (`*.ts.net`). */
function isTailscaleAddress(address) {
  const text = String(address || "").trim();
  if (!text) {
    return false;
  }
  let host = "";
  try {
    host = new URL(/^[a-z][a-z0-9+.-]*:\/\//i.test(text) ? text : `http://${text}`).hostname;
  } catch {
    return false;
  }
  host = host.toLowerCase().replace(/\.$/, "");
  return host.endsWith(".ts.net");
}

export { ApiError, classifyLoginFailure, CONNECTION_FAULTS, connectionDiagnosis, httpFailure, isTailscaleAddress, networkFailure };
