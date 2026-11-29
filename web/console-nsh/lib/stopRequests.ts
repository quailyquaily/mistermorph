// The executions a stop was asked for and is not over yet, across the controls that can ask: the
// chat's message field (components/chat/composerStop.ts), a TODO topic's toolbar
// (components/chat/todoJob.ts) and the TODO page (components/todo/todo-state.ts). Two of them may
// show the same execution at once, or one after another as the user moves between pages; whichever
// asks first is the only one to ask until its claim is released. An execution is one run of one
// agent (a task's ID, a TODO item's run ID), so a claim never holds back, or stops, the next one.
import { signal, untracked } from "nsh";

const claimed = signal<ReadonlySet<string>>(new Set());

export const taskStopKey = (endpointRef: string, taskID: string) => JSON.stringify(["task", endpointRef, taskID]);
export const todoStopKey = (endpointRef: string, itemID: string, runID: string) => JSON.stringify(["todo", endpointRef, itemID, runID]);

/** Whether that execution's stop is under way (read reactively). */
export const stopClaimed = (key: string) => claimed().has(key);

/** Claims that execution's stop; false while another control has it. */
export function claimStop(key: string): boolean {
  const now = untracked(claimed);
  if (now.has(key)) return false;
  claimed.set(new Set([...now, key]));
  return true;
}

/** The stop is over: refused, failed, or the execution ended. */
export function releaseStop(key: string) {
  const now = untracked(claimed);
  if (!now.has(key)) return;
  claimed.set(new Set([...now].filter((item) => item !== key)));
}
