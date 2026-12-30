package agentdb

import (
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
	"github.com/quailyquaily/mistermorph/internal/stateimport"
)

// Migrations returns a copy of agent.db's ordered schema migrations.
func Migrations() []sqlitedb.Migration {
	return migrations()
}

// The schema of agent.db, in the order it was added. A released step never changes: add a new one.
func migrations() []sqlitedb.Migration {
	return []sqlitedb.Migration{
		{Name: "create meta, Console sessions, Agent Link peers and topic state", SQL: stateimport.MetaTableSQL + smallStateSQL},
		{Name: "create identity and heartbeat workflows", SQL: personaSQL},
		{Name: "create cron tasks", SQL: cronSQL},
		{Name: "create contacts and the contacts bus inbox and outbox", SQL: contactsSQL},
		{Name: "create the config tables", SQL: configSQL},
		{Name: "create jobs", SQL: jobsSQL},
		{Name: "give jobs triggers and uses", SQL: jobTriggersSQL},
		{Name: "create job runs", SQL: jobRunsSQL},
		{Name: "give job runs their task record", SQL: jobRunTaskSQL},
		{Name: "create workspace uses", SQL: workspaceUsesSQL},
		{Name: "create the models last set per inference provider", SQL: providerModelsSQL},
		{Name: "create role sets and roles", SQL: roleSetsSQL},
		{Name: "give the models last set per inference provider their API base", SQL: providerAPIBasesSQL},
		{Name: "let the route table hold every route purpose", SQL: openRoutePurposesSQL},
		{Name: "give jobs a direct coder", SQL: jobCoderSQL},
		{Name: "give roles their tools", SQL: roleToolsSQL},
		{Name: "create Console devices and give sessions their device", SQL: consoleDevicesSQL},
		{Name: "give Console devices their trust", SQL: consoleDeviceTrustSQL},
		{Name: "create Console E2EE pairing codes and mark paired devices", SQL: consolePairingSQL},
		{Name: "create topic recaps", SQL: topicRecapsSQL},
		{Name: "create skill suggestions and extraction state", SQL: skillSuggestionsSQL},
		{Name: "create managed worktrees", SQL: managedWorktreesSQL},
		{Name: "gate untrusted managed worktrees", SQL: managedWorktreeTrustSQL},
	}
}

// consolePairingSQL: active and recently retired connectCodes for morph-relay-e2e/v1 pairing,
// kept outside config.yaml so config_get and file tools never expose them, plus a paired mark on
// console_devices so paired phones are visible and revocable even on a passwordless Desktop Console.
const consolePairingSQL = `
CREATE TABLE console_pairing_codes (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	status     TEXT NOT NULL CHECK (status IN ('active', 'retired')),
	code       TEXT NOT NULL,
	routing_id TEXT NOT NULL UNIQUE,
	created_at TEXT NOT NULL,
	retired_at TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX console_pairing_codes_by_status ON console_pairing_codes (status, retired_at DESC, id DESC);

CREATE TABLE console_pairing_revoked_clients (
	routing_id TEXT NOT NULL,
	client_key TEXT NOT NULL,
	revoked_at TEXT NOT NULL,
	PRIMARY KEY (routing_id, client_key)
);

ALTER TABLE console_devices ADD COLUMN paired INTEGER NOT NULL DEFAULT 0 CHECK (paired IN (0, 1));
`

// topicRecapsSQL: inline away recaps generated for Console topics after a quiet period, anchored
// after a task ID without mutating task journal records.
const topicRecapsSQL = `
CREATE TABLE topic_recaps (
	id            TEXT PRIMARY KEY,
	topic_id      TEXT NOT NULL,
	after_task_id TEXT NOT NULL,
	ask           TEXT NOT NULL,
	recap         TEXT NOT NULL,
	model         TEXT DEFAULT '',
	created_at    TEXT NOT NULL,
	UNIQUE (topic_id, after_task_id)
);
CREATE INDEX topic_recaps_by_topic_created ON topic_recaps (topic_id, created_at);
`

