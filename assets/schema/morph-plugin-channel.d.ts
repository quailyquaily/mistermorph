// The interface of a plugin that is a messaging channel.
//
// A plugin's manifest declares the channel: "channel": { "id": "...", "entry": "channel.js", ... }.
// The entry is an ES module that exports the functions below, each by name or as a member of its
// default export. Mister Morph calls them; the module talks to the messaging service. See
// docs/plugins.md, "JavaScript channel plugins", and morph-plugin-channel.example.js beside this
// file.
//
// A message comes in when the module calls host.deliver(event) from run(host). The runtime
// decides whether to answer, runs the agent, and calls sendText (and the optional functions) to
// send what the agent says.
//
// A function that throws fails that one action. The error's message is logged with the plugin's
// secrets taken out.

import type { Host, FetchResponse } from "./morph-plugin-host";
export type { Host, FetchInit, FetchResponse } from "./morph-plugin-host";

type MaybePromise<T> = T | Promise<T>;

// ---------------------------------------------------------------------------------------------
// Functions the module exports
// ---------------------------------------------------------------------------------------------

/**
 * Required, unless the channel has the `webhook` capability and exports onWebhook: such a channel
 * may leave run out, and is then "online" for as long as it runs.
 * Connects to the service and stays there, receiving: it calls host.deliver for each
 * message that comes in and host.setStatus as the connection changes. It is not meant to return.
 * When it returns or throws, the runtime calls it again after a wait that grows from one second
 * to two minutes; return `retryAfterMs` to say how long to wait instead.
 */
export function run(host: ChannelHost): Promise<RunResult | void>;

/**
 * Sends a text message to a chat. Required, unless the channel only answers mentions and exports
 * replyMention. The text is already cut to the manifest's `max_text_length`.
 * Return the new message's id so that it can be edited, deleted or answered later.
 */
export function sendText(host: ChannelHost, req: SendTextRequest): MaybePromise<SendTextResult | void>;

/**
 * Optional. Replaces the text of a message the channel sent. With the `edit` and `stream`
 * capabilities, the runtime uses it to show a reply while it is written.
 */
export function editText(host: ChannelHost, req: EditTextRequest): MaybePromise<void>;

/** Optional. Deletes a message the channel sent. */
export function deleteMessage(host: ChannelHost, req: DeleteMessageRequest): MaybePromise<void>;

/**
 * Optional (capability `files`, `photos` or `voice`). Sends a file that is on this machine: upload
 * it with host.uploadMultipart. `req.as` says how: with `files` the agent has the send_file tool
 * ("file"), with `photos` send_photo ("photo"), with `voice` send_voice ("voice").
 */
export function sendFile(host: ChannelHost, req: SendFileRequest): MaybePromise<void>;

/**
 * Optional (capability `typing`). Shows the service's "is typing" sign in a chat. Called when a
 * run starts and again every few seconds while it works. An error is ignored.
 */
export function sendTyping(host: ChannelHost, req: TypingRequest): MaybePromise<void>;

/** Optional (capability `reactions`). Puts an emoji reaction on a message. */
export function addReaction(host: ChannelHost, req: ReactionRequest): MaybePromise<void>;

/**
 * Optional. Downloads one attachment of a message that came in, with host.downloadToCache, and
 * returns what that returned. Called only for a message the agent is going to answer.
 */
export function fetchMedia(host: ChannelHost, item: MediaItem): MaybePromise<DownloadedMedia>;

/**
 * Optional (capability `mentions`). Answers a public mention: an event delivered with
 * `mode: "mention"`. Only the final reply is sent this way; progress, errors and approval
 * requests are never posted in public.
 */
export function replyMention(host: ChannelHost, req: MentionReplyRequest): MaybePromise<void>;

/**
 * Optional. Sends a message that answers nothing: to a contact or chat the agent chooses to
 * write to (the contacts_send tool, a scheduled job). `target` is the contact or chat id with the
 * channel's prefix, `protocol` that prefix and `peerId` the rest.
 */
export function sendProactive(host: ChannelHost, req: ProactiveSendRequest): MaybePromise<void>;

/**
 * Optional. The users the agent's heartbeat notifications go to, when no conversation asked for
 * them: ids as the service knows them, with or without the channel's prefix. It is given no
 * request.
 */
export function notifyTargets(host: ChannelHost): MaybePromise<string[]>;

