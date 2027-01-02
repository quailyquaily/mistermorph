export async function onAction(host, { action }) {
  switch (action) {
    case "refresh": {
      const history = await host.image.history({ limit: 60 });
      await host.canvas.writeState({
        status: history?.status || { configured: false },
        items: Array.isArray(history?.items) ? history.items : [],
        refreshed_at: new Date().toISOString(),
      });
      return null;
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
