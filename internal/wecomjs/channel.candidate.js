// How the transport sits in a channel module's run(host). A candidate: no plugin names this file
// as its channel entry, so nothing loads it, and nothing here registers a "wecom" channel. FT419
// decides the entry, the manifest and the switch from internal/wecom.
//
// It connects, keeps the connection, and says what state it is in. It hands no message to the
// agent: host.deliver answers whoever wrote, and who may be answered is the host's decision over
// the bot, the organization and the sender together (FT418), which an InboundEvent cannot carry
// today. See README.md, "What the host contract cannot carry".

import { hostSession, STATUS } from "./transport.js";

const STATES = {
  [STATUS.connecting]: "connecting",
  [STATUS.connected]: "online",
  [STATUS.reconnecting]: "reconnecting",
  [STATUS.rejected]: "credentials_rejected",
  [STATUS.displaced]: "displaced",
  [STATUS.disabled]: "disabled",
};

export async function run(host) {
  let held = 0;
  const session = hostSession(host, {
    onStatus: (status) => host.setStatus({ state: STATES[status] || status, extra: { held } }),
    // Normalized, and held: the count alone is reported, never what was written or by whom.
    onCallback: () => {
      held++;
    },
  });
  // Ends when the host stops the module: the socket closes and every wait is a call of the
  // host's, which a stopped host ends. After credentials_rejected or displaced it stays here and
  // dials nothing, so the runtime does not call run again and spin.
  await session.run();
}

export default { run };