/**
 * Optional (capability `approvals`). Asks a chat to approve or deny a tool call, with buttons.
 * When someone presses one, the module calls host.deliverApproval. Without this function the
 * request is sent as text with sendText, and answered in text.
 */
export function sendApproval(host: ChannelHost, req: ApprovalPromptRequest): MaybePromise<SendTextResult | void>;

/**
 * Optional (capability `approvals`). Shows how an approval request ended on the message that
 * asked: takes the buttons away and says the outcome. Without it the message is edited with
 * editText, if the channel can edit.
 */
export function updateApproval(host: ChannelHost, req: ApprovalUpdateRequest): MaybePromise<void>;

/**
 * Optional (capability `questions`). Puts a question of the agent's to a chat, with a button for
 * each choice. When someone presses one, the module calls host.deliverQuestion. With this function
 * the agent has the ask_user tool in direct messages with a person. An answer typed in the chat
 * counts as well, unless `choicesOnly` is set. Return the message's id so that it can be updated.
 */
export function sendQuestion(host: ChannelHost, req: QuestionPromptRequest): MaybePromise<SendTextResult | void>;

/**
 * Optional (capability `questions`). Shows how a question ended on the message that asked: takes
 * the buttons away and says the answer, or that none came. Without it the message is edited with
 * editText, if the channel can edit.
 */
export function updateQuestion(host: ChannelHost, req: QuestionUpdateRequest): MaybePromise<void>;

/**
 * Optional (capability `posts`). Publishes a public post, or a thread of them. With it the agent
 * has the channel_post tool, in the owner's conversations and scheduled runs only.
 */
export function createPost(host: ChannelHost, req: PostRequest): MaybePromise<PostResult>;

/**
 * Optional (capability `webhook`). Answers an HTTP request the service sent to
 * /webhooks/channel/<channel id>, or a path below it, on the Console's address or on that of
 * `morph plugins channel --webhook-listen`. Any method is passed on. Nobody has checked who sent
 * it: verify the service's signature here, over `bodyBase64`, before believing a word, and call
 * host.deliver for a message it carries. It has 30 seconds; when it throws or runs out of time
 * the sender is answered 500. A body over 1 MiB is answered 413 and never gets here, and a
 * channel that is not running is answered 404.
 */
export function onWebhook(host: ChannelHost, req: WebhookRequest): MaybePromise<WebhookResponse | void>;

/**
 * Optional (the manifest's `channel.login`). Starts an interactive sign-in and returns what the
 * person is shown: with `"mode": "qr"` a `qrText` to draw as a QR code, with `"mode": "code"` an
 * `authUrl` to open and a `userCode` to type there.
 *
 * The three login functions are not called on the running channel. Each call gets a short-lived
 * host of its own, with the plugin's settings as they are saved (host.config), host.fetch,
 * host.crypto, and a host.storage that is the login's own, apart from the running channel's.
 * Nothing lives from one call to the next but the `state` the functions return, which the
 * runtime keeps and never shows.
 */
export function loginStart(host: Host): MaybePromise<LoginStartResult>;

/**
 * Optional (required with loginStart). Asks the service where the sign-in is. It is called again
 * and again, every two seconds or so, until it returns a status that ends the sign-in
 * (`confirmed`, `expired` or `error`). It may wait on the service (a long poll): a call is stopped
 * after a minute, and one that is to work through a Console that reaches another agent should
 * answer within fifteen seconds.
 * With `confirmed` it returns the credentials, which the runtime saves as the plugin's settings.
 */
export function loginPoll(host: Host, req: LoginPollRequest): MaybePromise<LoginPollResult>;

/**
 * Optional. Signs out at the service, before the runtime clears the settings the manifest's
 * `login.secret_key` and `login.account_key` name. host.config still has the credentials. An
 * error is logged and the settings are cleared all the same.
 */
export function loginLogout(host: Host): MaybePromise<void>;

// ---------------------------------------------------------------------------------------------
// Requests and results
// ---------------------------------------------------------------------------------------------

export interface RunResult {
  /** How long to wait before run is called again, in milliseconds. */
  retryAfterMs?: number;
}

export interface SendTextRequest {
  /** The chat to send to: the `chatId` of the event that is answered. */
  chatId: string;
  text: string;
  /** The id of the message this one answers, when it answers one. */
  replyTo?: string;
  /** The `interactionToken` of the event that is answered, when it had one. */
  interactionToken?: string;
}

export interface SendTextResult {
  /** The id of the message that was sent. */
  messageId?: string;
}

