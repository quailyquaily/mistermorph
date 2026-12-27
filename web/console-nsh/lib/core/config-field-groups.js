import {
  ADMIN_PLATFORM_OPTIONS,
  AWS_REGION_OPTIONS,
  CACHE_TTL_OPTIONS,
  HEARTBEAT_INTERVAL_OPTIONS,
  IMAGE_PARTS_OPTIONS,
  LOGGING_LEVEL_OPTIONS,
  REASONING_EFFORT_OPTIONS,
  TASK_TARGET_OPTIONS,
} from "./config-options.js";

export const DEFAULT_MODEL_ADVANCED_CONFIG_GROUPS = [
  {
    id: "model-behavior",
    title: "Default model",
    note: "Low-frequency request and provider settings for the default profile.",
    fields: [
      { path: "llm.context_window_tokens", label: "Context window", type: "int" },
      { path: "llm.supports_image_parts", label: "Supports image parts", type: "select", options: IMAGE_PARTS_OPTIONS },
      { path: "llm.headers", label: "HTTP headers", type: "json", wide: true, editor: "rows", rows: "map", addLabel: "Add header" },
      { path: "llm.cache_ttl", label: "Cache TTL", type: "select", options: CACHE_TTL_OPTIONS, allowCustom: true, duration: true },
      { path: "llm.cache_key_prefix", label: "Cache key prefix", type: "string" },
      { path: "llm.request_timeout", label: "Request timeout", type: "string", duration: true, editor: "duration" },
      {
        path: "llm.temperature",
        label: "Temperature",
        type: "float",
        clearable: true,
        placeholder: "Provider default",
        note: "Usually 0 to 2. Clear it to use the provider default.",
      },
      { path: "llm.reasoning_effort", label: "Reasoning effort", type: "select", options: REASONING_EFFORT_OPTIONS },
      { path: "llm.reasoning_budget_tokens", label: "Reasoning budget tokens", type: "int" },
      {
        path: "llm.tools_emulation_mode",
        label: "Tools emulation",
        type: "select",
        options: ["off", "fallback", "force"],
      },
      { path: "llm.azure.deployment", label: "Azure deployment", type: "string" },
      { path: "llm.bedrock.aws_session_token", label: "Bedrock session token", type: "string", secret: true },
      { path: "llm.bedrock.aws_profile", label: "Bedrock AWS profile", type: "string" },
    ],
  },
];

export const LLM_SYSTEM_CONFIG_GROUPS = [
  {
    id: "image-model",
    title: "Image generation",
    note: "Settings for image_generate and image_edit. Which model makes the images is the Image route in Model Routes.",
    fields: [
      { path: "llm.image.request_timeout", label: "Request timeout", type: "string", duration: true, editor: "duration" },
      { path: "llm.image.options.openai", label: "OpenAI options", type: "json", wide: true },
      { path: "llm.image.options.gemini", label: "Gemini options", type: "json", wide: true },
      { path: "llm.image.options.cloudflare", label: "Cloudflare options", type: "json", wide: true },
    ],
  },
  {
    id: "transcription-model",
    title: "Voice transcription",
    note: "Settings for transcribing voice messages and Console voice input. Which model transcribes is the Transcription route in Model Routes.",
    fields: [
      { path: "llm.transcription.request_timeout", label: "Request timeout", type: "string", duration: true, editor: "duration" },
    ],
  },
  {
    id: "speech-model",
    title: "Speech",
    note: "Settings for reading replies aloud. Which model speaks is the Speech route in Model Routes.",
    fields: [
      { path: "llm.speech.voice", label: "Voice", type: "string", note: "The provider's voice name, such as marin or cedar. Empty uses its default." },
      { path: "llm.speech.request_timeout", label: "Request timeout", type: "string", duration: true, editor: "duration" },
      { path: "llm.speech.instructions", label: "Manner", type: "string", wide: true, note: "How to speak: tone, pace, accent. Optional." },
    ],
  },
  {
    id: "execution-limits",
    title: "Execution limits",
    fields: [
      { path: "max_steps", label: "Maximum steps", type: "int" },
      { path: "parse_retries", label: "Parse retries", type: "int" },
      { path: "max_token_budget", label: "Maximum token budget", type: "int", editor: "limit", defaultLimit: "200000" },
      { path: "tool_repeat_limit", label: "Tool repeat limit", type: "int" },
      { path: "timeout", label: "Run timeout", type: "string", duration: true, editor: "duration" },
    ],
  },
  {
    id: "context",
    title: "Context compaction",
    fields: [
      { path: "context_compaction.enabled", label: "Compact older turns", type: "bool" },
      {
        path: "context_compaction.trigger_ratio",
        label: "Compact at",
        type: "float",
        editor: "percent",
        dependsOn: "context_compaction.enabled",
        note: "Share of the context window used before older turns are compacted.",
      },
      {
        path: "context_compaction.max_trigger_tokens",
        label: "Compact at most at",
        type: "int",
        editor: "limit",
        defaultLimit: "320000",
        dependsOn: "context_compaction.enabled",
        note: "Input tokens at which older turns are compacted at the latest, however large the model's context window.",
      },
    ],
  },
];

