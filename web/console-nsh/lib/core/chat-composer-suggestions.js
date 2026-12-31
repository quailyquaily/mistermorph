const COMPOSER_SUGGESTION_LIMIT = 8;

function trimText(value) {
  return String(value || "").trim();
}

function composerTriggerContext(value, selectionStart, commands = []) {
  const text = String(value || "");
  const cursor = Math.max(0, Math.min(Number(selectionStart) || 0, text.length));
  const beforeCursor = text.slice(0, cursor);
  if (/^\/\w+ [\w-]+$/u.test(beforeCursor) && commands?.some((item) => item.value.startsWith(beforeCursor.toLowerCase()))) {
    return { type: "command", trigger: "/", query: beforeCursor.slice(1), start: 0, end: cursor };
  }
  const tokenStart = Math.max(
    beforeCursor.lastIndexOf(" "),
    beforeCursor.lastIndexOf("\n"),
    beforeCursor.lastIndexOf("\t")
  ) + 1;
  const token = beforeCursor.slice(tokenStart);
  if (token.length === 0) {
    return null;
  }
  const trigger = token.charAt(0);
  if (trigger !== "/" && trigger !== "$") {
    return null;
  }
  const query = token.slice(1);
  if (/\s/u.test(query)) {
    return null;
  }
  return {
    type: trigger === "/" ? "command" : "skill",
    trigger,
    query,
    start: tokenStart,
    end: cursor,
  };
}

function normalizeComposerSkillItems(values) {
  if (!Array.isArray(values)) {
    return [];
  }
  const seen = new Set();
  const out = [];
  for (const item of values) {
    const id = trimText(item?.id);
    const name = trimText(item?.name);
    const value = id || name;
    if (!value) {
      continue;
    }
    const key = value.toLowerCase();
    if (seen.has(key)) {
      continue;
    }
    seen.add(key);
    out.push({
      key: `skill:${key}`,
      type: "skill",
      value,
      title: `$${value}`,
      description: trimText(item?.description),
      insertText: `$${value} `,
    });
  }
  return out;
}

function commandKey(value) {
  return String(value || "").trim().toLowerCase().replace(/\s+/gu, ":").replace(/^\/+/u, "");
}

function composerSuggestionInsertText(value) {
  const text = String(value || "").trim();
  return text ? `${text} ` : "";
}

function normalizeComposerCommandItems(values) {
  if (!Array.isArray(values)) {
    return [];
  }
  const seen = new Set();
  const out = [];
  for (const item of values) {
    const value = trimText(item?.value);
    if (!value.startsWith("/")) {
      continue;
    }
    const key = value.toLowerCase();
    if (seen.has(key)) {
      continue;
    }
    seen.add(key);
    const insertText = composerSuggestionInsertText(item?.insertText || item?.insert_text || value);
    if (!insertText) {
      continue;
    }
    out.push({
      key: `command:${commandKey(value)}`,
      type: "command",
      value,
      title: trimText(item?.title) || value,
      description: trimText(item?.description),
      insertText,
    });
  }
  return out;
}

function itemMatchesQuery(item, query) {
  const needle = trimText(query).toLowerCase();
  if (!needle) {
    return true;
  }
  return [item?.value, item?.title, item?.description]
    .some((value) => trimText(value).toLowerCase().includes(needle));
}

function buildComposerSuggestionItems({
  context,
  commands = [],
  skills = [],
  limit = COMPOSER_SUGGESTION_LIMIT,
} = {}) {
  const type = String(context?.type || "");
  if (type !== "command" && type !== "skill") {
    return [];
  }
  const source = type === "command" ? commands : skills;
  const query = String(context?.query || "").toLowerCase();
  return (Array.isArray(source) ? source : [])
    .filter((item) => type === "command"
      ? item.value.includes(" ") === query.includes(" ") && item.value.toLowerCase().startsWith("/" + query)
      : itemMatchesQuery(item, query))
    .slice(0, Math.max(0, Number(limit) || COMPOSER_SUGGESTION_LIMIT));
}

function replaceComposerSuggestionToken(value, range, insertText) {
  const text = String(value || "");
  const start = Math.max(0, Math.min(Number(range?.start) || 0, text.length));
  const end = Math.max(start, Math.min(Number(range?.end) || start, text.length));
  let before = text.slice(0, start);
  let after = text.slice(end);
  const insertion = composerSuggestionInsertText(insertText);
  if (insertion.endsWith(" ") && after.startsWith(" ")) {
    after = after.slice(1);
  }
  if (before.endsWith(" ") && insertion.startsWith(" ")) {
    before = before.slice(0, -1);
  }
  return `${before}${insertion}${after}`;
}

function composerTokenBoundary(text, index) {
  return index <= 0 || /\s/u.test(text.charAt(index - 1));
}

function composerTokenEnd(text, index) {
  let end = index;
  while (end < text.length && !/\s/u.test(text.charAt(end))) {
    end += 1;
  }
  return end;
}

function composerCommandHighlightCandidates(commands) {
  const source = Array.isArray(commands) && commands.length > 0
    ? commands
    : [];
  return source
    .map((item) => trimText(item?.value))
    .filter((value) => value.startsWith("/"))
    .sort((a, b) => b.length - a.length);
}

function matchingComposerCommand(text, index, commands) {
  const lowerText = text.toLowerCase();
  for (const command of composerCommandHighlightCandidates(commands)) {
    const end = index + command.length;
    if (
      lowerText.slice(index, end) === command.toLowerCase() &&
      (end >= text.length || /\s/u.test(text.charAt(end)))
    ) {
      return command;
    }
  }
  return "";
}

function appendComposerHighlightSegment(out, type, text) {
  if (!text) {
    return;
  }
  const previous = out[out.length - 1];
  if (previous?.type === type) {
    previous.text += text;
    return;
  }
  out.push({ type, text });
}

function composerHighlightSegments({
  text: rawText = "",
  commands = [],
} = {}) {
  const text = String(rawText || "");
  const out = [];
  let index = 0;
  while (index < text.length) {
    const char = text.charAt(index);
    if ((char !== "/" && char !== "$") || !composerTokenBoundary(text, index)) {
      appendComposerHighlightSegment(out, "text", char);
      index += 1;
      continue;
    }
    if (char === "/") {
      const command = matchingComposerCommand(text, index, commands);
      if (command) {
        appendComposerHighlightSegment(out, "command", text.slice(index, index + command.length));
        index += command.length;
        continue;
      }
    }
    const end = composerTokenEnd(text, index);
    appendComposerHighlightSegment(out, char === "/" ? "command" : "skill", text.slice(index, end));
    index = end;
  }
  return out.length ? out : [{ type: "text", text: "" }];
}

export {
  buildComposerSuggestionItems,
  composerHighlightSegments,
  composerSuggestionInsertText,
  composerTriggerContext,
  normalizeComposerCommandItems,
  normalizeComposerSkillItems,
  replaceComposerSuggestionToken,
};
