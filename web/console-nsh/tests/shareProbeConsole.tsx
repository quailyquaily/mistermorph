// A test entry (tests/harness.ts `openConsole({ shareProbe: true })`): the console as the iOS
// share probe's build has it, with a reader behind `import { ShareProbe } from "morph-share-probe"`.
// A headless run has no such module (the import is lib/shareProbeStandIn.ts, as in every build but
// the probe's), so the test plays the reader: each of its calls goes to the test's handler of
// `morph.fixture.share.pending` (which answers the list, and this turns it into the JSON text the
// reader answers) and `morph.fixture.share.release`.
import { host } from "nsh";
import { ShareProbe } from "morph-share-probe";
// App.tsx starts the app as it loads, but its start awaits before it asks for shares: the reader
// below is in place by then.
import "../App";

ShareProbe.pending = async () => JSON.stringify(await host.call("morph.fixture.share.pending", {}));
ShareProbe.release = async (id: string) => (await host.call("morph.fixture.share.release", { id })) === true;
