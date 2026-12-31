// node --test docs/release/ios-share-extension-spike/probe/link-reader.test.mjs
import assert from "node:assert/strict";
import fs from "node:fs";
import { test } from "node:test";
import { linkReader, SPECIFIER } from "./link-reader.mjs";

const appConfig = () => JSON.parse(fs.readFileSync(new URL("../../../../web/console-nsh/nsh.json", import.meta.url), "utf8"));

test("the app's own nsh.json does not link the reader, and names its stand-in", () => {
  const config = appConfig();
  assert.equal(config.dependencies[SPECIFIER], undefined);
  assert.equal(config.resolve.alias[SPECIFIER], "./lib/shareProbeStandIn.ts");
  // No extension and no App Group in a build that is not the probe's.
  assert.equal(config.ios.extensions, undefined);
  assert.equal(config.ios.entitlements, undefined);
});

test("the probe build's nsh.json links the reader on iOS only and keeps everything else", () => {
  const config = appConfig();
  const linked = linkReader(config, "ios-spike/reader");
  assert.deepEqual(linked.dependencies[SPECIFIER], { path: "ios-spike/reader", targets: ["ios"] });
  assert.deepEqual(linked.dependencies["nsh-extra"], config.dependencies["nsh-extra"]);
  const { dependencies: _, ...rest } = linked;
  const { dependencies: __, ...before } = config;
  assert.deepEqual(rest, before);
  // The file read above is not changed by it.
  assert.equal(config.dependencies[SPECIFIER], undefined);
});

test("a path outside the app, and an nsh.json without the stand-in, are refused", () => {
  const config = appConfig();
  for (const path of ["", "/abs/reader", "../reader", "ios-spike/../../reader"]) {
    assert.throws(() => linkReader(config, path), /inside the app's directory/);
  }
  assert.throws(() => linkReader({ ...config, resolve: { alias: {} } }, "ios-spike/reader"), /resolve\.alias/);
});