export interface EditTextRequest {
  chatId: string;
  /** The id sendText returned. */
  messageId: string;
  /** The message's whole new text. */
  text: string;
}

export interface DeleteMessageRequest {
  chatId: string;
  messageId: string;
}

export interface SendFileRequest {
  /** The chat to send to. For a file that answers nothing it is the same as `target`. */
  chatId: string;
  /** Set when the file answers nothing, with `protocol` and `peerId`: as in ProactiveSendRequest. */
  target?: string;
  protocol?: string;
  peerId?: string;
  /** Where the file is on this machine. Give it to host.uploadMultipart as `filePath`. */
  path: string;
  /** The name to show for it. */
  name: string;
  /** The file's size in bytes, for a service that asks for it before the upload. */
  size?: number;
  mimeType?: string;
  caption?: string;
  replyTo?: string;
  /**
   * How to send it: as a document ("file", also when left out), as a picture shown in the chat
   * ("photo", capability `photos`) or as a voice message ("voice", capability `voice`).
   */
  as?: "file" | "photo" | "voice";
  /**
   * With "photo": the picture's width and height in pixels, when the file is a PNG, JPEG or GIF
   * the runtime could read them from. A service that wants a picture's size with the message
   * (Mixin) takes them from here; the module cannot read the file itself.
   */
  width?: number;
  height?: number;
}

export interface TypingRequest {
  chatId: string;
}

export interface ReactionRequest {
  chatId: string;
  messageId: string;
  /** The emoji itself, such as "👍". */
  emoji: string;
}

export interface MentionReplyRequest {
  chatId: string;
  /** The id of the post that mentioned the account. */
  replyTo: string;
  text: string;
}

export interface ProactiveSendRequest {
  /** The contact or chat id with the channel's prefix, such as "discord:123". */
  target: string;
  /** The prefix, without the colon. */
  protocol: string;
  /** The id without the prefix. */
  peerId: string;
  /** The text to send. */
  text?: string;
  /** A file on this machine, with its name and caption. Files are sent with sendFile today. */
  filePath?: string;
  fileName?: string;
  caption?: string;
}

export interface ApprovalPromptRequest {
  chatId: string;
  replyTo?: string;
  /** Names the request. Give it back in host.deliverApproval. */
  approvalId: string;
  /** The tool the agent wants to call. */
  toolName?: string;
  /** What is asked, in words, to show above the buttons. */
  text: string;
  /** When the request runs out, as an RFC 3339 time. */
  expiresAt?: string;
}

export interface ApprovalUpdateRequest {
  chatId: string;
  /** The id sendApproval returned. */
  messageId: string;
  approvalId: string;
  approved: boolean;
  /** Who answered, when known. */
  actor?: string;
  /** How it ended, in words, to show in place of the buttons. */
  outcome: string;
}

export interface QuestionPromptRequest {
  chatId: string;
  /** The id of the message the question follows from. */
  replyTo?: string;
  /** Names the question; short and safe in a URL. Give it back in host.deliverQuestion. */
  questionId: string;
  /** What is asked, to show above the buttons. */
  text: string;
  /** True when only a button answers: a typed message does not. */
  choicesOnly?: boolean;
  /** The choices, a button each. Without them the question is answered by typing. */
  options?: QuestionOption[];
}

export interface QuestionOption {
  /** The choice's place in the list, from 0. Give it back as `optionIndex`. */
  index: number;
  /** The button's text. */
  label: string;
  /** More about the choice, to show in the message. */
  description?: string;
}

export interface QuestionUpdateRequest {
  chatId: string;
  /** The id sendQuestion returned. */
  messageId: string;
  questionId: string;
  /** False when the question ran out, or its run ended, without an answer. */
  answered: boolean;
  /** The `index` of the choice that was taken; absent for a typed answer. */
  selectedIndex?: number;
  /** The answer: the choice's label, or what was typed. */
  answerText?: string;
  /** How it ended, in words, to show in place of the buttons. */
  outcome: string;
}

export interface PostRequest {
  /** The post's text; empty when `thread` is given. */
  text?: string;
  /** The texts of a thread, in order. */
  thread?: string[];
  /** The id of a post to answer. */
  replyToId?: string;
  /** The id of a post to quote. */
  quotePostId?: string;
}

