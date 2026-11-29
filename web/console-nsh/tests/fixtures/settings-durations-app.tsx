// A test entry for tests/web/settings-durations.test.tsx (Chrome): elapsed-time settings in a
// ConfigSettingsPanel, and what Save sends.
import { mount, Scroll, signal, Text, View } from "nsh";
import { CACHE_TTL_OPTIONS, HEARTBEAT_INTERVAL_OPTIONS } from "../../lib/core/config-options.js";
import { boot } from "../../lib/platform";
import { type ConfigGroup, ConfigSettingsPanel } from "../../components/settings/ConfigSettingsPanel";

const GROUPS: ConfigGroup[] = [
  {
    id: "times",
    title: "Times",
    fields: [
      { path: "llm.cache_ttl", label: "Cache TTL", type: "select", options: CACHE_TTL_OPTIONS, allowCustom: true, duration: true },
      { path: "raw", label: "Raw TTL", type: "select", options: CACHE_TTL_OPTIONS, allowCustom: true, duration: true },
      { path: "heartbeat.interval", label: "Heartbeat", type: "select", options: HEARTBEAT_INTERVAL_OPTIONS, allowCustom: true, duration: true },
      { path: "days", label: "Retention", type: "int", editor: "days", validate: "days" },
      { path: "timeout", label: "Timeout", type: "string", duration: true, editor: "duration" },
    ],
  },
];

function Durations() {
  const stored = { "llm.cache_ttl": "short", raw: "500ms", "heartbeat.interval": "30m0s", days: 7, timeout: "1m30s" };
  const values = signal<Record<string, unknown>>(stored);
  const saved = signal("");
  return (
    <View class="flex-1 bg-paper">
      <Scroll class="flex-1">
        <View class="gap-3 p-4">
          <ConfigSettingsPanel groups={GROUPS} values={values()} onSave={(update) => saved.set(JSON.stringify(update.config_changes))} testID="panel" />
          <Text testID="reload" onPress={() => values.set({ ...stored })}>
            reload
          </Text>
          <Text>saved={saved()}</Text>
        </View>
      </Scroll>
    </View>
  );
}

void boot().catch(() => undefined).then(() => mount(Durations));
