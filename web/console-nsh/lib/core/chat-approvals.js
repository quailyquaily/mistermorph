function isPlainObject(value) {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

function textList(value) {
  return Array.isArray(value) ? value.map((item) => String(item ?? "").trim()).filter(Boolean) : [];
}

function approvalDetailsByID(payload) {
  const details = new Map();
  const items = Array.isArray(payload?.items) ? payload.items : [];
  for (const raw of items) {
    const approvalRequestID = String(raw?.approval_request_id || "").trim();
    if (!approvalRequestID) {
      continue;
    }
    const params = raw?.tool_params;
    const inputUpdatedBy = textList(raw?.input_updated_by ?? raw?.inputUpdatedBy);
    details.set(approvalRequestID, {
      approvalRequestID,
      status: String(raw?.status || "").trim().toLowerCase(),
      toolName: String(raw?.tool_name || "").trim(),
      reasons: Array.isArray(raw?.reasons)
        ? raw.reasons.map((reason) => String(reason || "").trim()).filter(Boolean)
        : [],
      toolParams: params && typeof params === "object" && !Array.isArray(params) ? params : null,
      ...(inputUpdatedBy.length > 0 ? { inputUpdatedBy } : {}),
      skillPreview: isPlainObject(raw?.skill_preview) ? raw.skill_preview : null,
      pluginPreview: isPlainObject(raw?.plugin_preview) ? raw.plugin_preview : null,
    });
  }
  return details;
}

function taskApprovalState(task) {
  const taskStatus = String(task?.status || "").trim().toLowerCase();
  const output = task?.result?.final?.output;
  const approvalRequestID = String(task?.approval_request_id || output?.approval_request_id || "").trim();
  if (!approvalRequestID) {
    return null;
  }
  if (taskStatus === "pending") {
    return {
      approvalRequestID,
      message: String(output?.message || "").trim(),
      status: "pending",
    };
  }
  if (taskStatus !== "canceled") {
    return null;
  }
  const message = String(task?.error || "").trim();
  if (message === "Approval denied. Task canceled.") {
    return { approvalRequestID, message, status: "denied" };
  }
  if (message === "Approval expired. Task canceled.") {
    return { approvalRequestID, message, status: "expired" };
  }
  return null;
}

function approvalParameterEntries(params) {
  if (!params || typeof params !== "object" || Array.isArray(params)) {
    return [];
  }
  const isCommand = (key) => key === "command" || key === "cmd";
  return Object.entries(params)
    .sort(([left], [right]) => Number(isCommand(right)) - Number(isCommand(left)))
    .map(([name, rawValue]) => {
      let value = rawValue;
      if (typeof value !== "string") {
        try {
          value = JSON.stringify(value, null, 2);
        } catch {
          value = String(value);
        }
      }
      return {
        name,
        value: String(value ?? ""),
        command: isCommand(name),
        multiline: String(value ?? "").includes("\n"),
      };
    });
}

const SEVERITY_ORDER = ["critical", "high", "medium", "low", "info"];

function severityOf(value) {
  const s = String(value || "").trim().toLowerCase();
  return SEVERITY_ORDER.includes(s) ? s : "medium";
}

function normalizeFinding(raw, index) {
  const verified = raw?.evidence_verified;
  return {
    id: `${index}`,
    severity: severityOf(raw?.severity),
    category: String(raw?.category || "").trim(),
    title: String(raw?.title || "").trim(),
    file: String(raw?.file || "").trim(),
    line: Number(raw?.line) > 0 ? Number(raw.line) : 0,
    evidence: String(raw?.evidence || "").trim(),
    rationale: String(raw?.rationale || "").trim(),
    source: raw?.source === "review" ? "review" : "check",
    evidenceVerified: typeof verified === "boolean" ? verified : null,
  };
}

// Audit statuses that mean a file was examined in full.
const FULLY_EXAMINED = new Set(["reviewed", "inspected"]);

// What a skill_install approval card shows: the preview the call would install, with the overall
// assessment and audit coverage first, then findings by severity, so the user decides on the card.
// Approve is what installs the skill. It returns null for other tools, and { expired: true } when
// the preview is gone (approving would fail).
function skillInstallApproval(approval) {
  if (String(approval?.toolName || "").trim().toLowerCase() !== "skill_install") {
    return null;
  }
  const preview = approval?.skillPreview;
  if (!isPlainObject(preview)) {
    return { expired: true, canApprove: false };
  }
  const params = isPlainObject(approval?.toolParams) ? approval.toolParams : {};
  const source = isPlainObject(preview.source) ? preview.source : {};
  const review = isPlainObject(preview.review) ? preview.review : null;
  const files = Array.isArray(preview.files) ? preview.files.filter(isPlainObject) : [];
  const commit = String(source.commit || "").trim();
  // skill_install refuses a call whose name, source or commit differ from its preview.
  const mismatch =
    String(params.name ?? "").trim() !== String(preview.name ?? "").trim() ||
    String(params.source ?? "").trim() !== String(source.url ?? "").trim() ||
    String(params.commit ?? "").trim() !== commit;
  const conflict = isPlainObject(preview.conflict) ? preview.conflict : null;

  const findings = (Array.isArray(preview.findings) ? preview.findings : [])
    .filter(isPlainObject)
    .map(normalizeFinding)
    .filter((f) => f.title)
    .sort((a, b) => SEVERITY_ORDER.indexOf(a.severity) - SEVERITY_ORDER.indexOf(b.severity));

  const rawAssessment = isPlainObject(preview.assessment) ? preview.assessment : {};
  const audit = (Array.isArray(preview.audit) ? preview.audit : []).filter(isPlainObject).map((raw) => ({
    path: String(raw.path || "").trim(),
    kind: String(raw.kind || "").trim(),
    status: String(raw.status || "").trim(),
    note: String(raw.note || "").trim(),
  }));
  const coverage = {};
  for (const item of audit) {
    coverage[item.status] = (coverage[item.status] || 0) + 1;
  }
  const reviewError = String(preview.review_error || "").trim();
  const incompleteReasons = textList(rawAssessment.incomplete_reasons);
  // An assessment that does not say it is complete is treated as incomplete.
  const complete = rawAssessment.complete === true && incompleteReasons.length === 0 && !reviewError;
  const level = ["none", ...SEVERITY_ORDER].includes(rawAssessment.level) ? rawAssessment.level : "none";

  return {
    expired: false,
    mismatch,
    // Also refused: a skill already installed under this id, unless the call replaces it.
    canApprove: !mismatch && !(conflict && params.replace !== true),
    name: String(preview.name || preview.skill_id || "").trim(),
    description: String(preview.description || "").trim(),
    sourceURL: String(source.url || "").trim(),
    // Shown beside the source only when the link does not already pin it.
    commit: commit && !String(source.url || "").includes(commit) ? commit.slice(0, 12) : "",
    fileCount: files.length,
    totalBytes: Number(preview.total_bytes) || files.reduce((sum, file) => sum + (Number(file.size) || 0), 0),
    requirements: textList(preview.requirements),
    authProfiles: textList(preview.auth_profiles),
    summary: String(review?.summary || "").trim(),
    capabilities: textList(review?.capabilities),
    reviewError,
    assessment: {
      complete,
      level,
      score: Math.max(0, Math.min(100, Number(rawAssessment.score) || 0)),
      rubric: String(rawAssessment.rubric || "").trim(),
      incompleteReasons,
    },
    coverage: {
      files: audit.length || files.length,
      reviewed: coverage.reviewed || 0,
      inspected: coverage.inspected || 0,
      partlyReviewed: coverage.partly_reviewed || 0,
      notReviewed: coverage.not_reviewed || 0,
      reviewFailed: coverage.review_failed || 0,
      notInspected: coverage.not_inspected || 0,
      // Files not examined in full, for the expandable list.
      gaps: audit.filter((item) => !FULLY_EXAMINED.has(item.status)),
    },
    // Issues first (most severe first); info findings are notes, not risks.
    issues: findings.filter((f) => f.severity !== "info"),
    notes: findings.filter((f) => f.severity === "info"),
    replaces: conflict ? String(conflict.dir || "").trim() : "",
    replace: params.replace === true,
  };
}

// What a plugin_install approval card shows: the preview the call would install, with every shell
// command its hooks run. Approve is what installs the plugin. It returns null for other tools, and
// { expired: true } when the preview is gone (approving would fail).
function pluginInstallApproval(approval) {
  if (String(approval?.toolName || "").trim().toLowerCase() !== "plugin_install") {
    return null;
  }
  const preview = approval?.pluginPreview;
  if (!isPlainObject(preview)) {
    return { expired: true, canApprove: false };
  }
  const params = isPlainObject(approval?.toolParams) ? approval.toolParams : {};
  const source = isPlainObject(preview.source) ? preview.source : {};
  const commit = String(source.commit || "").trim();
  // plugin_install refuses a call whose name, source or commit differ from its preview.
  const mismatch =
    String(params.name ?? "").trim() !== String(preview.name ?? "").trim() ||
    String(params.source ?? "").trim() !== String(source.url ?? "").trim() ||
    String(params.commit ?? "").trim() !== commit;
  const installed = preview.installed === true;
  const builtin = preview.builtin === true;
  const replace = params.replace === true;
  const installedSource = String(preview.installed_source || "").trim();
  const installedVersion = String(preview.installed_version || "").trim();
  return {
    expired: false,
    mismatch,
    installed,
    builtin,
    replace,
    installedSource,
    installedVersion,
    canApprove: !mismatch && !builtin && (!installed || replace),
    previewId: String(preview.preview_id || "").trim(),
    name: String(preview.name || "").trim(),
    // The name the plugin is shown under; "" when it gives none.
    title: String(preview.title || "").trim(),
    version: String(preview.version || "").trim(),
    description: String(preview.description || "").trim(),
    logo: String(preview.logo || "").trim(),
    logoHash: String(preview.logo_hash || "").trim(),
    logoProblem: String(preview.logo_problem || "").trim(),
    sourceURL: String(source.url || "").trim(),
    // The plugin's folder in the repository, "" when it is the repository itself.
    folder: String(source.subdir || "").trim(),
    commit: commit.slice(0, 12),
    skills: (Array.isArray(preview.skills) ? preview.skills : []).filter(isPlainObject).map((skill) => ({
      name: String(skill.name || "").trim(),
      description: String(skill.description || "").trim(),
    })),
    hooks: (Array.isArray(preview.hooks) ? preview.hooks : []).filter(isPlainObject).map((hook) => ({
      event: String(hook.event || "").trim(),
      matcher: String(hook.matcher || "").trim(),
      command: String(hook.command || "").trim(),
    })),
    // The MCP servers it starts or calls while it is on: a program and its arguments, or an address.
    mcpServers: (Array.isArray(preview.mcp_servers) ? preview.mcp_servers : [])
      .filter(isPlainObject)
      .map((server) => ({
        name: String(server.name || "").trim(),
        command: String(server.url || "").trim() || [server.command, ...(Array.isArray(server.args) ? server.args : [])].map((part) => String(part ?? "")).join(" ").trim(),
      }))
      .filter((server) => server.name && server.command),
    // The module that keeps the agent's memories while the plugin is on, "" when it keeps none.
    memory: isPlainObject(preview.memory) ? String(preview.memory.entry || "").trim() : "",
    memoryProblem: String(preview.memory_problem || "").trim(),
    // Custom embedded JS tools module exposed while the plugin is on, "" when it declares none.
    tools: isPlainObject(preview.tools) ? String(preview.tools.entry || "").trim() : "",
    toolsProblem: String(preview.tools_problem || "").trim(),
    // Background JS service module supervised automatically while the plugin is on, "" when it has none.
    service: isPlainObject(preview.service) ? String(preview.service.entry || "").trim() : "",
    serviceProblem: String(preview.service_problem || "").trim(),
    env: Object.entries(isPlainObject(preview.env) ? preview.env : {}).map(([name, value]) => ({ name, value: String(value ?? "") })),
    skipped: [
      ...textList(preview.skipped),
      ...textList(preview.hook_problems),
      ...textList(preview.mcp_problems),
      ...textList([preview.memory_problem, preview.tools_problem, preview.service_problem]),
    ],
    // Capabilities the plugin requests at its root (falling back to legacy canvas.capabilities).
    capabilities: Array.from(
      new Set([
        ...textList(preview.capabilities),
        ...(isPlainObject(preview.canvas) ? textList(preview.canvas.capabilities) : []),
      ]),
    ),
    // The page the plugin brings to the Console, by its path in the plugin.
    canvas: isPlainObject(preview.canvas) ? String(preview.canvas.entry || "").trim() : "",
    // Where its page may load audio and video from: an origin, or a setting whose address it is.
    canvasMedia: (isPlainObject(preview.canvas) && Array.isArray(preview.canvas.media) ? preview.canvas.media : [])
      .filter(isPlainObject)
      .map((media) => ({ origin: String(media.origin || "").trim(), config: String(media.config || "").trim() }))
      .filter((media) => media.origin || media.config),
    configFields: (Array.isArray(preview.config) ? preview.config : []).filter(isPlainObject).map((field) => ({
      key: String(field.key || "").trim(),
      type: String(field.type || "").trim(),
      required: field.required === true,
      env: String(field.env || "").trim(),
    })),
    // The shell commands or JS modules its page's actions run, as the hooks' are listed.
    canvasCommands: (isPlainObject(preview.canvas) && Array.isArray(preview.canvas.actions) ? preview.canvas.actions : [])
      .filter((action) => isPlainObject(action) && (String(action.command || "").trim() || String(action.entry || "").trim()))
      .map((action) => {
        const command = String(action.command || "").trim();
        const entry = String(action.entry || "").trim();
        const exp = String(action.export || "").trim();
        return {
          name: String(action.name || "").trim(),
          command: command || (exp ? `JS module ${entry} (${exp})` : `JS module ${entry}`),
        };
      }),
  };
}

export { approvalDetailsByID, approvalParameterEntries, pluginInstallApproval, skillInstallApproval, taskApprovalState };
