// A helper that took a role goes by the role's name wherever a worker's or an avatar's name shows:
// the name the runtime recorded ("Builder", "Builder-2"), the same in every language. Records
// from before roles read as they did.
import { expect, test } from "nsh/test";
import { avatarDisplayName, avatarProfileImageStyle, topicAvatar } from "../lib/core/avatar-identity";
import { soloParticipantsOf, soloThreadOf } from "../lib/core/solo";
import { readWorkerIndices, workerDisplayName, WORKER_PROFILE_IMAGE_STYLES } from "../lib/core/worker-identity";

test("a topic's avatar with a role is read by its role and shows the role's name", () => {
  const avatar = topicAvatar({ avatar: { role_set: "engineering", role: "builder", name: "Builder-2", profile_image_index: 3 } });
  expect(avatar).toEqual({ role: "builder", roleSet: "engineering", name: "Builder-2", profileImageIndex: 3 });
  for (const lang of ["en", "zh", "ja", "fr"]) expect(avatarDisplayName(avatar, lang)).toBe("Builder-2");
  expect(avatarProfileImageStyle(avatar)).toBe(WORKER_PROFILE_IMAGE_STYLES[3]);
  // A role with no recorded name is no avatar; a named avatar reads as before.
  expect(topicAvatar({ avatar: { role_set: "engineering", role: "builder", profile_image_index: 3 } })).toBe(null);
  const named = topicAvatar({ avatar: { name_set: "scientists", name_index: 1, profile_image_index: 2 } });
  expect(named).toEqual({ nameSet: "scientists", nameIndex: 1, profileImageIndex: 2 });
  expect(avatarDisplayName(named, "zh")).toBe("居里");
  expect(avatarDisplayName(topicAvatar({ avatar: { prefix: "frost", core: "fox", profile_image_index: 0 } }), "en")).toBe("Frost Fox");
});

test("a worker with a role keeps its recorded name in every language", () => {
  const builder = { id: "worker-1", name: "Builder", role_set: "engineering", role: "builder", profile_image_index: 1 };
  // A role named like a scientist is still the role's name, not the scientist's in another language.
  const curie = { id: "worker-2", name: "Curie", role_set: "crew", role: "curie" };
  for (const lang of ["en", "zh", "ja"]) {
    expect(workerDisplayName(builder, lang)).toBe("Builder");
    expect(workerDisplayName(curie, lang)).toBe("Curie");
  }
  expect(readWorkerIndices(builder)).toEqual({ role: "builder", roleSet: "engineering", profileImageIndex: 1 });
  // Without a role the same name is the scientist's.
  expect(workerDisplayName({ id: "worker-3", name: "Curie", name_set: "scientists", name_index: 1 }, "zh")).toBe("居里");
  expect(readWorkerIndices({ id: "worker-3", name: "Curie", name_set: "scientists", name_index: 1 })).toEqual({ nameSet: "scientists", nameIndex: 1 });
});

test("a thread's card keeps its avatar's role and its participants' roles", () => {
  const participants = soloParticipantsOf([
    { id: "worker-1", name: "Reviewer", role_set: "engineering", role: "reviewer", profile_image_index: 2, kind: "subagent", status: "done" },
  ]);
  expect(participants).toEqual([
    { id: "worker-1", name: "Reviewer", role: "reviewer", roleSet: "engineering", profileImageIndex: 2, kind: "subagent", status: "done" },
  ]);
  const thread = soloThreadOf({
    id: "solothread_t1",
    topic_id: "_solo",
    result: {
      solo_thread: {
        kind: "card",
        topic_id: "thread-1",
        task_id: "t1",
        title: "Build report",
        state: "running",
        avatar: { role_set: "engineering", role: "builder", name: "Builder", profile_image_index: 4 },
      },
    },
  });
  expect(thread?.avatar).toEqual({ role: "builder", roleSet: "engineering", name: "Builder", profileImageIndex: 4 });
  expect(avatarDisplayName(thread?.avatar, "ja")).toBe("Builder");
});