// consoleDevicesSQL: the devices that are logged in to the Console. A session belongs to one device;
// a session from before this step gets a device of its own, without a name.
//
// client_key is the SHA-256 of the id a client keeps for itself, so its next login is the same
// device; it is "" for a client that names none, whose every login is a device of its own.
const consoleDevicesSQL = `
CREATE TABLE console_devices (
	id           TEXT PRIMARY KEY,
	client_key   TEXT NOT NULL DEFAULT '',
	name         TEXT NOT NULL DEFAULT '',
	platform     TEXT NOT NULL DEFAULT '',
	user_agent   TEXT NOT NULL DEFAULT '',
	last_ip      TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	last_seen_at TEXT NOT NULL
);
CREATE UNIQUE INDEX console_devices_by_client_key ON console_devices (client_key) WHERE client_key <> '';

ALTER TABLE console_sessions ADD COLUMN device_id TEXT NOT NULL DEFAULT '';
UPDATE console_sessions SET device_id = lower(hex(randomblob(12)));
INSERT INTO console_devices (id, created_at, last_seen_at)
	SELECT device_id, created_at, created_at FROM console_sessions;
CREATE INDEX console_sessions_by_device ON console_sessions (device_id);
`

// consoleDeviceTrustSQL: a device the owner trusts logs in again with a key it holds, without the
// password. trust_key is its public key (base64 of the DER SubjectPublicKeyInfo), "" for a device
// that is not trusted; the trust ends at trust_expires_at.
const consoleDeviceTrustSQL = `
ALTER TABLE console_devices ADD COLUMN trust_key TEXT NOT NULL DEFAULT '';
ALTER TABLE console_devices ADD COLUMN trusted_at TEXT NOT NULL DEFAULT '';
ALTER TABLE console_devices ADD COLUMN trust_expires_at TEXT NOT NULL DEFAULT '';
`

// smallStateSQL: Console sessions, Agent Link peers, topic state (§4 to §6 of the design).
const smallStateSQL = `
CREATE TABLE console_sessions (
	token_hash TEXT PRIMARY KEY,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL
);
CREATE INDEX console_sessions_by_expiry ON console_sessions (expires_at);

CREATE TABLE agentlink_peers (
	instance_id TEXT PRIMARY KEY,
	agent_name  TEXT NOT NULL DEFAULT '',
	last_seen   TEXT NOT NULL
);

CREATE TABLE topic_contexts (
	conversation_key            TEXT PRIMARY KEY,
	topic_id                    TEXT NOT NULL DEFAULT '',
	runtime                     TEXT NOT NULL DEFAULT '',
	model                       TEXT NOT NULL DEFAULT '',
	normalized_model            TEXT NOT NULL DEFAULT '',
	context_window_tokens       INTEGER NOT NULL DEFAULT 0,
	context_window_source       TEXT NOT NULL DEFAULT '',
	used_input_tokens           INTEGER NOT NULL DEFAULT 0,
	cached_input_tokens         INTEGER NOT NULL DEFAULT 0,
	cache_creation_input_tokens INTEGER NOT NULL DEFAULT 0,
	usage_ratio                 REAL NOT NULL DEFAULT 0,
	last_run_id                 TEXT NOT NULL DEFAULT '',
	last_origin_event_id        TEXT NOT NULL DEFAULT '',
	updated_at                  TEXT NOT NULL
);
CREATE INDEX topic_contexts_by_topic ON topic_contexts (topic_id) WHERE topic_id != '';

CREATE TABLE topic_context_snapshots (
	conversation_key TEXT PRIMARY KEY,
	topic_id         TEXT NOT NULL DEFAULT '',
	run_id           TEXT NOT NULL DEFAULT '',
	model            TEXT NOT NULL DEFAULT '',
	captured_at      TEXT NOT NULL,
	snapshot         TEXT NOT NULL,
	request          BLOB
);
CREATE INDEX topic_context_snapshots_by_topic ON topic_context_snapshots (topic_id) WHERE topic_id != '';

CREATE TABLE workspace_attachments (
	scope_key     TEXT PRIMARY KEY,
	workspace_dir TEXT NOT NULL,
	updated_at    TEXT NOT NULL
);
`

