// The Settings page's fixed lists (SettingsView.js): sections, tools, channels and what each
// channel runtime adds.
import type { ImageAsset } from "nsh";
import type { IconName } from "../../components/icons";
import blueskyLogo from "../../assets/images/channels/bluesky.svg";
import discordLogo from "../../assets/images/channels/discord.svg";
import larkLogo from "../../assets/images/channels/lark.svg";
import lineLogo from "../../assets/images/channels/line.svg";
import mixinLogo from "../../assets/images/channels/mixin.svg";
import slackLogo from "../../assets/images/channels/slack.svg";
import telegramLogo from "../../assets/images/channels/telegram.svg";
import wecomLogo from "../../assets/images/channels/wecom.svg";
import wechatLogo from "../../assets/images/channels/wechat.svg";
import whatsappLogo from "../../assets/images/channels/whatsapp.svg";
import xLogo from "../../assets/images/channels/x.svg";

export const CHANNEL_LOGOS: Record<string, ImageAsset> = {
  telegram: telegramLogo,
  slack: slackLogo,
  lark: larkLogo,
  discord: discordLogo,
  mixin: mixinLogo,
  wecom: wecomLogo,
  wechat: wechatLogo,
  whatsapp: whatsappLogo,
  bluesky: blueskyLogo,
  x: xLogo,
  line: lineLogo,
};

export interface ToolItem {
  id: string;
  icon: IconName;
  titleKey: string;
  noteKey: string;
  toggle?: boolean;
}

export const TOOL_ITEMS: ToolItem[] = [
  { id: "read_file", icon: "PhFileText", titleKey: "settings_tool_read_file", noteKey: "settings_tool_note_read_file", toggle: false },
  { id: "write_file", icon: "PhPencilSimpleLine", titleKey: "settings_tool_write_file", noteKey: "settings_tool_note_write_file" },
  { id: "spawn", icon: "PhGitFork", titleKey: "settings_tool_spawn", noteKey: "settings_tool_note_spawn" },
  { id: "coder", icon: "PhCodeBlock", titleKey: "settings_tool_coder", noteKey: "settings_tool_note_coder" },
  { id: "contacts_send", icon: "PhPaperPlaneTilt", titleKey: "settings_tool_contacts_send", noteKey: "settings_tool_note_contacts_send" },
  { id: "agent_send", icon: "PhRobot", titleKey: "settings_tool_agent_send", noteKey: "settings_tool_note_agent_send", toggle: false },
  { id: "job_manage", icon: "PhCalendarCheck", titleKey: "settings_tool_job_manage", noteKey: "settings_tool_note_job_manage" },
  { id: "plan_create", icon: "PhListChecks", titleKey: "settings_tool_plan_create", noteKey: "settings_tool_note_plan_create" },
  { id: "codemode", icon: "PhCode", titleKey: "settings_tool_codemode", noteKey: "settings_tool_note_codemode" },
  { id: "tool_search", icon: "PhBinoculars", titleKey: "settings_tool_tool_search", noteKey: "settings_tool_note_tool_search" },
  { id: "url_fetch", icon: "PhLink", titleKey: "settings_tool_url_fetch", noteKey: "settings_tool_note_url_fetch" },
  { id: "web_search", icon: "PhMagnifyingGlass", titleKey: "settings_tool_web_search", noteKey: "settings_tool_note_web_search" },
  { id: "bash", icon: "PhTerminalWindow", titleKey: "settings_tool_bash", noteKey: "settings_tool_note_bash" },
  { id: "powershell", icon: "PhTerminalWindow", titleKey: "settings_tool_powershell", noteKey: "settings_tool_note_powershell" },
  { id: "image_generate", icon: "PhMagicWand", titleKey: "settings_tool_image_generate", noteKey: "settings_tool_note_image_generate" },
  { id: "image_edit", icon: "PhPaintBrush", titleKey: "settings_tool_image_edit", noteKey: "settings_tool_note_image_edit" },
];

