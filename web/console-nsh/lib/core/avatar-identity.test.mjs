import assert from "node:assert/strict";
import test from "node:test";

import { AVATAR_NAME_CORES, AVATAR_NAME_PREFIXES, avatarDisplayName, avatarProfileImageStyle, topicAvatar } from "./avatar-identity.js";
import { WORKER_PROFILE_IMAGE_STYLES } from "./worker-identity.js";

test("every part has a word in every language, and no word is in two parts of a list", () => {
  for (const [name, parts] of Object.entries({ AVATAR_NAME_PREFIXES, AVATAR_NAME_CORES })) {
    for (const lang of ["en", "zh", "ja"]) {
      const words = Object.values(parts).map((words) => words[lang]);
      for (const word of words) assert.ok(typeof word === "string" && word.trim() !== "", `${name} ${lang}: an empty word`);
      assert.equal(new Set(words).size, words.length, `${name} ${lang}: a word twice`);
    }
  }
});

test("a name is put together in each language's order", () => {
  const avatar = topicAvatar({ avatar: { prefix: "frost", core: "fox", profile_image_index: 3 } });
  assert.deepEqual(avatar, { prefix: "frost", core: "fox", profileImageIndex: 3 });
  assert.equal(avatarDisplayName(avatar, "en"), "Frost Fox");
  assert.equal(avatarDisplayName(avatar, "zh"), "霜狐");
  assert.equal(avatarDisplayName(avatar, "ja"), "霜の狐");
  assert.equal(avatarDisplayName(avatar, "zh-CN"), "霜狐");
  // Any other language: English.
  assert.equal(avatarDisplayName(avatar, "fr"), "Frost Fox");
  assert.equal(avatarProfileImageStyle(avatar), WORKER_PROFILE_IMAGE_STYLES[3]);
});

test("a topic without an avatar, or with parts this Console does not know, has none", () => {
  for (const topic of [null, {}, { avatar: null }, { avatar: { prefix: "frost" } }, { avatar: { prefix: "nope", core: "fox" } }, { avatar: { prefix: "frost", core: "nope" } }]) {
    assert.equal(topicAvatar(topic), null, JSON.stringify(topic));
  }
  assert.equal(avatarDisplayName(null, "en"), "");
});

test("a colourway out of range wraps, and a bad one is the first", () => {
  assert.equal(topicAvatar({ avatar: { prefix: "jade", core: "owl", profile_image_index: 9 } }).profileImageIndex, 9 % WORKER_PROFILE_IMAGE_STYLES.length);
  assert.equal(topicAvatar({ avatar: { prefix: "jade", core: "owl", profile_image_index: -1 } }).profileImageIndex, 0);
  assert.equal(topicAvatar({ avatar: { prefix: "jade", core: "owl" } }).profileImageIndex, 0);
});