// personaSQL: the identity, soul included, and the heartbeat workflows (§1).
const personaSQL = `
CREATE TABLE identity (
	id         INTEGER PRIMARY KEY CHECK (id = 1),
	name       TEXT NOT NULL DEFAULT '',
	name_alts  TEXT NOT NULL DEFAULT '[]',
	creature   TEXT NOT NULL DEFAULT '',
	vibe       TEXT NOT NULL DEFAULT '',
	emoji      TEXT NOT NULL DEFAULT '',
	soul       TEXT NOT NULL DEFAULT '',
	extra      TEXT NOT NULL DEFAULT '{}',
	updated_at TEXT NOT NULL,
	updated_by TEXT NOT NULL DEFAULT ''
);

CREATE TABLE heartbeat_workflows (
	id           TEXT PRIMARY KEY,
	position     INTEGER NOT NULL,
	title        TEXT NOT NULL,
	instructions TEXT NOT NULL,
	enabled      INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL
);
CREATE INDEX heartbeat_workflows_by_position ON heartbeat_workflows (position);
`

// cronSQL: the TODO list (§3), as versions before the jobs table kept it. The job store imports
// these rows once into jobs (internal/cron) and leaves them as they are; nothing writes them now.
const cronSQL = `
CREATE TABLE cron_tasks (
	id              TEXT PRIMARY KEY,
	position        INTEGER NOT NULL,
	title           TEXT NOT NULL DEFAULT '',
	enabled         INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	at              TEXT NOT NULL DEFAULT '',
	cron            TEXT NOT NULL DEFAULT '',
	tz              TEXT NOT NULL DEFAULT '',
	content         TEXT NOT NULL,
	chat_id         TEXT NOT NULL DEFAULT '',
	mention         TEXT NOT NULL DEFAULT '',
	llm_profile     TEXT NOT NULL DEFAULT '',
	workspace_dir   TEXT NOT NULL DEFAULT '',
	bash_env        TEXT NOT NULL DEFAULT '[]',
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL,
	last_run_at     TEXT,
	last_run_status TEXT NOT NULL DEFAULT '',
	CHECK ((at = '') <> (cron = ''))
);
CREATE INDEX cron_tasks_by_position ON cron_tasks (position);
`

// contactsSQL: contacts, their channel handles, and the bus inbox and outbox (§2).
const contactsSQL = `
CREATE TABLE contacts (
	contact_id          TEXT PRIMARY KEY,
	status              TEXT NOT NULL CHECK (status IN ('active', 'inactive')),
	kind                TEXT NOT NULL CHECK (kind IN ('human', 'agent')),
	channel             TEXT NOT NULL DEFAULT '',
	nickname            TEXT NOT NULL DEFAULT '',
	paired              INTEGER NOT NULL DEFAULT 0 CHECK (paired IN (0, 1)),
	owner               INTEGER NOT NULL DEFAULT 0 CHECK (owner IN (0, 1)),
	deactivated_by      TEXT NOT NULL DEFAULT '',
	cooldown_until      TEXT,
	last_interaction_at TEXT,
	created_at          TEXT NOT NULL,
	updated_at          TEXT NOT NULL
);
CREATE INDEX contacts_by_status ON contacts (status, last_interaction_at DESC);
CREATE INDEX contacts_by_kind ON contacts (kind) WHERE status = 'active';

CREATE TABLE contact_handles (
	contact_id TEXT NOT NULL REFERENCES contacts (contact_id) ON DELETE CASCADE,
	field      TEXT NOT NULL,
	value      TEXT NOT NULL,
	position   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (contact_id, field, value)
);
CREATE INDEX contact_handles_lookup ON contact_handles (field, value);

CREATE TABLE contact_bus_inbox (
	channel             TEXT NOT NULL,
	platform_message_id TEXT NOT NULL,
	conversation_key    TEXT NOT NULL DEFAULT '',
	seen_at             TEXT NOT NULL,
	PRIMARY KEY (channel, platform_message_id)
);
CREATE INDEX contact_bus_inbox_by_seen ON contact_bus_inbox (seen_at);

CREATE TABLE contact_bus_outbox (
	channel         TEXT NOT NULL,
	idempotency_key TEXT NOT NULL,
	contact_id      TEXT NOT NULL DEFAULT '',
	peer_id         TEXT NOT NULL DEFAULT '',
	item_id         TEXT NOT NULL DEFAULT '',
	content_type    TEXT NOT NULL DEFAULT '',
	payload         BLOB,
	file            TEXT,
	status          TEXT NOT NULL CHECK (status IN ('pending', 'sent', 'failed')),
	attempts        INTEGER NOT NULL DEFAULT 0,
	accepted        INTEGER NOT NULL DEFAULT 0 CHECK (accepted IN (0, 1)),
	deduped         INTEGER NOT NULL DEFAULT 0 CHECK (deduped IN (0, 1)),
	last_error      TEXT NOT NULL DEFAULT '',
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL,
	last_attempt_at TEXT,
	sent_at         TEXT,
	PRIMARY KEY (channel, idempotency_key)
);
CREATE INDEX contact_bus_outbox_pending ON contact_bus_outbox (status, updated_at) WHERE status = 'pending';
`

