import assert from "node:assert/strict";
import test from "node:test";

import { avatarDisplayName, avatarProfileImageStyle, topicAvatar } from "./avatar-identity.js";
import { RARE_NAME_CORES, RARE_NAME_POOLS, RARE_NAME_PREFIXES, rareIndex, rareName, rareParts } from "./rare-names.js";
import { WORKER_PROFILE_IMAGE_STYLES } from "./worker-identity.js";

test("every rare part has a word in every language, and no word is in two parts of a list", () => {
  for (const [name, parts] of Object.entries({ RARE_NAME_PREFIXES, RARE_NAME_CORES })) {
    for (const lang of ["en", "zh", "ja"]) {
      const words = Object.values(parts).map((words) => words[lang]);
      for (const word of words) assert.ok(typeof word === "string" && word.trim() !== "", `${name} ${lang}: an empty word`);
      assert.equal(new Set(words).size, words.length, `${name} ${lang}: a word twice`);
    }
  }
});

test("a rare name is put together in each language's order, and its index names its parts", () => {
  assert.equal(rareName("frost", "fox", "en"), "Frost Fox");
  assert.equal(rareName("frost", "fox", "zh"), "霜狐");
  assert.equal(rareName("frost", "fox", "ja"), "霜の狐");
  assert.equal(rareName("frost", "fox", "fr"), "Frost Fox");
  const index = rareIndex("frost", "fox");
  assert.equal(index, 9 * 24);
  assert.deepEqual(rareParts(index), { prefix: "frost", core: "fox" });
  assert.equal(RARE_NAME_POOLS.en[index], "Frost Fox");
  assert.equal(RARE_NAME_POOLS.ja.length, 24 * 24);
  assert.equal(rareIndex("nope", "fox"), null);
  assert.equal(rareParts(24 * 24), null);
});

test("an avatar recorded before name sets (its parts alone) and one with its set read the same", () => {
  const parts = topicAvatar({ avatar: { prefix: "frost", core: "fox", profile_image_index: 3 } });
  const recorded = topicAvatar({ avatar: { name_set: "rare", name_index: 9 * 24, prefix: "frost", core: "fox", profile_image_index: 3 } });
  assert.deepEqual(parts, { nameSet: "rare", nameIndex: 9 * 24, profileImageIndex: 3 });
  assert.deepEqual(recorded, parts);
  assert.equal(avatarDisplayName(parts, "zh-CN"), "霜狐");
  assert.equal(avatarProfileImageStyle(parts), WORKER_PROFILE_IMAGE_STYLES[3]);
});

test("an avatar from a people's set is named from its pool in the Console's language", () => {
  const curie = topicAvatar({ avatar: { name_set: "scientists", name_index: 1, profile_image_index: 0 } });
  assert.deepEqual(curie, { nameSet: "scientists", nameIndex: 1, profileImageIndex: 0 });
  assert.equal(avatarDisplayName(curie, "en"), "Curie");
  assert.equal(avatarDisplayName(curie, "ja"), "キュリー");
  assert.equal(avatarDisplayName(topicAvatar({ avatar: { name_set: "musicians", name_index: 0 } }), "en"), "Bach");
});

test("an avatar this Console cannot name has none", () => {
  for (const topic of [
    null,
    {},
    { avatar: null },
    { avatar: { prefix: "frost" } },
    { avatar: { prefix: "nope", core: "fox" } },
    { avatar: { name_set: "scientists" } },
    { avatar: { name_set: "scientists", name_index: 32 } },
    { avatar: { name_set: "poets", name_index: 1 } },
  ]) {
    assert.equal(topicAvatar(topic), null, JSON.stringify(topic));
  }
  assert.equal(avatarDisplayName(null, "en"), "");
});

test("a colourway out of range wraps, and a missing one is the first", () => {
  assert.equal(topicAvatar({ avatar: { prefix: "jade", core: "owl", profile_image_index: 9 } }).profileImageIndex, 9 % WORKER_PROFILE_IMAGE_STYLES.length);
  assert.equal(topicAvatar({ avatar: { prefix: "jade", core: "owl" } }).profileImageIndex, 0);
});