// A shell tool's administrator-rights settings (tools.<tool>.elevation): bash elevates through sudo
// on Linux and macOS, asks in the chat that started the task or in a dialog, and names its dialog;
// powershell elevates through UAC on Windows.
function elevationGroup(tool, note, options = {}) {
  const key = `tools.${tool}.elevation`;
  const fields = [
    { path: `${key}.enabled`, label: "Allow elevated commands", type: "bool", note },
    {
      path: `${key}.approval_timeout`,
      label: "Approval timeout",
      type: "string",
      duration: true,
      editor: "duration",
      dependsOn: `${key}.enabled`,
    },
  ];
  if (options.client) {
    fields.push({
      path: `${key}.approver`,
      label: "Approve in",
      type: "select",
      options: ["auto", "client", "dialog"],
      dependsOn: `${key}.enabled`,
      note: "auto: the chat that started the task, else a system dialog. client: the chat only. dialog: a system dialog only.",
    });
  }
  if (options.dialog) {
    fields.push({
      path: `${key}.dialog`,
      label: "Dialog program",
      type: "string",
      placeholder: "automatic",
      dependsOn: `${key}.enabled`,
      note: "A pinentry, zenity or kdialog binary to use instead of the system's pinentry.",
    });
    fields.push({
      path: `${key}.askpass`,
      label: "Askpass program",
      type: "string",
      placeholder: "built in",
      dependsOn: `${key}.enabled`,
      note: "An askpass program of your own for sudo, used instead of the dialog program.",
    });
  }
  return { id: `${tool}-elevation`, title: "Administrator rights", fields };
}