// configSQL: the config (§7).
const configSQL = `
CREATE TABLE settings (
	path       TEXT PRIMARY KEY,
	kind       TEXT NOT NULL CHECK (kind IN ('string', 'duration', 'bool', 'int', 'float',
	                                          'string_list', 'string_map', 'json')),
	value      TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	updated_by TEXT NOT NULL DEFAULT ''
);

CREATE TABLE llm_profiles (
	name                    TEXT PRIMARY KEY,
	position                INTEGER NOT NULL,
	description             TEXT NOT NULL DEFAULT '',
	abilities               TEXT NOT NULL DEFAULT '[]',
	inference_provider      TEXT NOT NULL DEFAULT '',
	provider                TEXT NOT NULL DEFAULT '',
	endpoint                TEXT NOT NULL DEFAULT '',
	api_key                 TEXT NOT NULL DEFAULT '',
	model                   TEXT NOT NULL DEFAULT '',
	supports_image_parts    INTEGER CHECK (supports_image_parts IN (0, 1)),
	context_window_tokens   INTEGER,
	headers                 TEXT NOT NULL DEFAULT '{}',
	cache_ttl               TEXT NOT NULL DEFAULT '',
	cache_key_prefix        TEXT NOT NULL DEFAULT '',
	request_timeout         TEXT NOT NULL DEFAULT '',
	tools_emulation_mode    TEXT NOT NULL DEFAULT '',
	temperature             REAL,
	reasoning_effort        TEXT NOT NULL DEFAULT '',
	reasoning_budget_tokens INTEGER,
	provider_options        TEXT NOT NULL DEFAULT '{}',
	updated_at              TEXT NOT NULL,
	updated_by              TEXT NOT NULL DEFAULT ''
);

CREATE TABLE llm_routes (
	purpose           TEXT PRIMARY KEY CHECK (purpose IN ('main_loop', 'decision', 'addressing', 'awareness',
	                                                     'heartbeat', 'think', 'plan_create', 'image',
	                                                     'transcription')),
	profile           TEXT NOT NULL DEFAULT '',
	fallback_profiles TEXT NOT NULL DEFAULT '[]',
	updated_at        TEXT NOT NULL,
	updated_by        TEXT NOT NULL DEFAULT ''
);
CREATE TABLE llm_route_candidates (
	purpose  TEXT NOT NULL REFERENCES llm_routes (purpose) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	profile  TEXT NOT NULL,
	weight   INTEGER NOT NULL DEFAULT 1 CHECK (weight >= 0),
	PRIMARY KEY (purpose, position)
);

CREATE TABLE mcp_servers (
	name          TEXT PRIMARY KEY,
	position      INTEGER NOT NULL,
	enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	on_demand     INTEGER NOT NULL DEFAULT 0 CHECK (on_demand IN (0, 1)),
	description   TEXT NOT NULL DEFAULT '',
	type          TEXT NOT NULL DEFAULT 'stdio' CHECK (type IN ('stdio', 'http')),
	command       TEXT NOT NULL DEFAULT '',
	args          TEXT NOT NULL DEFAULT '[]',
	env           TEXT NOT NULL DEFAULT '{}',
	url           TEXT NOT NULL DEFAULT '',
	headers       TEXT NOT NULL DEFAULT '{}',
	allowed_tools TEXT NOT NULL DEFAULT '[]',
	updated_at    TEXT NOT NULL,
	updated_by    TEXT NOT NULL DEFAULT ''
);

CREATE TABLE console_endpoints (
	name       TEXT PRIMARY KEY,
	position   INTEGER NOT NULL,
	url        TEXT NOT NULL,
	auth_token TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL,
	updated_by TEXT NOT NULL DEFAULT ''
);

CREATE TABLE auth_profiles (
	name              TEXT PRIMARY KEY,
	credential_kind   TEXT NOT NULL DEFAULT '',
	credential_secret TEXT NOT NULL DEFAULT '',
	allow             TEXT NOT NULL DEFAULT '{}',
	bindings          TEXT NOT NULL DEFAULT '{}',
	updated_at        TEXT NOT NULL,
	updated_by        TEXT NOT NULL DEFAULT ''
);
`

