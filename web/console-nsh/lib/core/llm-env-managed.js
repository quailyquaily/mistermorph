const LLM_ENV_MANAGED_SECRET_FIELDS = new Set([
  "api_key",
  "bedrock_aws_key",
  "bedrock_aws_secret",
  "cloudflare_api_token",
]);

function llmEnvEntry(envManaged, field) {
  const key = String(field || "").trim();
  if (!key || !envManaged || typeof envManaged !== "object") {
    return null;
  }
  const entry = envManaged[key];
  return entry && typeof entry === "object" ? entry : null;
}

function llmFieldEnvName(envManaged, field) {
  const entry = llmEnvEntry(envManaged, field);
  return typeof entry?.env_name === "string" ? entry.env_name : "";
}

function llmFieldEnvValue(envManaged, field) {
  const entry = llmEnvEntry(envManaged, field);
  return typeof entry?.value === "string" ? entry.value.trim() : "";
}

function llmFieldEnvRawValue(envManaged, field) {
  const entry = llmEnvEntry(envManaged, field);
  return typeof entry?.raw_value === "string" ? entry.raw_value.trim() : "";
}

function isLLMFieldEnvManaged(envManaged, field) {
  return llmFieldEnvName(envManaged, field) !== "";
}

// A field config.yaml takes from outside: the environment, or a ${ENV} or AWS Secrets Manager
// reference. The server keeps it as config.yaml has it.
function isLLMFieldManaged(envManaged, field) {
  const entry = llmEnvEntry(envManaged, field);
  if (!entry) {
    return false;
  }
  return [entry.env_name, entry.source, entry.raw_value].some((value) => typeof value === "string" && value.trim() !== "");
}

// Blanks each of fields in payload, a save's clear of credentials the provider does not use. A
// managed field is left out: it is not the Console's to clear, and the server refuses the clear.
function clearUnmanagedLLMFields(payload, envManaged, fields) {
  for (const field of fields) {
    if (!isLLMFieldManaged(envManaged, field)) {
      payload[field] = "";
    }
  }
  return payload;
}

// A field the process environment sets whatever config.yaml says, apart from one config.yaml points
// at a ${ENV} placeholder. A server of an earlier version does not tell them apart: none counts.
function isLLMFieldSetByEnvironment(envManaged, field) {
  return llmEnvEntry(envManaged, field)?.from_environment === true;
}

// Codex sends a key it holds in place of the account's sign-in, so a save switching to it clears
// the key, a ${...} placeholder included; only a key the environment sets is not the Console's to
// clear. The other fields go as clearUnmanagedLLMFields has them.
function clearCodexLLMFields(payload, envManaged, fields) {
  for (const field of fields) {
    if (field === "api_key" ? !isLLMFieldSetByEnvironment(envManaged, field) : !isLLMFieldManaged(envManaged, field)) {
      payload[field] = "";
    }
  }
  return payload;
}

function llmFieldValue(form, envManaged, field) {
  const key = String(field || "").trim();
  if (!key) {
    return "";
  }
  if (isLLMFieldEnvManaged(envManaged, key)) {
    return llmFieldEnvValue(envManaged, key);
  }
  const value = form && typeof form === "object" ? form[key] : "";
  return typeof value === "string" ? value.trim() : "";
}

function hasLLMFieldValue(form, envManaged, field) {
  return llmFieldValue(form, envManaged, field) !== "" || isLLMFieldEnvManaged(envManaged, field);
}

function llmFieldManagedDisplayValue(form, envManaged, field) {
  const envValue = llmFieldEnvValue(envManaged, field);
  if (envValue !== "") {
    return envValue;
  }
  const key = String(field || "").trim();
  if (LLM_ENV_MANAGED_SECRET_FIELDS.has(key)) {
    return "";
  }
  return isLLMFieldEnvManaged(envManaged, key) ? llmFieldValue(form, envManaged, key) : "";
}

function llmFieldManagedHeadline(form, envManaged, field) {
  const envName = llmFieldEnvName(envManaged, field);
  if (!envName) {
    return "";
  }
  const value = llmFieldManagedDisplayValue(form, envManaged, field);
  return value === "" ? envName : `${envName}=${value}`;
}

export {
  clearCodexLLMFields,
  clearUnmanagedLLMFields,
  hasLLMFieldValue,
  isLLMFieldEnvManaged,
  isLLMFieldManaged,
  isLLMFieldSetByEnvironment,
  llmFieldEnvName,
  llmFieldEnvRawValue,
  llmFieldEnvValue,
  llmFieldManagedDisplayValue,
  llmFieldManagedHeadline,
  llmFieldValue,
};