export const TOOL_ADVANCED_CONFIG_GROUPS = {
  read_file: [{
    id: "read-file",
    title: "read_file",
    fields: [
      { path: "tools.read_file.max_bytes", label: "Read file maximum size", type: "int", editor: "bytes" },
      { path: "tools.read_file.deny_paths", label: "Read file denied paths", type: "string_list", wide: true, editor: "rows", placeholder: "~/.ssh", addLabel: "Add path" },
    ],
  }],
  write_file: [{
    id: "write-file",
    title: "write_file",
    fields: [
      { path: "tools.write_file.max_bytes", label: "Write file maximum size", type: "int", editor: "bytes" },
    ],
  }],
  spawn: [{
    id: "spawn",
    title: "spawn",
    fields: [
      { path: "tools.agent_max_concurrency", label: "Maximum concurrent workers", type: "int", note: "Shared across spawn sub-agents and coder workers per top-level task (default 4; 1 runs one at a time)." },
    ],
  }],
  coder: [{
    id: "coder",
    title: "coder",
    fields: [
      { path: "tools.agent_max_concurrency", label: "Maximum concurrent workers", type: "int", note: "Shared across spawn sub-agents and coder workers per top-level task (default 4; 1 runs one at a time)." },
      {
        path: "tools.coder.idle_sleep_timeout",
        label: "Idle sleep timeout",
        type: "string",
        duration: true,
        editor: "duration",
        zeroLabel: "Off",
        note: "Closes idle coding CLI processes after this long to reclaim memory while keeping the session ready to resume on the next message (default 30m; 0 or off disables).",
      },
      { path: "tools.coder.path_extra", label: "Coder PATH additions", type: "string_list", wide: true, editor: "rows", placeholder: "/opt/tools/bin", addLabel: "Add directory" },
      { path: "tools.coder.bypass_approvals.codex", label: "Codex yolo mode", type: "bool", note: "Runs every command without asking, with no sandbox." },
      { path: "tools.coder.bypass_approvals.claude", label: "Claude Code skip permissions", type: "bool", note: "Runs every tool without asking." },
      { path: "tools.coder.bypass_approvals.agy", label: "Antigravity skip permissions", type: "bool", note: "Runs every tool without asking." },
      { path: "tools.coder.bypass_approvals.grok", label: "Grok Build always approve", type: "bool", note: "Runs every tool and approves its plans without asking." },
      { path: "tools.coder.bypass_approvals.copilot", label: "GitHub Copilot allow all", type: "bool", note: "Runs every tool without asking (--allow-all)." },
    ],
  }],
  plan_create: [{
    id: "plan-create",
    title: "plan_create",
    fields: [
      { path: "tools.plan_create.max_steps", label: "Plan maximum steps", type: "int" },
    ],
  }],
  codemode: [{
    id: "codemode",
    title: "codemode",
    fields: [
      { path: "tools.codemode.timeout", label: "Script timeout", type: "string", duration: true, editor: "duration" },
      { path: "tools.codemode.max_tool_calls", label: "Maximum tool calls per script", type: "int" },
      { path: "tools.codemode.max_parallel_calls", label: "Maximum parallel calls", type: "int" },
      { path: "tools.codemode.max_memory_bytes", label: "Script memory limit", type: "int", editor: "bytes", note: "Most memory one script's JavaScript may keep (default 64 MiB); a script that passes it stops. Approximate, and not a cap on process memory: tool results and the tools' own memory are not counted. Applies to runs that start after saving." },
    ],
  }],
  url_fetch: [{
    id: "url-fetch",
    title: "url_fetch",
    fields: [
      { path: "tools.url_fetch.timeout", label: "URL fetch timeout", type: "string", duration: true, editor: "duration" },
      { path: "tools.url_fetch.max_bytes", label: "URL fetch maximum size", type: "int", editor: "bytes" },
      { path: "tools.url_fetch.max_bytes_download", label: "Download maximum size", type: "int", editor: "bytes" },
    ],
  }],
  web_search: [{
    id: "web-search",
    title: "web_search",
    fields: [
      { path: "tools.web_search.base_url", label: "Web search base URL", type: "string", wide: true },
      { path: "tools.web_search.timeout", label: "Web search timeout", type: "string", duration: true, editor: "duration" },
      { path: "tools.web_search.max_results", label: "Web search maximum results", type: "int" },
    ],
  }],
  bash: [{
    id: "bash",
    title: "bash",
    fields: [
      { path: "tools.bash.timeout", label: "Bash timeout", type: "string", duration: true, editor: "duration" },
      { path: "tools.bash.max_output_bytes", label: "Bash maximum output size", type: "int", editor: "bytes" },
      { path: "tools.bash.deny_paths", label: "Bash denied paths", type: "string_list", wide: true, editor: "rows", placeholder: "~/.ssh", addLabel: "Add path" },
      { path: "tools.bash.path_extra", label: "Bash PATH additions", type: "string_list", wide: true, editor: "rows", placeholder: "/opt/tools/bin", addLabel: "Add directory" },
      { path: "tools.bash.injected_env_vars", label: "Bash injected environment", type: "json", wide: true, editor: "rows", rows: "env", addLabel: "Add variable" },
    ],
  }, elevationGroup("bash", "Linux and macOS: a command the agent marks elevated runs as root after you enter your password, in the chat that started the task or else in a system dialog on this machine.", { client: true, dialog: true })],
  powershell: [{
    id: "powershell",
    title: "powershell",
    fields: [
      { path: "tools.powershell.timeout", label: "PowerShell timeout", type: "string", duration: true, editor: "duration" },
      { path: "tools.powershell.max_output_bytes", label: "PowerShell maximum output size", type: "int", editor: "bytes" },
      { path: "tools.powershell.deny_paths", label: "PowerShell denied paths", type: "string_list", wide: true, editor: "rows", placeholder: "C:\\Users\\me\\.ssh", addLabel: "Add path" },
      { path: "tools.powershell.injected_env_vars", label: "PowerShell injected environment", type: "json", wide: true, editor: "rows", rows: "env", addLabel: "Add variable" },
    ],
  }, elevationGroup("powershell", "Windows: a command the agent marks elevated runs as administrator after you approve the UAC prompt on this machine.")],
};