// jobsSQL: the job list (the TODO list), which the scheduler, the Console and job_manage share. It
// replaces cron_tasks: internal/cron imports the earlier stores into it once (jobs.db of an earlier
// build, cron_tasks, cron.yaml). A job's ID never changes; its runs have IDs of their own.
const jobsSQL = `
CREATE TABLE jobs (
	id              TEXT PRIMARY KEY,
	position        INTEGER NOT NULL,
	title           TEXT NOT NULL DEFAULT '',
	enabled         INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	at              TEXT NOT NULL DEFAULT '',
	cron            TEXT NOT NULL DEFAULT '',
	tz              TEXT NOT NULL DEFAULT '',
	content         TEXT NOT NULL,
	chat_id         TEXT NOT NULL DEFAULT '',
	mention         TEXT NOT NULL DEFAULT '',
	llm_profile     TEXT NOT NULL DEFAULT '',
	workspace_dir   TEXT NOT NULL DEFAULT '',
	bash_env        TEXT NOT NULL DEFAULT '[]',
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL,
	last_run_at     TEXT,
	last_run_status TEXT NOT NULL DEFAULT '',
	CHECK (id <> ''),
	CHECK ((at = '') <> (cron = ''))
);
CREATE INDEX jobs_by_position ON jobs (position);
`

// jobTriggersSQL: a job's triggers (the ways it starts: schedules, a poke, a message), the jobs it
// uses and how those join, each a JSON list as bash_env is. at, cron and tz stay, as the first
// schedule trigger's, for clients that know only them; a job no schedule starts has neither, so
// the table is rebuilt without the check that it has one. A row whose triggers is '[]' is one
// written before triggers: its at or cron is its schedule trigger (see internal/cron).
const jobTriggersSQL = `
CREATE TABLE jobs_next (
	id              TEXT PRIMARY KEY,
	position        INTEGER NOT NULL,
	title           TEXT NOT NULL DEFAULT '',
	enabled         INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	at              TEXT NOT NULL DEFAULT '',
	cron            TEXT NOT NULL DEFAULT '',
	tz              TEXT NOT NULL DEFAULT '',
	content         TEXT NOT NULL,
	chat_id         TEXT NOT NULL DEFAULT '',
	mention         TEXT NOT NULL DEFAULT '',
	llm_profile     TEXT NOT NULL DEFAULT '',
	workspace_dir   TEXT NOT NULL DEFAULT '',
	bash_env        TEXT NOT NULL DEFAULT '[]',
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL,
	last_run_at     TEXT,
	last_run_status TEXT NOT NULL DEFAULT '',
	triggers        TEXT NOT NULL DEFAULT '[]',
	uses            TEXT NOT NULL DEFAULT '[]',
	join_mode       TEXT NOT NULL DEFAULT '' CHECK (join_mode IN ('', 'all', 'any')),
	CHECK (id <> ''),
	CHECK (at = '' OR cron = '')
);
INSERT INTO jobs_next (id, position, title, enabled, at, cron, tz, content, chat_id, mention, llm_profile,
	workspace_dir, bash_env, created_at, updated_at, last_run_at, last_run_status)
	SELECT id, position, title, enabled, at, cron, tz, content, chat_id, mention, llm_profile,
		workspace_dir, bash_env, created_at, updated_at, last_run_at, last_run_status FROM jobs;
DROP TABLE jobs;
ALTER TABLE jobs_next RENAME TO jobs;
CREATE INDEX jobs_by_position ON jobs (position);
`