export interface WebhookRequest {
  /** "GET", "POST", ... */
  method: string;
  /** What follows /webhooks/channel/<channel id>: "" or, say, "/events". */
  path: string;
  /** The query string as it was sent, without the "?". */
  query: string;
  /** Names are in lower case. A header sent more than once has its values joined with ", ". */
  headers: Record<string, string>;
  /** The body as UTF-8 text. */
  body: string;
  /** The body's exact bytes, in standard base64: what a signature is checked over. */
  bodyBase64: string;
}

/** What onWebhook answers with. Returning nothing answers 200 with "{}". */
export interface WebhookResponse {
  /** 200 unless given; 200 to 599. */
  status?: number;
  /**
   * Without a content-type, a body that is JSON is sent as "application/json" and any other as
   * "text/plain; charset=utf-8".
   */
  headers?: Record<string, string>;
  /** Left out, it is "{}" for a status from 200 to 299 and empty for any other. 204 and 304 send none. */
  body?: string;
}

export interface PostResult {
  /** The ids of the posts that were published, in order. */
  postIds: string[];
  /** The address of the first one. */
  url?: string;
}

export interface LoginStartResult {
  /** What loginPoll needs to go on (a ticket, a device code). Kept by the runtime; never shown. */
  state?: Record<string, unknown>;
  /** The text of the QR code to scan, usually a link. */
  qrText?: string;
  /** An http(s) address for the person to open. */
  authUrl?: string;
  /** The code to type at authUrl. */
  userCode?: string;
  /** A line shown with the code. A secret setting of the plugin it quotes is replaced by [REDACTED], as in qrText, authUrl and userCode. */
  message?: string;
  /** How long the sign-in can be finished, in seconds: ten minutes when left out, and at most. */
  expiresInSec?: number;
}

export interface LoginPollRequest {
  /** The state of the last call that returned one ({} when none did). */
  state: Record<string, unknown>;
  /** The verification code the person typed, after a `need_code`. */
  verifyCode?: string;
}

export interface LoginPollResult {
  /**
   * `wait`: nothing yet. `scanned`: the code was scanned and waits to be confirmed. `need_code`:
   * the person has to type a verification code; the next call brings it as `verifyCode`.
   * `confirmed`: signed in. `expired` and `error` end the sign-in without one.
   */
  status: "wait" | "scanned" | "need_code" | "confirmed" | "expired" | "error";
  /** Replaces the state kept so far (with `wait`, `scanned` and `need_code`). */
  state?: Record<string, unknown>;
  /**
   * A line shown to the person. Every string of the `state` the call was given, the verification
   * code and the plugin's secrets (the ones this result hands over too) are replaced by [REDACTED]
   * in it, at every status, as they are in the message of an error the function throws.
   */
  message?: string;
  /**
   * With `confirmed`: the name of the account. Saved as the manifest's `login.account_key`. The
   * same strings are replaced in it as in `message`: do not keep the account's name in `state`.
   */
  account?: string;
  /**
   * With `confirmed`: settings to save, by the key of a field of the manifest's `config` that is
   * not a secret.
   */
  values?: Record<string, string | number | boolean>;
  /**
   * With `confirmed`: secrets to save, by the key of a `secret` field of the manifest's `config`;
   * the manifest's `login.secret_key` has to be among them. They go to the system keyring like a
   * secret typed in Settings, and are never sent to a browser. A key that is not declared, or of
   * the wrong kind, refuses the whole sign-in.
   */
  secrets?: Record<string, string>;
}

// ---------------------------------------------------------------------------------------------
// What the module tells the runtime
// ---------------------------------------------------------------------------------------------

