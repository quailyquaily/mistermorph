// DailyUsagePanel in a real browser when the hidden app iframe's own `requestAnimationFrame` is
// dead (0 Hz, as in Gecko/Firefox): initial load lands immediately on the fetched totals (never
// stuck at $0.00 / 0 / -), and switching Cost <-> Tokens rolls through `pageWindow()`'s rAF.
// Run: `nsh test --target web tests/web/daily-usage.test.tsx`.
import { expect, open, test } from "nsh/test";

test("DailyUsagePanel shows initial figures and rolls across Cost and Tokens when hidden-frame rAF is 0 Hz", async () => {
  const app = await open("../fixtures/daily-usage-app.tsx", { width: 1200, height: 900, locale: "en-US" } as any);
  await app.waitFor("AGENT TOTAL");
  await app.waitFor("CODER TOTAL");
  await app.waitFor("id:stats-daily-figures >> text:$14.00");
  await app.waitFor("id:stats-daily-figures >> text:$21.00");
  await app.waitFor("id:stats-daily-figures >> text:60%");
  expect(app.shows("id:stats-daily-figures >> text:$0.00")).toBe(false);

  await app.press("role:tab[Tokens]");
  await app.waitFor("id:stats-daily-figures >> text:26.25K");
  await app.waitFor("id:stats-daily-figures >> text:17.5K");

  await app.press("role:tab[Cost]");
  await app.waitFor("id:stats-daily-figures >> text:$14.00");
  await app.waitFor("id:stats-daily-figures >> text:$21.00");
  app.dispose();
});
