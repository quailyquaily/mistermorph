// The phone's bottom navigation draws the selected slot's glyph in the primary buttons' colour
// (`primary`, the dark blue of the Send and Save buttons), not the lighter `blue`, and the other
// glyphs quiet (`muted-foreground`) (components/frame/MobileBottomNav.tsx).
import { expect, test } from "nsh/test";
import theme from "../theme.json";

test("the selected glyph's primary is the primary buttons' own colour in both built-in themes, and not the accent where the two differ", () => {
  const vars = (theme as { cssVars: Record<string, Record<string, string>> }).cssVars;
  // Midnight (the dark palette) has one gold for both: its primary is its accent.
  const primary: Record<string, string> = { light: "#39587b", dark: "#cfa35a" };
  for (const scheme of ["light", "dark"]) {
    expect(vars[scheme].primary.toLowerCase()).toBe(primary[scheme]);
    if (scheme === "light") expect(vars[scheme].primary.toLowerCase()).not.toBe(vars[scheme].blue.toLowerCase());
    expect(vars[scheme]["muted-foreground"]).toBeDefined();
  }
});