function channelFields(channel, options = {}) {
  const title = options.title || channel[0].toUpperCase() + channel.slice(1);
  const fields = [];
  if (options.baseURL) fields.push({ path: `${channel}.base_url`, label: "API base", type: "string", wide: true });
  if (options.webhook) {
    fields.push(
      { path: `${channel}.webhook_listen`, label: "Webhook listen address", type: "string", validate: "listen", placeholder: "127.0.0.1:18080" },
      { path: `${channel}.webhook_path`, label: "Webhook path", type: "string" },
    );
  }
  if (options.poll) fields.push({ path: `${channel}.poll_timeout`, label: "Poll timeout", type: "string", duration: true, editor: "duration" });
  fields.push(
    { path: `${channel}.task_timeout`, label: "Task timeout", type: "string", duration: true, editor: "duration", zeroLabel: "Same as run timeout" },
    { path: `${channel}.max_concurrency`, label: "Maximum concurrency", type: "int" },
    { path: `${channel}.serve_listen`, label: "Runtime API listen address", type: "string", validate: "listen", placeholder: "127.0.0.1:8787" },
  );
  return { id: channel, title: `${title} behavior`, fields };
}

export const CHANNEL_CONFIG_GROUPS = [
  channelFields("telegram", { title: "Telegram", poll: true }),
  channelFields("slack", { title: "Slack", baseURL: true }),
  channelFields("line", { title: "LINE", baseURL: true, webhook: true }),
  channelFields("lark", { title: "Lark", baseURL: true }),
  channelFields("mixin", { title: "Mixin", group: false }),
  channelFields("wechat", { title: "WeChat" }),
  channelFields("whatsapp", { title: "WhatsApp" }),
  socialChannelFields("bluesky", "Bluesky"),
];

