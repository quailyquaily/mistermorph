// Go prints durations in full ("30m0s"); drop the zero units so they match presets like "30m".
export function compactDuration(value) {
  const text = String(value ?? "").trim();
  if (!/^(\d+h)?(\d+m)?(\d+(\.\d+)?s)?$/.test(text) || text === "") {
    return text;
  }
  const compact = text.replace(/(^|[hm])0s$/, "$1").replace(/(\d+h)0m$/, "$1");
  return compact || "0s";
}

function displayValue(value, field) {
  const type = field.type;
  if (field.duration) {
    return compactDuration(value === undefined || value === null ? "" : value);
  }
  if (type === "string_list") {
    return Array.isArray(value) ? value.map((item) => String(item)).join("\n") : "";
  }
  if (type === "json") {
    return JSON.stringify(value ?? null, null, 2);
  }
  if (type === "bool") {
    return value === true;
  }
  return value === undefined || value === null ? "" : String(value);
}

export function createConfigDraft(values, fields) {
  const source = values && typeof values === "object" ? values : {};
  const draft = {};
  for (const field of Array.isArray(fields) ? fields : []) {
    draft[field.path] = displayValue(source[field.path], field);
  }
  return draft;
}

function parseValue(value, field) {
  if (field.type === "bool") {
    return value === true;
  }
  if (field.type === "int") {
    const text = String(value ?? "").trim();
    if (field.validate === "days" && !/^\d+$/.test(text)) {
      throw new Error(`${field.label || field.path} must be a whole number of days, 0 or more`);
    }
    if (!/^-?\d+$/.test(text)) {
      throw new Error(`${field.label || field.path} must be an integer`);
    }
    const parsed = Number(text);
    if (!Number.isSafeInteger(parsed)) {
      throw new Error(`${field.label || field.path} must be a safe integer`);
    }
    return parsed;
  }
  if (field.type === "float") {
    const text = String(value ?? "").trim();
    const parsed = Number(text);
    if (text === "" || !Number.isFinite(parsed)) {
      throw new Error(`${field.label || field.path} must be a number`);
    }
    return parsed;
  }
  if (field.type === "string_list") {
    const seen = new Set();
    const items = [];
    for (const line of String(value ?? "").split(/\r?\n/)) {
      const item = line.trim();
      if (item === "" || seen.has(item)) {
        continue;
      }
      seen.add(item);
      items.push(item);
    }
    return items;
  }
  if (field.type === "json") {
    try {
      return JSON.parse(String(value ?? ""));
    } catch {
      throw new Error(`${field.label || field.path} must be valid JSON`);
    }
  }
  const text = String(value ?? "").trim();
  if (field.validate === "listen" && text !== "" && !isListenAddress(text)) {
    throw new Error(`${field.label || field.path} must be host:port, like 127.0.0.1:9080 or :8080`);
  }
  return text;
}

// host:port, :port or [ipv6]:port, with a port from 0 to 65535.
export function isListenAddress(text) {
  const match = /^(\[[0-9a-fA-F:.]+\]|[^\s:\[\]]*):(\d{1,5})$/.exec(String(text ?? "").trim());
  return Boolean(match) && Number(match[2]) <= 65535;
}

export function buildConfigUpdate(draft, original, resetPaths, fields) {
  const resets = new Set(Array.isArray(resetPaths) ? resetPaths : []);
  const changes = {};
  for (const field of Array.isArray(fields) ? fields : []) {
    if (resets.has(field.path) || Object.is(draft[field.path], original[field.path])) {
      continue;
    }
    changes[field.path] = parseValue(draft[field.path], field);
  }
  return {
    config_changes: changes,
    reset: [...resets],
  };
}