// jobRunsSQL: every run of a job, with what started it. A run keeps its row after its job is
// deleted, so there is no foreign key; internal/cron bounds how many are kept. origin_run_id is
// the run that started the chain of jobs the run belongs to (its own ID when it started one), and
// chain_depth its place in that chain, from 1.
const jobRunsSQL = `
CREATE TABLE job_runs (
	seq           INTEGER PRIMARY KEY AUTOINCREMENT,
	run_id        TEXT NOT NULL UNIQUE,
	job_id        TEXT NOT NULL,
	status        TEXT NOT NULL CHECK (status IN ('queued', 'running', 'done', 'failed', 'canceled', 'skipped')),
	queued_at     TEXT NOT NULL,
	started_at    TEXT,
	finished_at   TEXT,
	error         TEXT NOT NULL DEFAULT '',
	cause_kind    TEXT NOT NULL DEFAULT '',
	trigger_id    TEXT NOT NULL DEFAULT '',
	from_job_id   TEXT NOT NULL DEFAULT '',
	origin_run_id TEXT NOT NULL DEFAULT '',
	note          TEXT NOT NULL DEFAULT '',
	chain_depth   INTEGER NOT NULL DEFAULT 1,
	CHECK (run_id <> ''),
	CHECK (job_id <> '')
);
CREATE INDEX job_runs_by_job ON job_runs (job_id, seq);
CREATE INDEX job_runs_by_origin ON job_runs (origin_run_id);
CREATE INDEX job_runs_by_queued ON job_runs (queued_at);
`

// jobRunTaskSQL: task_id is the ID of the task record a run wrote under its job's topic, which
// keeps the run's output; empty for a run that never started or wrote none.
const jobRunTaskSQL = `
ALTER TABLE job_runs ADD COLUMN task_id TEXT NOT NULL DEFAULT '';
`

// workspaceUsesSQL: when each workspace was last used by a run (its topic's workspace when a
// Console task starts, or one a task switched to with workspace_use), for workspace_list's recent
// workspaces. internal/workspace bounds how many rows are kept.
const workspaceUsesSQL = `
CREATE TABLE workspace_uses (
	workspace_dir TEXT PRIMARY KEY,
	used_at       TEXT NOT NULL
);
CREATE INDEX workspace_uses_by_time ON workspace_uses (used_at DESC);
`

// providerModelsSQL: the model last set for each inference provider (internal/configstore records
// it as the config is saved), so the Console can fill it in when the provider is chosen again.
const providerModelsSQL = `
CREATE TABLE llm_provider_models (
	inference_provider TEXT PRIMARY KEY,
	model              TEXT NOT NULL,
	updated_at         TEXT NOT NULL,
	CHECK (inference_provider <> ''),
	CHECK (model <> '')
);
`

// providerAPIBasesSQL: beside the model last set for each inference provider, the API base last set
// for it (NULL when none was), filled in like the model when the provider is chosen again.
const providerAPIBasesSQL = `
ALTER TABLE llm_provider_models ADD COLUMN api_base TEXT;
`

// roleSetsSQL: the owner's role sets (internal/rolesets): the sets made from nothing and the
// templates the owner changed, each with its roles in order. A row with deleted = 1 is a template
// the owner deleted, kept so that the template stays gone; it has no roles.
const roleSetsSQL = `
CREATE TABLE role_sets (
	id         TEXT PRIMARY KEY CHECK (id <> ''),
	position   INTEGER NOT NULL,
	name       TEXT NOT NULL DEFAULT '',
	template   TEXT NOT NULL DEFAULT '',
	deleted    INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1)),
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE roles (
	set_id        TEXT NOT NULL REFERENCES role_sets (id) ON DELETE CASCADE,
	id            TEXT NOT NULL CHECK (id <> ''),
	position      INTEGER NOT NULL,
	name          TEXT NOT NULL,
	use_when      TEXT NOT NULL DEFAULT '',
	prompt        TEXT NOT NULL DEFAULT '',
	model_profile TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (set_id, id)
);
`

// openRoutePurposesSQL: llm_routes listed the purposes it took, and the list fell behind the code
// (privacy was never in it, so saving that route failed; speech would have been the next). The
// purposes are checked where they are written (configstore), so the table takes any. SQLite
// cannot drop a CHECK: both tables are made again, the candidates first so dropping the routes
// does not cascade into them.
const openRoutePurposesSQL = `
CREATE TABLE llm_routes_open (
	purpose           TEXT PRIMARY KEY,
	profile           TEXT NOT NULL DEFAULT '',
	fallback_profiles TEXT NOT NULL DEFAULT '[]',
	updated_at        TEXT NOT NULL,
	updated_by        TEXT NOT NULL DEFAULT ''
);
INSERT INTO llm_routes_open (purpose, profile, fallback_profiles, updated_at, updated_by)
	SELECT purpose, profile, fallback_profiles, updated_at, updated_by FROM llm_routes;
CREATE TABLE llm_route_candidates_open (
	purpose  TEXT NOT NULL REFERENCES llm_routes_open (purpose) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	profile  TEXT NOT NULL,
	weight   INTEGER NOT NULL DEFAULT 1 CHECK (weight >= 0),
	PRIMARY KEY (purpose, position)
);
INSERT INTO llm_route_candidates_open (purpose, position, profile, weight)
	SELECT purpose, position, profile, weight FROM llm_route_candidates;
DROP TABLE llm_route_candidates;
DROP TABLE llm_routes;
ALTER TABLE llm_routes_open RENAME TO llm_routes;
ALTER TABLE llm_route_candidates_open RENAME TO llm_route_candidates;
`

