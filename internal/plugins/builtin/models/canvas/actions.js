export async function onAction(host, { action }) {
  if (action !== "refresh") {
    throw new Error(`Unknown action: ${action}`);
  }
  const catalog = await host.models.catalog();
  const models = Array.isArray(catalog?.models) ? catalog.models : [];
  await host.canvas.writeState({
    models,
    latest_checked_at: typeof catalog?.latest_checked_at === "string" ? catalog.latest_checked_at : "",
    refreshed_at: new Date().toISOString(),
  });
  return null;
}
