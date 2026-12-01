import assert from "node:assert/strict";
import test from "node:test";

import { agentLinkProfileImageURL, agentLinkInstanceID } from "./agent-link-profile-image.js";

const ID = "inst_0123456789abcdef0123456789abcdef";
const endpoints = [
  { endpoint_ref: "console-local", instance_id: "inst_ffffffffffffffffffffffffffffffff", profile_image_url: "data:image/png;base64,bG9jYWw=" },
  { endpoint_ref: "ep_b", instance_id: ID, profile_image_url: "data:image/webp;base64,Yg==" },
  { endpoint_ref: "ep_c", instance_id: "inst_cccccccccccccccccccccccccccccccc", profile_image_url: "" },
];

test("agentLinkInstanceID reads the instance ID of an Agent Link contact", () => {
  assert.equal(agentLinkInstanceID(`mm:${ID}`), ID);
  assert.equal(agentLinkInstanceID(` MM:${ID} `), ID);
  assert.equal(agentLinkInstanceID("tg:12345"), "");
  assert.equal(agentLinkInstanceID("mm:not-an-instance"), "");
  assert.equal(agentLinkInstanceID(undefined), "");
});

test("agentLinkProfileImageURL takes the profile image of the endpoint with the contact's instance ID", () => {
  assert.equal(agentLinkProfileImageURL({ contact_id: `mm:${ID}` }, endpoints), "data:image/webp;base64,Yg==");
});

test("agentLinkProfileImageURL is empty when there is no profile image to show", () => {
  // An agent that is not one of this Console's endpoints.
  assert.equal(agentLinkProfileImageURL({ contact_id: "mm:inst_dddddddddddddddddddddddddddddddd" }, endpoints), "");
  // An endpoint without a profile image.
  assert.equal(agentLinkProfileImageURL({ contact_id: "mm:inst_cccccccccccccccccccccccccccccccc" }, endpoints), "");
  // Not an Agent Link contact, and no endpoint list.
  assert.equal(agentLinkProfileImageURL({ contact_id: "tg:12345" }, endpoints), "");
  assert.equal(agentLinkProfileImageURL({ contact_id: `mm:${ID}` }, undefined), "");
});
