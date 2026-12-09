// Skills (the `skills` section, /settings/skills): whether the selected agent loads skills, which
// ones, and one skill (or the link that adds one) in the page's pane. Nothing here is a draft: each
// change is sent as it is made. Which skills load is part of the agent's config, so the page takes
// that config's new revision from here for what it saves next.
import { View } from "nsh";
import { isMobile } from "../../../lib/shell";
import { SkillsPanel } from "../../../components/settings/SkillsPanel";
import type { PaneTarget } from "../../../components/settings/PaneTarget";
import type { SettingsStore } from "../store";

export function SkillsSection(props: { s: SettingsStore; pane: PaneTarget }) {
  return (
    <View class="gap-5" testID="settings-skills">
      <SkillsPanel
        endpointRef={props.s.settingsEndpointRef()}
        mobile={isMobile()}
        paneTarget={props.pane}
        onRevision={(revision) => props.s.settingsConfigRevision.set(revision)}
      />
    </View>
  );
}