// Bluesky: direct messages and public mentions, each with its own switch, poll and lists.
function socialChannelFields(channel, title, options = {}) {
  const group = channelFields(channel, { title, baseURL: options.baseURL });
  const ids = { type: "string_list", wide: true, editor: "rows", placeholder: "alice.bsky.social", addLabel: "Add user" };
  group.fields.unshift(
    { path: `${channel}.owners`, label: "Owners (heartbeat notifications)", ...ids },
    { path: `${channel}.dm.enabled`, label: "Answer direct messages", type: "bool" },
    { path: `${channel}.dm.poll_interval`, label: "Direct message poll interval", type: "string", duration: true, editor: "duration", dependsOn: `${channel}.dm.enabled` },
    { path: `${channel}.dm.allowed_user_ids`, label: "Who may send direct messages", ...ids, dependsOn: `${channel}.dm.enabled` },
    { path: `${channel}.mentions.enabled`, label: "Answer public mentions", type: "bool" },
    { path: `${channel}.mentions.poll_interval`, label: "Mention poll interval", type: "string", duration: true, editor: "duration", dependsOn: `${channel}.mentions.enabled` },
    { path: `${channel}.mentions.allowed_user_ids`, label: "Whose mentions are answered", ...ids, dependsOn: `${channel}.mentions.enabled` },
    { path: `${channel}.mentions.blocked_user_ids`, label: "Never answered", ...ids, dependsOn: `${channel}.mentions.enabled` },
    { path: `${channel}.mentions.thread_context_depth`, label: "Posts read above a mention", type: "int", dependsOn: `${channel}.mentions.enabled` },
    { path: `${channel}.mentions.max_reply_posts`, label: "Posts per answer", type: "int", dependsOn: `${channel}.mentions.enabled` },
  );
  return group;
}

// Group trigger fields, shown in the channel's pane under its trigger mode (not in Advanced).
function channelTriggerFields(channel, title) {
  return {
    id: channel,
    title: `${title} group trigger`,
    fields: [
      { path: `${channel}.addressing_confidence_threshold`, label: "Addressing confidence threshold", type: "float", editor: "percent" },
      { path: `${channel}.addressing_interject_threshold`, label: "Addressing interject threshold", type: "float", editor: "percent" },
      { path: `${channel}.record_untriggered`, label: "Record all group messages", type: "bool" },
    ],
  };
}

export const CHANNEL_TRIGGER_CONFIG_GROUPS = [
  channelTriggerFields("telegram", "Telegram"),
  channelTriggerFields("slack", "Slack"),
  channelTriggerFields("line", "LINE"),
  channelTriggerFields("lark", "Lark"),
];

export const SKILLS_CONFIG_GROUPS = [
  {
    id: "skills-auto-extract",
    title: "Automatic skill extraction",
    fields: [
      {
        path: "skills.auto_extract.enabled",
        label: "Suggest reusable skills after complex tasks",
        type: "bool",
        dependsOn: "skills.enabled",
      },
      {
        path: "skills.auto_extract.min_tool_calls",
        label: "Minimum tool calls before suggesting",
        type: "int",
        dependsOn: "skills.auto_extract.enabled",
      },
    ],
  },
];

// Heartbeat is a built-in cron task, so the scheduler switch comes first and gates it.
export const AUTOMATION_CONFIG_GROUPS = [
  {
    id: "automation",
    title: "Automation",
    fields: [
      {
        path: "cron.enabled",
        label: "TODO scheduler",
        type: "bool",
        note: "Runs scheduled and recurring TODOs when they are due. Heartbeat also runs on this scheduler.",
      },
      {
        path: "heartbeat.enabled",
        label: "Heartbeat",
        type: "bool",
        dependsOn: "cron.enabled",
        note: "Wakes Morph at a fixed interval to work through the checks in HEARTBEAT.md.",
      },
      {
        path: "heartbeat.interval",
        label: "Heartbeat interval",
        type: "select",
        options: HEARTBEAT_INTERVAL_OPTIONS,
        allowCustom: true,
        duration: true,
        dependsOn: "heartbeat.enabled",
      },
    ],
  },
];

