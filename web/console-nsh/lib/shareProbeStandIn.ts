// What `import ... from "morph-share-probe"` is wherever the FT352 probe's reader is not linked
// (nsh.json `resolve.alias`): every build but the iOS share probe's, release builds of the iOS app
// included. The reader is an nshm with Rust (docs/release/ios-share-extension-spike/probe/reader)
// that reads what the iOS share extension staged in the App Group container; nsh.json does not
// list it as a dependency, and scripts/build-ios.sh adds it for the probe build alone.
//
// No reader: both calls reject, so lib/mobileHost.ts finds no share target here (`probeShare`),
// as before there was a probe.

/** The reader's face (`ShareProbe` in the crate's src/lib.rs). */
export interface ShareProbeModule {
  /** The shares that wait, oldest first, as JSON text: `[{ id, files: [], text?, subject? }]`. Takes nothing. */
  pending(): Promise<string>;
  /** Deletes the share `id`; resolves with whether there was one. */
  release(id: string): Promise<boolean>;
}

const unavailable = () =>
  Promise.reject(
    Object.assign(new Error("the share probe's reader is not part of this build"), {
      code: "ERR_FEATURE_UNAVAILABLE_ON_PLATFORM",
    }),
  );

export const ShareProbe: ShareProbeModule = {
  pending: unavailable,
  release: unavailable,
};
