async function writeHistoryState(host, { previewId = "", selectedId = "" } = {}) {
  const history = await host.image.history({
    limit: 60,
    ...(previewId ? { preview_id: previewId } : {}),
  });
  const items = Array.isArray(history?.items) ? history.items : [];
  const status = history?.status || { configured: false };
  await host.canvas.writeState({
    status,
    items,
    ...(previewId ? { preview_id: previewId } : {}),
    ...(selectedId ? { selected_id: selectedId } : {}),
    refreshed_at: new Date().toISOString(),
  });
  return items;
}

export async function onAction(host, { action, args }) {
  switch (action) {
    case "refresh": {
      const selectedId = String(args?.selected_id || "").trim();
      await writeHistoryState(host, { previewId: selectedId || "first" });
      return null;
    }
    case "preview": {
      const id = String(args?.id || "").trim();
      if (!id) return null;
      await writeHistoryState(host, { previewId: id });
      return null;
    }
    case "generate": {
      const prompt = String(args?.prompt || "").trim();
      if (!prompt) {
        throw new Error("Enter a prompt to generate an image.");
      }
      const status = await host.image.status();
      if (!status?.configured) {
        throw new Error(
          String(status?.error || "").trim() ||
            "No image model configured — set the Image route in Settings › Models.",
        );
      }
      const res = await host.image.generate({ prompt });
      const createdId = String(res?.entry_id || res?.active_image_id || "").trim();
      const items = await writeHistoryState(host, {
        previewId: createdId || "first",
        selectedId: createdId,
      });
      return (createdId && items.find((item) => item.id === createdId)) || items[0] || null;
    }
    case "edit": {
      const prompt = String(args?.prompt || "").trim();
      const inputPath = String(args?.input_path || "").trim();
      if (!prompt) {
        throw new Error("Enter edit instructions to modify the source image.");
      }
      if (!inputPath) {
        throw new Error("Choose a source image to edit.");
      }
      const status = await host.image.status();
      if (!status?.configured) {
        throw new Error(
          String(status?.error || "").trim() ||
            "No image model configured — set the Image route in Settings › Models.",
        );
      }
      const res = await host.image.edit({ prompt, input_path: inputPath });
      const createdId = String(res?.entry_id || res?.active_image_id || "").trim();
      const items = await writeHistoryState(host, {
        previewId: createdId || "first",
        selectedId: createdId,
      });
      return (createdId && items.find((item) => item.id === createdId)) || items[0] || null;
    }
    case "clear_history": {
      await host.image.clearHistory();
      const status = await host.image.status();
      await host.canvas.writeState({
        status: status || { configured: false },
        items: [],
        refreshed_at: new Date().toISOString(),
      });
      return null;
    }
    default:
      throw new Error(`Unknown action: ${action}`);
  }
}
