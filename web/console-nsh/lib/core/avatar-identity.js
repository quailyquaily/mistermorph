// Who works in a topic: the agent's avatar there (docs/arch/agents.md). The runtime draws each topic's
// avatar when the topic comes into being (internal/taskdomain/topic_avatar.go): a name from the set
// the avatars take (avatars.name_set: the rare names unless the owner picks another; never the
// subagents' set), recorded as the set and the name's index in it, and a profile image index, one of
// the Morph logo's colourways, as a worker has (WORKER_PROFILE_IMAGE_STYLES). A rare name records its
// two parts too, and an avatar from before name sets has those alone. The Console puts the name into
// words in its own language, in that language's order, so switching the language renames every
// avatar at once.
import { rareIndex } from "./rare-names.js";
import { WORKER_NAME_SET_POOLS, WORKER_PROFILE_IMAGE_STYLES, workerNamePool } from "./worker-identity.js";

/** The set the avatars take unless the owner picks another (the runtime's DefaultAvatarNameSet). */
export const DEFAULT_AVATAR_NAME_SET = "rare";

function text(value) {
  return String(value ?? "").trim();
}

function count(value) {
  const number = typeof value === "string" && value.trim() !== "" ? Number(value) : value;
  return Number.isSafeInteger(number) && number >= 0 ? number : null;
}

// topicAvatar is the avatar a topic records, read from its JSON (`avatar`): its name set, the
// name's index there and its colourway; null for a topic without one, or one this Console cannot name.
export function topicAvatar(topic) {
  const raw = topic?.avatar;
  if (!raw || typeof raw !== "object") return null;
  // An avatar that took a role (the avatars are on a role set) goes by its role's name as the
  // runtime recorded it: "Builder", or "Builder-2" for a second one at work at the same time.
  const role = text(raw.role);
  const name = text(raw.name);
  if (role && name) {
    const image = count(raw.profile_image_index ?? raw.profileImageIndex) ?? 0;
    return { role, roleSet: text(raw.role_set ?? raw.roleSet), name, profileImageIndex: image % WORKER_PROFILE_IMAGE_STYLES.length };
  }
  let nameSet = text(raw.name_set ?? raw.nameSet).toLowerCase();
  let nameIndex = count(raw.name_index ?? raw.nameIndex);
  if (nameSet === "" || nameSet === "rare") {
    const fromParts = rareIndex(text(raw.prefix), text(raw.core));
    if (fromParts !== null) {
      nameSet = "rare";
      nameIndex = fromParts;
    } else if (nameSet === "") {
      return null;
    }
  }
  if (!Object.hasOwn(WORKER_NAME_SET_POOLS, nameSet) || nameIndex === null) return null;
  if (nameIndex >= WORKER_NAME_SET_POOLS[nameSet].en.length) return null;
  const image = count(raw.profile_image_index ?? raw.profileImageIndex) ?? 0;
  return { nameSet, nameIndex, profileImageIndex: image % WORKER_PROFILE_IMAGE_STYLES.length };
}

// avatarDisplayName is the avatar's name in lang.
export function avatarDisplayName(avatar, lang) {
  if (!avatar) return "";
  if (avatar.role) return avatar.name ?? "";
  return workerNamePool(lang, avatar.nameSet)[avatar.nameIndex] ?? "";
}

// avatarProfileImageStyle is the colourway of the avatar's logo (worker-profile-images.js draws it).
export function avatarProfileImageStyle(avatar) {
  return WORKER_PROFILE_IMAGE_STYLES[avatar?.profileImageIndex ?? 0];
}
