// The sizes and line heights nsh's TextView draws its parts with (nsh 0.6.0, text_view/view.rs), as
// the size tokens: a part that keeps TextView's own size follows the font size setting too
// (docs/console/font-size.md). What a caller's classes say of a part comes after and wins. The document's
// own text is the caller's `class`.
import type { TextViewClasses } from "nsh/base";

export const MARKDOWN_SIZES = {
  heading1: "text-(--text-27) leading-(--leading-33-75)",
  heading2: "text-(--text-20) leading-(--leading-27)",
  heading3: "text-(--text-17) leading-(--leading-22-95)",
  heading4: "text-(--text-15) leading-(--leading-20-25)",
  heading5: "text-(--text-15) leading-(--leading-20-25)",
  heading6: "text-(--text-15) leading-(--leading-20-25)",
  codeBlock: "text-(--text-13) leading-(--leading-20-8)",
  code: "text-(--text-13)",
  keyboard: "text-(--text-13)",
  math: "text-(--text-13)",
  small: "text-(--text-13)",
  superscript: "text-(--text-12)",
  subscript: "text-(--text-12)",
  footnoteReference: "text-(--text-12)",
  footnotes: "text-(--text-13) leading-(--leading-20-8)",
  table: "text-(--text-14) leading-(--leading-21-7)",
  tableHeaderCell: "text-(--text-13)",
} satisfies TextViewClasses;

/** `classes` over TextView's own sizes, part by part. */
export function markdownClasses(classes: TextViewClasses = {}): TextViewClasses {
  const own: Record<string, string | null | undefined> = { ...classes };
  // The header's cells come after `tableCell`: a size given to every cell is theirs too.
  const size = (part: string) =>
    part === "tableHeaderCell" && own.tableCell ? "" : ((MARKDOWN_SIZES as Record<string, string>)[part] ?? "");
  return Object.fromEntries(
    [...new Set([...Object.keys(MARKDOWN_SIZES), ...Object.keys(own)])].map((part) => [part, `${size(part)} ${own[part] ?? ""}`.trim()]),
  );
}