/** A message that came in, given to host.deliver. */
export interface InboundEvent {
  /**
   * "chat" (the default): a direct message or a group conversation. "mention": a public post that
   * mentions the account, answered with replyMention.
   */
  mode?: "chat" | "mention";
  /** The chat the message is in. Replies are sent to it. */
  chatId: string;
  /** "dm" (the default) or "group". In a group the agent answers only when it is addressed. */
  chatType?: "dm" | "group";
  /** The server or workspace the chat belongs to, when the service has such a thing. */
  guildId?: string;
  /** The message's id. A message delivered twice with one id is handled once. */
  messageId: string;
  /** The id of the message this one answers. */
  replyTo?: string;
  /** Who sent it. With the channel's prefix it is the sender's contact id. */
  senderId: string;
  senderName?: string;
  /**
   * The sender's username on the service, with or without "@", when it has such a thing. A contact
   * written beforehand as "<prefix>:@<username>" becomes this sender's the first time they write,
   * and stays theirs: a username that later changes hands does not reach it.
   */
  senderUsername?: string;
  /** True when another bot sent it. */
  senderIsBot?: boolean;
  /**
   * True when the channel knows the sender for one of the owners its settings name. A direct
   * message from them is the owner's, as it is when `senderId` itself is listed in the
   * `owner_user_ids` setting. For a channel whose owners are written in another form than
   * `senderId` (a handle that has to be resolved). Ignored in groups and public mentions.
   */
  senderIsOwner?: boolean;
  text: string;
  /** Earlier messages of the thread, oldest first, for the agent to read. */
  threadContext?: string[];
  /** True when the message mentions the channel's own account. */
  mentionedSelf?: boolean;
  /** True when the message answers one the channel's own account sent. */
  repliedToSelf?: boolean;
  /** A token the service wants back with the reply (a slash command's). sendText is given it. */
  interactionToken?: string;
  /** When it was sent, as an RFC 3339 time. */
  sentAt?: string;
  /** True for a kind of message the channel cannot read; the sender is told so. */
  unsupported?: boolean;
  /** The message's attachments, not downloaded yet. */
  media?: MediaItem[];
}

/** One attachment of a message, before it is downloaded. fetchMedia is given it back. */
export interface MediaItem {
  id?: string;
  url?: string;
  /**
   * "image": given to the model as a picture. "voice" (a voice message) and "audio" (an audio
   * file): saved as a file and, when llm.routes.transcription is set, transcribed, so a voice
   * message without text is answered too. "file" (also when left out): saved, and its path given
   * to the agent.
   */
  kind?: "image" | "voice" | "audio" | "file";
  name?: string;
  mimeType?: string;
  /** In bytes. One larger than the manifest's `max_file_bytes` is not fetched. */
  size?: number;
  /** Anything else fetchMedia needs to find it. */
  meta?: Record<string, unknown>;
}

/** A file that was downloaded to this machine. */
export interface DownloadedMedia {
  /** Where it is. */
  path: string;
  fileName?: string;
  mimeType?: string;
  size?: number;
  /** The SHA-256 of the file's bytes, in lower-case hex. host.downloadToCache always gives it. */
  sha256?: string;
  /** The MD5 of the file's bytes, in lower-case hex. host.downloadToCache always gives it. */
  md5?: string;
}

/**
 * A press of an approval button, given to host.deliverApproval. Only the sender of the message
 * the task came from decides its approval: a press by anybody else, or without `userId`, is
 * refused (the promise rejects) and the approval stays open.
 */
export interface ApprovalClickEvent {
  /** The `approvalId` sendApproval was given. */
  approvalId: string;
  /** Who pressed, as a `senderId`: written exactly as that person's messages give it. */
  userId: string;
  chatId?: string;
  approved: boolean;
}

/** A press of a question's button, given to host.deliverQuestion. */
export interface QuestionClickEvent {
  /** The `questionId` sendQuestion was given. */
  questionId: string;
  /** The `index` of the choice that was pressed. */
  optionIndex: number;
  /** Who pressed, as a `senderId`. */
  userId: string;
  /** The chat the button is in. When given, a press in another chat than the question's does nothing. */
  chatId?: string;
}

export interface QuestionClickResult {
  /** False when the question is closed: say so to whoever pressed ("This question is closed."). */
  answered: boolean;
}

/** The channel's state, given to host.setStatus and shown in the Console's channel settings. */
export interface StatusReport {
  /** "connecting", "online", or a word of the channel's own for what is wrong ("reauth_needed"). */
  state: string;
  /** The account the channel is signed in as. */
  account?: string;
  /** More about the state, in words. */
  detail?: string;
  extra?: Record<string, unknown>;
}

// ---------------------------------------------------------------------------------------------
// The host of a channel module
// ---------------------------------------------------------------------------------------------

/** The `host` of a channel module: the common one, and what only a channel has. */
export interface ChannelHost extends Host {
  /** The channel as its manifest declares it. */
  readonly channel: {
    readonly id: string;
    readonly title: string;
    readonly maxTextLength: number;
    readonly maxFileBytes: number;
    readonly capabilities: readonly string[];
  };

  /** Hands the runtime a message that came in. */
  deliver(event: InboundEvent): Promise<void>;

  /** Hands the runtime a press of an approval button. */
  deliverApproval(event: ApprovalClickEvent): Promise<void>;

  /** Hands the runtime a press of a question's button, and learns whether it answered the question. */
  deliverQuestion(event: QuestionClickEvent): Promise<QuestionClickResult>;

