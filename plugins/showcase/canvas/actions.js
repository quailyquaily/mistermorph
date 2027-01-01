// One checklist per plugin installation, shared by the sidebar and chat panels.
export async function onAction(host, { action, args }) {
  const state = await host.canvas.readState();
  // Shell hooks rebuild the dashboard. Keep the checklist in Canvas action
  // storage too, so the next hook can include it in its snapshot.
  state.items = (await host.storage.get("items")) ?? state.items ?? [];
  switch (action) {
    case "add": {
      const title = args.title.trim();
      if (!title || title.length > 120) throw new Error("Enter a title of up to 120 characters");
      if (state.items.length >= 100) throw new Error("Clear completed tasks to make room");
      state.items.unshift({ id: host.crypto.randomHex(12), title, done: false });
      break;
    }
    case "set_done": {
      const item = state.items.find((row) => row.id === args.id);
      if (!item) throw new Error("Task no longer exists");
      item.done = args.done;
      break;
    }
    case "clear_done":
      state.items = state.items.filter((row) => !row.done);
      break;
    default:
      throw new Error("Unknown checklist action");
  }
  await host.storage.set("items", state.items);
  await host.canvas.writeState(state);
  return null;
}
