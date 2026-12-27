// Which page each route shows. The router (lib/router.ts) decides the route; pages read it with
// currentRoute() and draw their content only, inside the frame the shell gives them.
import type { JSX } from "nsh";
import { Text, View } from "nsh";
import type { PageKey } from "../lib/router";
import { currentRoute, pageInstanceKey } from "../lib/router";
import { notePresentedPage } from "../lib/pagePresented";
import { isMobile } from "../lib/shell";
import { PageStack } from "../components/frame/PageStack";
import { ChatPage } from "./chat/ChatPage";
import { ContactsPage } from "./contacts/ContactsPage";
import { ContextPage } from "./context/ContextPage";
import { ConnectionChoicePage } from "./login/ConnectionChoicePage";
import { LoginPage } from "./login/LoginPage";
import { RemoteServerPage } from "./login/RemoteServerPage";
import { DebugPage } from "./debug/DebugPage";
import { LogsPage } from "./logs/LogsPage";
import { MemoriesPage } from "./memories/MemoriesPage";
import { OverviewPage } from "./overview/OverviewPage";
import { RepairPage } from "./repair/RepairPage";
import { SettingsPage } from "./settings/SettingsPage";
import { SetupPage } from "./setup/SetupPage";
import { SoloJobsPage, SoloThreadsPage } from "./solo/SoloOverviewPages";
import { SoloWorkspacesPage } from "./solo/SoloWorkspacesPage";
import { StatsPage } from "./stats/StatsPage";
import { ModelsPage } from "./models/ModelsPage";
import { CodersPage } from "./coders/CodersPage";
import { TodoPage } from "./todo/TodoPage";
import { PluginCanvasPage } from "./plugins/PluginCanvasPage";
import { UiComponentsPage } from "./ui-components/UiComponentsPage";

function NotFound() {
  return (
    <View class="flex-1 items-center justify-center">
      <Text class="text-sm text-(--text-sm) text-muted-foreground">{currentRoute().path}</Text>
    </View>
  );
}

const PAGES: Record<PageKey, () => JSX.Element> = {
  login: () => <LoginPage />,
  connectionChoice: () => <ConnectionChoicePage />,
  remoteServer: () => <RemoteServerPage />,
  onboardingChoicePreview: () => <ConnectionChoicePage preview />,
  onboardingRemotePreview: () => <RemoteServerPage preview="desktop" />,
  onboardingRemotePhonePreview: () => <RemoteServerPage preview="phone" />,
  debug: () => <DebugPage />,
  bootPreview: () => <NotFound />,
  componentsPreview: () => <NotFound />,
  uiComponents: () => <UiComponentsPage />,
  overview: () => <OverviewPage />,
  setup: () => <SetupPage />,
  repair: () => <RepairPage />,
  chat: () => <ChatPage />,
  soloThreads: () => <SoloThreadsPage />,
  soloJobs: () => <SoloJobsPage />,
  soloWorkspaces: () => <SoloWorkspacesPage />,
  context: () => <ContextPage />,
  stats: () => <StatsPage />,
  models: () => <ModelsPage />,
  coders: () => <CodersPage />,
  logs: () => <LogsPage />,
  todo: () => <TodoPage />,
  memories: () => <MemoriesPage />,
  contacts: () => <ContactsPage />,
  pluginCanvas: () => <PluginCanvasPage />,
  settings: () => <SettingsPage />,
  root: () => <View class="flex-1" />,
  notFound: () => <NotFound />,
};

/**
 * The current page. A page is rebuilt when its kind or its endpoint changes (as the Vue
 * console keyed its RouterView by endpoint); within one page, params and query change in place,
 * so a page follows currentRoute() in bindings and effects. The page host moves one page out and
 * the next in as navigation goes (components/frame/PageStack.tsx).
 */
export function PageView() {
  return <PageStack keyOf={pageInstanceKey} render={(route) => PAGES[route.page]()} stacked={() => isMobile()} onPresented={notePresentedPage} />;
}

export { pageInstanceKey };
