// A test entry for tests/chat-code-copy.test.tsx and tests/web/chat-code-copy.test.tsx: a reply's
// Markdown (ChatMarkdown) with two code blocks in a reply's column, a short one and one whose
// first line is far wider than any phone, between two paragraphs.
import { mount, platform, Scroll, Text, View } from "nsh";
import { ChatMarkdown } from "../../components/chat/ChatMarkdown";

export const SHORT_CODE = "go test ./...";
export const WIDE_CODE = [
  `const report = await fetch("https://example.com/api/v1/reports/quarterly?region=eu-west-2&format=json&include=totals,owners,notes");`,
  "console.log(report.status);",
].join("\n");

const SOURCE = ["Before the code.", "", "```sh", SHORT_CODE, "```", "", "```ts", WIDE_CODE, "```", "", "After the code."].join("\n");

mount(() => (
  <Scroll class="flex-1 bg-paper" testID="code-scroll">
    <View class="w-full max-w-[736px] self-center p-3">
      <ChatMarkdown source={SOURCE} copyLabel="Copy code" />
      {/* What the page takes the screen for: a browser measures it (tests/web/chat-code-copy.test.tsx). */}
      <Text class="text-xs" testID="code-screen">{`desktop: ${platform.desktop}`}</Text>
      <View class="h-[900px]" />
    </View>
  </Scroll>
));
