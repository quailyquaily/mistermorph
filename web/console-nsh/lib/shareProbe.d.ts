// The types of the FT352 probe's reader (docs/release/ios-share-extension-spike/probe/reader), for
// the builds that do not link it: nsh writes an nshm's types only where nsh.json lists it.
declare module "morph-share-probe" {
  export const ShareProbe: import("./shareProbeStandIn").ShareProbeModule;
}
