// Adds the probe's reader to an nsh.json, for the share probe's build alone
// (web/console-nsh/scripts/build-ios.sh, which puts the file back afterwards):
//
//   node link-reader.mjs <nsh.json> <the reader crate's path, relative to nsh.json>
//
// The reader is an nshm with Rust whose specifier is `morph-share-probe`; it is linked on iOS
// only. Every other target, and every build without this step, keeps the stand-in nsh.json's
// `resolve.alias` names for that specifier.
import fs from "node:fs";

export const SPECIFIER = "morph-share-probe";

export function linkReader(config, path) {
  if (!path || path.startsWith("/") || path.split("/").includes("..")) {
    throw new Error(`the reader's path must be inside the app's directory, relative to nsh.json: ${path}`);
  }
  if (typeof config?.resolve?.alias?.[SPECIFIER] !== "string") {
    throw new Error(`nsh.json has no resolve.alias for ${SPECIFIER}: the other targets need its stand-in`);
  }
  return {
    ...config,
    dependencies: { ...(config.dependencies || {}), [SPECIFIER]: { path, targets: ["ios"] } },
  };
}

if (process.argv[1] && import.meta.url === new URL(`file://${fs.realpathSync(process.argv[1])}`).href) {
  const [file, path] = process.argv.slice(2);
  if (!file || !path) {
    console.error("usage: node link-reader.mjs <nsh.json> <reader path relative to nsh.json>");
    process.exit(1);
  }
  const config = JSON.parse(fs.readFileSync(file, "utf8"));
  fs.writeFileSync(file, JSON.stringify(linkReader(config, path), null, 2) + "\n");
  console.log(`share probe: ${file} links ${SPECIFIER} from ${path} on iOS`);
}
