// The logout control (lib/logout.ts `createLogout`), which Settings › General's Logout uses: busy
// while the logout runs, so a second press does nothing.
import { expect, test } from "nsh/test";
import { createLogout } from "../lib/logout";

test("the logout control is busy while the logout runs: disabled, a second press does nothing, free again after", async () => {
  let runs = 0;
  let release = () => {};
  const control = createLogout(() => {
    runs += 1;
    return new Promise<void>((resolve) => {
      release = resolve;
    });
  });
  expect(control.busy()).toBe(false);
  const first = control.run();
  expect(control.busy()).toBe(true);
  await control.run();
  expect(runs).toBe(1);
  release();
  await first;
  expect(control.busy()).toBe(false);
  // A logout that throws frees the control too.
  const failing = createLogout(() => Promise.reject(new Error("offline")));
  await expect(failing.run()).rejects.toThrow("offline");
  expect(failing.busy()).toBe(false);
});
