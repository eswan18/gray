/**
 * A sentence with the person's words in it: each name or typed fragment
 * inserted is kept apart from the sentence around it ({ bdi }), so that
 * right-to-left text, or a direction override, in a name cannot reorder
 * the rest of the sentence (web/CLAUDE.md, "A name or typed word inside a
 * sentence the app shows goes in a <bdi>"). ui/words.tsx renders each such
 * piece in a <bdi>.
 */
export type Phrase = readonly (string | { bdi: string })[];

/** What a message beside a field may be: the app's own words, or a phrase holding the person's. */
export type Said = string | Phrase;

/**
 * phrase`No project is called “${name}”…`: the sentence, each string
 * inserted one of the person's (isolated), each Phrase inserted the app's
 * own words (as they are).
 */
export function phrase(strings: TemplateStringsArray, ...values: (string | Phrase)[]): Phrase {
  const out: (string | { bdi: string })[] = [strings[0]];
  values.forEach((v, i) => {
    if (typeof v === "string") out.push({ bdi: v });
    else out.push(...v);
    out.push(strings[i + 1]);
  });
  return out.filter((piece) => piece !== "");
}

/** A phrase as plain text: for a status, a description, a test's comparison. */
export function phraseText(p: Said): string {
  if (typeof p === "string") return p;
  return p.map((piece) => (typeof piece === "string" ? piece : piece.bdi)).join("");
}
