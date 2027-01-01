# Showcase v2

Try a shared checklist in the Console sidebar and beside a chat. Add a task,
mark it done, switch tabs and clear completed tasks. Clearing asks for confirmation.
Both views read the same saved list. No model or chat task is involved.

## Try it on desktop

From the repository root, build the desktop app once and install the plugin
into the same backend state directory as the desktop app.

```sh
./desktop/nsh/build.sh --debug
./bin/desktop-nsh/morph plugins install ./plugins/showcase-v2
./bin/desktop-nsh/MrMorph
```

Open **Showcase v2** in the sidebar. Add a task and open **+ → Plugins** in
a chat on the same endpoint to check persistence.

## Change the page

Edit `canvas/Page.tsx` and reopen the page. Local directory installs are
linked, so the server recompiles the changed entry without rebuilding the
client. The compiler reads one file. Keep imports limited to the built-in
UI modules. The manifest, page, actions, initial state and this README can
be distributed together outside the Morph repository.

Web, Android and iOS use the same plugin installed on the connected server.
The server needs `morph-plugin-compiler` beside `morph`. Desktop builds include
it on Linux, macOS and Windows. See [native pages](../../docs/plugins.md#native-pages-and-webview).
