import type { Said } from "@/lib/phrase";

/** Words the app says (lib/phrase.ts): its own as text, each name or typed fragment in a <bdi>. */
export function Words({ said }: { said: Said }) {
  if (typeof said === "string") return said;
  return said.map((piece, i) =>
    typeof piece === "string" ? piece : <bdi key={i}>{piece.bdi}</bdi>,
  );
}