export const SECURITY_CONFIG_GROUPS = [
  {
    id: "guard-storage",
    title: "Guard details",
    fields: [
      { path: "guard.dir_name", label: "Guard directory name", type: "string" },
      { path: "guard.redaction.patterns", label: "Additional redaction patterns", type: "json", wide: true, editor: "rows", rows: "patterns", addLabel: "Add pattern" },
      { path: "guard.audit.jsonl_path", label: "Audit JSONL path", type: "string", wide: true, placeholder: "<state directory>/<guard directory>/audit/guard_audit.jsonl" },
      { path: "guard.audit.rotate_max_bytes", label: "Audit rotation size", type: "int", editor: "bytes" },
    ],
  },
  {
    id: "administrators",
    title: "Administrators",
    fields: [
      {
        path: "admins",
        label: "Admin identities",
        type: "string_list",
        wide: true,
        editor: "rows",
        rows: "identities",
        platforms: ADMIN_PLATFORM_OPTIONS,
        addLabel: "Add admin",
        note: "People allowed to start Agent pairing in a private chat. Telegram usernames must already be in Contacts.",
      },
    ],
  },
  {
    id: "secret-sources",
    title: "Secret sources",
    fields: [
      { path: "secrets.allow_profiles", label: "Allowed auth profiles", type: "string_list", wide: true, options: [], note: "Auth profiles that tools may use. None are allowed by default." },
      { path: "secrets.aws_secrets_manager.region", label: "AWS Secrets Manager region", type: "select", options: AWS_REGION_OPTIONS, allowCustom: true, placeholder: "Not set" },
      { path: "secrets.aws_secrets_manager.profile", label: "AWS profile", type: "string" },
    ],
  },
];

export const SYSTEM_CONFIG_GROUPS = [
  {
    id: "logging",
    title: "Logging",
    // Two short selects: one row on a phone too.
    paired: true,
    fields: [
      { path: "logging.level", label: "Level", type: "select", options: LOGGING_LEVEL_OPTIONS },
      { path: "logging.format", label: "Format", type: "select", options: ["text", "json"] },
    ],
  },
];

export const SYSTEM_ADVANCED_CONFIG_GROUPS = [
  {
    id: "logging-details",
    title: "Logging details",
    fields: [
      { path: "logging.add_source", label: "Include source location", type: "bool" },
      { path: "logging.file.dir", label: "Log directory", type: "string", wide: true, editor: "directory", placeholder: "<state directory>/logs" },
      { path: "logging.file.max_age", label: "Log retention", type: "string", duration: true, editor: "duration" },
      { path: "logging.include_thoughts", label: "Include thoughts", type: "bool" },
      { path: "logging.include_tool_params", label: "Include tool parameters", type: "bool" },
      { path: "logging.include_skill_contents", label: "Include skill contents", type: "bool" },
      { path: "logging.max_thought_chars", label: "Maximum thought characters", type: "int", dependsOn: "logging.include_thoughts" },
      { path: "logging.max_json_bytes", label: "Maximum JSON size", type: "int", editor: "bytes" },
      { path: "logging.max_string_value_chars", label: "Maximum string characters", type: "int" },
      { path: "logging.max_skill_content_chars", label: "Maximum skill content characters", type: "int", dependsOn: "logging.include_skill_contents" },
      { path: "logging.redact_keys", label: "Additional redacted keys", type: "string_list", wide: true, editor: "rows", placeholder: "session_token", addLabel: "Add key" },
    ],
  },
  {
    id: "paths-storage",
    title: "Paths and storage",
    fields: [
      { path: "workspace_dir", label: "Default workspace directory", type: "string", wide: true, editor: "directory", placeholder: "None. Topics without a workspace have no project directory." },
      { path: "file_state_dir", label: "State directory", type: "string", wide: true, editor: "directory", placeholder: "~/.morph" },
      { path: "file_cache_dir", label: "File cache directory", type: "string", wide: true, editor: "directory", placeholder: "~/.cache/morph" },
      { path: "file_cache.max_age", label: "File cache maximum age", type: "string", duration: true, editor: "duration" },
      { path: "file_cache.max_files", label: "File cache maximum files", type: "int" },
      { path: "file_cache.max_total_bytes", label: "File cache maximum size", type: "int", editor: "bytes" },
      { path: "contacts.dir_name", label: "Contacts directory name", type: "string" },
      { path: "contacts.proactive.failure_cooldown", label: "Contact failure cooldown", type: "string", duration: true, editor: "duration" },
      { path: "tasks.dir_name", label: "Tasks directory name", type: "string" },
      { path: "tasks.persistence_targets", label: "Task persistence targets", type: "string_list", options: TASK_TARGET_OPTIONS, wide: true },
      { path: "stats.llm_usage.retention_days", label: "LLM usage retention (0 keeps all)", type: "int", editor: "days", validate: "days" },
    ],
  },
  {
    id: "runtime-capacity",
    title: "Runtime capacity",
    fields: [
      { path: "server.max_queue", label: "Maximum queued tasks", type: "int" },
      {
        path: "console.max_concurrency",
        label: "Concurrent Console topics",
        type: "int",
        note: "How many topics run a task at once. Tasks in one topic always run in order. Channels and TODO runs have their own limits.",
      },
      { path: "bus.max_inflight", label: "Maximum in-flight bus messages", type: "int" },
      { path: "user_agent", label: "Outbound User-Agent", type: "string", wide: true },
    ],
  },
];

