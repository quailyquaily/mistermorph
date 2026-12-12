// The speech ability and route in Settings: what a profile with it is said to do, which checks its
// connection test runs, and the route's own rule (its profile must have the ability).
import { expect, test } from "nsh/test";
import { PROFILE_ABILITY_OPTIONS } from "../lib/core/config-options.js";
import { ROUTE_PURPOSES, routeFromValue, routeProblems as routeProblemsOf } from "../lib/core/model-routes.js";
import { profileAbilitySummaryKeys } from "../lib/core/profile-abilities.js";
import { profileBenchmarkIds } from "../lib/core/setup-benchmarks.js";

// model-routes.js is untyped: its defaults make the checker take `known` for null.
const routeProblems = routeProblemsOf as unknown as (
  route: unknown,
  known: string[] | null,
  options: { single?: boolean; ability?: string; abilitiesOf?: (name: string) => string[] | null },
) => string[];

test("speech is an ability a profile can have, alone or beside the others", () => {
  expect(PROFILE_ABILITY_OPTIONS.includes("speech")).toBe(true);
  expect(profileAbilitySummaryKeys(["speech"])).toEqual(["settings_llm_abilities_summary_speech_only"]);
  expect(profileAbilitySummaryKeys(["text", "speech"])).toEqual(["settings_llm_abilities_summary_text", "settings_llm_abilities_summary_also_speech"]);
  expect(profileAbilitySummaryKeys(["transcription", "speech"])).toEqual([
    "settings_llm_abilities_summary_transcription_only",
    "settings_llm_abilities_summary_also_speech",
  ]);
});

test("a profile with speech is tested by speaking; one with only speech by nothing else", () => {
  expect(profileBenchmarkIds(["speech"], false)).toEqual(["speech"]);
  expect(profileBenchmarkIds(["text", "speech"], false).at(-1)).toBe("speech");
  expect(profileBenchmarkIds(["text"], false).includes("speech")).toBe(false);
});

test("the speech route takes one profile that has the ability, and is off when unset", () => {
  const purpose = (ROUTE_PURPOSES as { key: string; path: string; single?: boolean; unsetOff?: boolean; ability?: string }[]).find((item) => item.key === "speech")!;
  expect(purpose.path).toBe("llm.routes.speech");
  expect(purpose.single && purpose.unsetOff).toBe(true);
  const abilitiesOf = (name: string) => ({ voice: ["speech"], chat: [], ears: ["transcription"] } as Record<string, string[]>)[name] ?? null;
  const problems = (profile: string) => routeProblems(routeFromValue(profile), ["voice", "chat", "ears"], { single: true, ability: purpose.ability, abilitiesOf });
  expect(problems("voice")).toEqual([]);
  expect(problems("chat")).toEqual(['Profile "chat" does not have the speech ability. Check it in the profile.']);
  expect(problems("ears").length).toBe(1);
  // An unset route has nothing to check, and other routes ask for no ability.
  expect(routeProblems(routeFromValue(""), ["voice"], { single: true, ability: "speech", abilitiesOf })).toEqual([]);
  expect(routeProblems(routeFromValue("chat"), ["chat"], { single: true, abilitiesOf })).toEqual([]);
});
