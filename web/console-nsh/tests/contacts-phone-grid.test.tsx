// The Contacts library on phones, in the whole console as the Android app: a compact card opens its
// contact, the agents are on their own tab (the head's tabs, ContactKindTabs: people first).
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

const AGENT_INSTANCE = `inst_${"a".repeat(32)}`;
const CONTACTS = [
  { contact_id: "tg:1001", nickname: "Alice", kind: "human", channel: "telegram", tg_username: "alice", profile_image_url: "/contacts/profile_image?contact_id=tg:1001" },
  { contact_id: `mm:${AGENT_INSTANCE}`, nickname: "Helper", kind: "agent", channel: "console" },
  // No name and no profile image: the handle is the title, "Unnamed User" the handle.
  { contact_id: "slack:T1:U99", kind: "human", channel: "slack", status: "inactive" },
  {
    contact_id: "tg:1004",
    nickname: "Maximilian Alexander von Hohenzollern-Sigmaringen the Third",
    kind: "human",
    channel: "telegram",
    tg_username: "maximilian_alexander_von_hohenzollern",
  },
  { contact_id: "mm:inst_research", nickname: "Research-and-Development-Coordination-Agent-Number-Seventeen", kind: "agent", channel: "console" },
  { contact_id: "discord_user:900000000000000001", nickname: "山田太郎左衛門尉藤原朝臣信長公記編纂委員会", kind: "human", channel: "discord" },
  { contact_id: "tg:1007", nickname: "Bo", kind: "human", channel: "telegram", tg_username: "bo" },
  { contact_id: "tg:1008", nickname: "Cy", kind: "human", channel: "telegram", tg_username: "cy" },
  { contact_id: "tg:1009", nickname: "Dee", kind: "human", channel: "telegram", tg_username: "dee" },
];

test("the Android app's library opens a compact card's contact and comes back", async () => {
  const { app } = await openConsole({
    location: "/e/default/contacts",
    platform: "android",
    width: 320,
    height: 700,
    api: { "GET /proxy:/contacts/list": { body: { items: CONTACTS } }, "GET /proxy:/memories": { body: { items: [] } } },
  });
  await app.waitFor("id:contact-row:tg:1007");
  expect(app.shows("label:Maximilian Alexander von Hohenzollern-Sigmaringen the Third")).toBe(true);
  // The agents are on their own tab.
  await app.press("id:contacts-tab-agent");
  await app.waitFor("id:contact-row:mm:inst_research");
  await app.press("id:contact-row:mm:inst_research");
  await app.waitFor("id:contact-detail");
  await app.waitFor("text:AGENT · CONSOLE");
  await app.press("id:mobile-back");
  await app.waitFor("id:contact-row:mm:inst_research");
});