export const REMOTE_CONTROL_CONFIG_GROUPS = [
  {
    id: "incoming-control",
    title: "This Morph",
    note: "Allow another Morph Console or API client to control this Morph through /runtime. Leave the token empty to keep incoming remote control disabled.",
    fields: [
      {
        path: "server.auth_token",
        label: "Incoming access token",
        type: "string",
        secret: true,
        wide: true,
        note: "Clients send this value as a Bearer token. It is separate from Web Console sign-in.",
      },
      {
        path: "server.relay.enabled",
        label: "Enable relay tunnel",
        type: "bool",
        note: "Connect outbound to a self-hosted Morph relay (morph relay serve) so another Morph can reach /runtime across NAT without opening an inbound port. Requires an incoming access token above.",
      },
      {
        path: "server.relay.url",
        label: "Relay server URL",
        type: "string",
        placeholder: "https://relay.example.com",
        dependsOn: "server.relay.enabled",
        note: "Base URL of the relay server.",
      },
      {
        path: "server.relay.endpoint_id",
        label: "Relay endpoint ID",
        type: "string",
        clearable: true,
        placeholder: "Defaults to instance ID",
        dependsOn: "server.relay.enabled",
        note: "Optional custom slug (letters, digits, '-' or '_'). Leave empty to use this Morph's instance ID.",
      },
      {
        path: "server.relay.token",
        label: "Relay registration token",
        type: "string",
        secret: true,
        wide: true,
        dependsOn: "server.relay.enabled",
        note: "Shared registration token configured on morph relay serve. Separate from the incoming access token above.",
      },
    ],
  },
];

export const CONSOLE_DEPLOYMENT_CONFIG_GROUPS = [
  {
    id: "web-console-deployment",
    title: "Web Console",
    note: "Browser entry point and session settings. These do not authenticate Runtime API clients.",
    fields: [
      { path: "console.listen", label: "Listen address", type: "string", validate: "listen", placeholder: "127.0.0.1:9080" },
      { path: "console.base_path", label: "Base path", type: "string", placeholder: "/" },
      {
        path: "console.session_ttl",
        label: "Session inactivity timeout",
        type: "string",
        duration: true,
        editor: "duration",
        note: "Inactivity window before sign-in expires (default 168h / 7 days). Renewed during active use; passive polling and open sockets alone do not extend it.",
      },
      {
        path: "console.static_dir",
        label: "Static files directory",
        type: "string",
        wide: true,
        editor: "directory",
        note: "Optional override for custom Web Console build files.",
      },
      {
        path: "console.away_recap.enabled",
        label: "Away recaps",
        type: "bool",
        note: "Generate a short inline recap when returning to a quiet topic after non-trivial work, and show a digest when returning to Solo.",
      },
      {
        path: "console.away_recap.quiet_minutes",
        label: "Away recap quiet minutes",
        type: "int",
        dependsOn: "console.away_recap.enabled",
        note: "Minutes of inactivity before an away recap or Solo digest is shown (1 to 1440, default 5).",
      },
    ],
  },
];