// The Tools page lists tools in these groups, in this order.
export const TOOL_GROUPS = [
  { id: "files", titleKey: "settings_tool_group_files", items: ["read_file", "write_file", "bash", "powershell"] },
  { id: "web", titleKey: "settings_tool_group_web", items: ["url_fetch", "web_search"] },
  { id: "workflow", titleKey: "settings_tool_group_workflow", items: ["plan_create", "job_manage", "codemode", "tool_search"] },
  { id: "delegation", titleKey: "settings_tool_group_delegation", items: ["spawn", "coder"] },
  { id: "messaging", titleKey: "settings_tool_group_messaging", items: ["contacts_send", "agent_send"] },
  { id: "images", titleKey: "settings_tool_group_images", items: ["image_generate", "image_edit"] },
].map((group) => ({
  ...group,
  tools: group.items.map((id) => TOOL_ITEMS.find((item) => item.id === id)).filter(Boolean) as ToolItem[],
}));

export interface ToolChannel {
  id: string;
  title: string;
  icon?: IconName;
  logo?: ImageAsset;
  logoSrc?: string;
  tools: string[];
}

export interface ReadonlyToolItem {
  id: string;
  icon: IconName;
  titleKey?: string;
  noteKey: string;
}

// Tools a channel runtime adds in its own chats. They have no setting: each follows its channel.
// Keep in step with what the runtimes register and with the schema catalog
// (internal/toolschema, cmd/mistermorph/consolecmd/tool_schemas.go).
export const TOOL_CHANNELS: ToolChannel[] = [
  {
    id: "console",
    title: "Console",
    icon: "PhAppWindow",
    tools: ["send_file", "message_react", "ask_user", "channel_post"],
  },
  { id: "telegram", title: "Telegram", logo: telegramLogo, tools: ["send_file", "send_photo", "send_voice", "message_react", "ask_user"] },
  { id: "slack", title: "Slack", logo: slackLogo, tools: ["send_file", "message_react", "ask_user"] },
  { id: "lark", title: "Lark", logo: larkLogo, tools: ["send_file", "send_photo", "send_voice", "message_react"] },
  { id: "mixin", title: "Mixin", logo: mixinLogo, tools: ["send_file", "send_photo", "send_voice"] },
  { id: "discord", title: "Discord", logo: discordLogo, tools: ["send_file", "message_react"] },
  { id: "wechat", title: "WeChat", logo: wechatLogo, tools: ["send_file"] },
  { id: "whatsapp", title: "WhatsApp", logo: whatsappLogo, tools: ["send_file"] },
  { id: "x", title: "X", logo: xLogo, tools: ["channel_post"] },
];

// Cross-channel tools added by messaging and Console runtimes, listed with their supported channels.
export const TOOL_CHANNEL_ITEMS: ReadonlyToolItem[] = [
  { id: "send_file", icon: "PhPaperclip", noteKey: "settings_channel_tool_note_send_file" },
  { id: "send_photo", icon: "PhImage", noteKey: "settings_channel_tool_note_send_photo" },
  { id: "send_voice", icon: "PhMicrophone", noteKey: "settings_channel_tool_note_send_voice" },
  { id: "message_react", icon: "PhSmiley", noteKey: "settings_channel_tool_note_message_react" },
  { id: "ask_user", icon: "PhQuestion", noteKey: "settings_channel_tool_note_ask_user" },
  { id: "channel_post", icon: "PhBroadcast", noteKey: "settings_channel_tool_note_channel_post" },
];

// Console-only tools available in the owner's Console chats (and Solo).
export const TOOL_CONSOLE_ITEMS: ReadonlyToolItem[] = [
  { id: "workspace_list", icon: "PhFolder", noteKey: "settings_console_tool_note_workspace_list" },
  { id: "workspace_use", icon: "PhFolderOpen", noteKey: "settings_console_tool_note_workspace_use" },
  { id: "topic_search", icon: "PhMagnifyingGlass", noteKey: "settings_console_tool_note_topic_search" },
  { id: "topic_read", icon: "PhChats", noteKey: "settings_console_tool_note_topic_read" },
  { id: "work_thread", icon: "PhArrowSquareOut", noteKey: "settings_console_tool_note_work_thread" },
  { id: "skill_install_preview", icon: "PhEye", noteKey: "settings_console_tool_note_skill_install_preview" },
  { id: "skill_install", icon: "PhDownloadSimple", noteKey: "settings_console_tool_note_skill_install" },
  { id: "plugin_install_preview", icon: "PhEye", noteKey: "settings_console_tool_note_plugin_install_preview" },
  { id: "plugin_install", icon: "PhPuzzlePiece", noteKey: "settings_console_tool_note_plugin_install" },
];