  /** Says what state the channel is in. */
  setStatus(status: StatusReport): void;

  /**
   * Downloads a file from the service into the agent's file cache, without holding it in memory,
   * and says what its SHA-256 and MD5 are. With `expectedSha256` or `expectedMd5`, a file whose
   * digest is another is deleted and the download rejects. An expected digest that is given but is
   * not one (an empty or blank string and `null` too) rejects before anything is fetched; leave the
   * field out, or `undefined`, to ask for no check.
   */
  downloadToCache(url: string, init?: DownloadInit): Promise<DownloadedMedia>;

  /** Sends a file of this machine to the service as a multipart form, without holding it in memory. */
  uploadMultipart(url: string, init: UploadInit): Promise<Omit<FetchResponse, "headers">>;

  /**
   * Sends a file of this machine to the service as the whole body of a request (an upload URL of
   * S3 or Slack, say), without a multipart form around it and without holding it in memory. The
   * request carries the file's size as its Content-Length.
   */
  uploadFile(url: string, init: RawUploadInit): Promise<FetchResponse>;

  /** Opens a WebSocket. A connection that cannot be opened rejects. */
  openWebSocket(url: string, init?: WebSocketInit): Promise<WebSocketConnection>;
}

export interface DownloadInit {
  headers?: Record<string, string>;
  /** The name to keep the file under. */
  fileName?: string;
  /** The largest file to take, in bytes. */
  maxBytes?: number;
  /** The SHA-256 the file must have: 64 hex characters, in either case. */
  expectedSha256?: string;
  /** The MD5 the file must have: 32 hex characters, in either case. */
  expectedMd5?: string;
}

export interface UploadInit {
  /** POST unless given. */
  method?: string;
  headers?: Record<string, string>;
  /** The name of the form field the file is sent in. */
  fileField?: string;
  /** Where the file is on this machine: a SendFileRequest's `path`. */
  filePath: string;
  fileName?: string;
  mimeType?: string;
  /** The form's other fields. */
  fields?: Record<string, string>;
}

export interface RawUploadInit {
  /** POST unless given; an upload URL that wants PUT says so. */
  method?: string;
  headers?: Record<string, string>;
  /** Where the file is on this machine, in the agent's file cache: a SendFileRequest's `path`. */
  filePath: string;
  /** The Content-Type header. Without it, the one in `headers`, or application/octet-stream. */
  contentType?: string;
  /** How long the request may take, in milliseconds. */
  timeoutMs?: number;
}

export interface WebSocketInit {
  headers?: Record<string, string>;
  /** The subprotocols to offer (Sec-WebSocket-Protocol), the one preferred first. */
  protocols?: string[];
  /**
   * How a binary frame is given: "object", as a WebSocketBinaryFrame. It is the one way there is,
   * and the way without it too; a module that reads binary frames says so with it.
   */
  binaryFrames?: "object";
}

/** A binary frame as `for await` gives it. A text frame is given as its string. */
export interface WebSocketBinaryFrame {
  binary: true;
  /** The frame's bytes, in standard base64 with padding. */
  dataBase64: string;
}

/** What nextFrame gives: a text frame, a binary frame, or `done` when the connection is closed. */
export type WebSocketFrame =
  | { done: false; binary: false; data: string }
  | { done: false; binary: true; dataBase64: string }
  | { done: true };

/**
 * An open WebSocket. `for await (const frame of ws)` reads its frames until it closes: a text
 * frame as a string, a binary frame as a WebSocketBinaryFrame.
 */
export interface WebSocketConnection extends AsyncIterable<string | WebSocketBinaryFrame> {
  /** The subprotocol the service chose of those offered, or "" when it chose none. */
  readonly protocol: string;
  /** Sends a text frame: text as it is, anything else as JSON. */
  send(data: unknown): Promise<void>;
  /** Sends a binary frame of the bytes given in base64 (standard or URL-safe, padded or not). */
  sendBinary(dataBase64: string): Promise<void>;
  /**
   * Closes the connection with a close handshake. The promise settles when the close is over and
   * the connection is gone, also when the service never answered; nothing can be sent meanwhile.
   * A module that may have one connection at a time awaits it before it opens the next.
   */
  close(code?: number, reason?: string): Promise<void>;
  /**
   * The next frame, or `done` when the connection is closed. Frames that came before the
   * connection ended are given first, in order: `done` comes after the last of them.
   */
  nextFrame(): Promise<WebSocketFrame>;
}