// jobCoderSQL: the direct coding CLI (codex, claude, agy or grok) a job runs against instead of an
// outer Morph LLM loop; empty when the job runs on Morph's LLM routes as usual.
// roleToolsSQL: the tools a role's helper is limited to, a JSON list of tool names as bash_env is;
// '[]' for a role that limits nothing.
const roleToolsSQL = `
ALTER TABLE roles ADD COLUMN tools TEXT NOT NULL DEFAULT '[]';
`

const jobCoderSQL = `
ALTER TABLE jobs ADD COLUMN coder TEXT NOT NULL DEFAULT '';
`

// skillSuggestionsSQL: post-turn skill extraction suggestion cards, per-topic cooldown/mute
// tracking across /clear epochs, and global consecutive-dismissal backoff state.
const skillSuggestionsSQL = `
CREATE TABLE skill_suggestions (
	id            TEXT PRIMARY KEY CHECK (id <> ''),
	topic_id      TEXT NOT NULL CHECK (topic_id <> ''),
	after_task_id TEXT NOT NULL DEFAULT '',
	skill_id      TEXT NOT NULL CHECK (skill_id <> ''),
	name          TEXT NOT NULL DEFAULT '',
	description   TEXT NOT NULL DEFAULT '',
	content       TEXT NOT NULL,
	action        TEXT NOT NULL CHECK (action IN ('create', 'update')),
	status        TEXT NOT NULL CHECK (status IN ('pending', 'accepted', 'dismissed')),
	created_at    TEXT NOT NULL
);
CREATE INDEX skill_suggestions_by_topic ON skill_suggestions (topic_id, created_at);

CREATE TABLE skill_extract_topics (
	topic_id                 TEXT PRIMARY KEY CHECK (topic_id <> ''),
	clear_epoch              TEXT NOT NULL DEFAULT '',
	last_analyzed_tool_calls INTEGER NOT NULL DEFAULT 0,
	muted                    INTEGER NOT NULL DEFAULT 0 CHECK (muted IN (0, 1)),
	updated_at               TEXT NOT NULL
);

CREATE TABLE skill_extract_state (
	id                     INTEGER PRIMARY KEY CHECK (id = 1),
	consecutive_dismissals INTEGER NOT NULL DEFAULT 0,
	backoff_until          TEXT NOT NULL DEFAULT '',
	updated_at             TEXT NOT NULL
);
`

// managedWorktreesSQL: isolated Git worktrees provisioned under <stateDir>/worktrees/ for parallel
// work threads and runtime callers (internal/workspace).
const managedWorktreesSQL = `
CREATE TABLE managed_worktrees (
	id           TEXT PRIMARY KEY CHECK (id <> ''),
	repo_root    TEXT NOT NULL,
	worktree_dir TEXT NOT NULL,
	branch       TEXT NOT NULL,
	base_ref     TEXT NOT NULL,
	base_sha     TEXT NOT NULL,
	origin_scope TEXT NOT NULL DEFAULT '',
	rel_subdir   TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	last_used_at TEXT NOT NULL
);
CREATE INDEX managed_worktrees_by_created ON managed_worktrees (created_at, id);
CREATE INDEX managed_worktrees_by_dir ON managed_worktrees (worktree_dir);
`

// managedWorktreeTrustSQL: untrusted gate metadata on managed_worktrees so checkouts from untrusted
// refs or parent worktrees skip .worktreeinclude until explicitly trusted.
const managedWorktreeTrustSQL = `
ALTER TABLE managed_worktrees ADD COLUMN untrusted INTEGER NOT NULL DEFAULT 0 CHECK (untrusted IN (0, 1));
ALTER TABLE managed_worktrees ADD COLUMN untrusted_source TEXT NOT NULL DEFAULT '';
`