export const MANAGED_RUNTIME_ITEMS = [
  { id: "telegram", titleKey: "settings_console_runtime_telegram", noteKey: "settings_console_runtime_note_telegram" },
  { id: "slack", titleKey: "settings_console_runtime_slack", noteKey: "settings_console_runtime_note_slack" },
  { id: "lark", titleKey: "settings_console_runtime_lark", noteKey: "settings_console_runtime_note_lark" },
  { id: "mixin", titleKey: "settings_console_runtime_mixin", noteKey: "settings_console_runtime_note_mixin" },
  { id: "wecom", titleKey: "settings_wecom_title", noteKey: "settings_wecom_note" },
  { id: "wechat", titleKey: "settings_console_runtime_wechat", noteKey: "settings_console_runtime_note_wechat" },
  { id: "whatsapp", titleKey: "settings_console_runtime_whatsapp", noteKey: "settings_console_runtime_note_whatsapp" },
  { id: "bluesky", titleKey: "settings_console_runtime_bluesky", noteKey: "settings_console_runtime_note_bluesky" },
];

// The channels on the Channels page. A channel counts as configured when every credential it needs
// is set, in config or by an environment variable.
export const CHANNEL_ITEMS = [
  { id: "telegram", titleKey: "settings_console_telegram_title", required: ["bot_token"] },
  { id: "slack", titleKey: "settings_console_slack_title", required: ["bot_token", "app_token"] },
  { id: "wecom", titleKey: "settings_wecom_title", required: ["bot_id", "bot_secret"] },
  { id: "wechat", titleKey: "settings_console_wechat_title", required: ["bot_token"] },
  { id: "whatsapp", titleKey: "settings_console_whatsapp_title", required: ["api_token"] },
  { id: "bluesky", titleKey: "settings_console_bluesky_title", required: ["identifier", "app_password"] },
  { id: "lark", titleKey: "settings_console_lark_title", required: ["app_id", "app_secret"] },
  { id: "line", titleKey: "settings_console_line_title", required: ["channel_access_token", "channel_secret"] },
  { id: "mixin", titleKey: "settings_console_mixin_title", required: ["keystore_file"] },
];

export const CHANNEL_GROUP_TRIGGER_VALUES = ["smart", "strict", "talkative"];
export const LOCAL_CONSOLE_ENDPOINT_REF = "ep_console_local";
export const SETTINGS_DEFAULT_SECTION_ID = "persona";
export const SETTINGS_SECTION_IDS = new Set([
  "persona",
  "agent",
  "tools",
  "skills",
  "mcp",
  "plugins",
  "automation",
  "usage",
  "channels",
  "security",
  "audit",
  "console",
  "system",
  "general",
  "shortcuts",
  "credits",
]);
// Sections that were merged into another: their old addresses open the one that holds them now.
export const SETTINGS_SECTION_ALIASES: Record<string, string> = {
  // Running a channel inside Console moved from its own section into the channel's panel.
  runtimes: "channels",
  // Model Routes is a card of Models.
  routes: "agent",
  // Installing as an app is a card of General.
  app: "general",
  // Status (the agent's health and metrics) was at /settings/runtime.
  runtime: "usage",
};
export const UPDATE_RELEASES_URL = "https://mistermorph.com/releases/";

// The section list's groups, in order: the selected agent's settings, what it can use and where it
// can be reached (tools, skills, MCP servers, plugins, channels), the settings of the Morph
// this Console runs (a console endpoint only), and this device's own.
export type SettingsSectionGroup = "agent" | "capabilities" | "server" | "device";
export const SETTINGS_SECTION_GROUPS: { id: SettingsSectionGroup; titleKey: string }[] = [
  { id: "agent", titleKey: "settings_group_agent" },
  { id: "capabilities", titleKey: "settings_group_capabilities" },
  { id: "server", titleKey: "settings_group_server" },
  { id: "device", titleKey: "settings_group_device" },
];

export interface SettingsSection {
  id: string;
  icon: IconName;
  title: string;
  meta?: string;
  saveKind: string;
  group: SettingsSectionGroup;
}
