import { lazy, Suspense } from "react";

import { Linkified } from "@/lib/linkify";

/**
 * Where the app shows a task's description as markdown (lib/markdown.tsx).
 * The parser is a chunk of its own, loaded when a description is first
 * shown, so that the list screens' first load carries none of it. Until it
 * arrives the description shows as plain text with its links (Linkified),
 * never a blank; once it has, every description renders at once. A chunk
 * that cannot be loaded leaves the plain text: the stale-bundle recovery
 * (lib/stale-bundle.ts) reloads the page for it once, and the description
 * is never the panel's error.
 */
const importMarkdown = () => import("@/lib/markdown");

let loaded: Awaited<ReturnType<typeof importMarkdown>> | undefined;

/** The markdown's code, once it has arrived; for a test file that shows a description, so that its tests wait on the panel, not on the import. */
export const loadMarkdown = async () => (loaded ??= await importMarkdown()).Markdown;

type Props = { text: string; headingLevel: 2 | 3 };

const LazyMarkdown = lazy(async () => {
  try {
    return { default: await loadMarkdown() };
  } catch {
    return { default: ({ text }: Props) => <Linkified text={text} /> };
  }
});

export function MarkdownText(props: Props) {
  if (loaded) return <loaded.Markdown {...props} />;
  return (
    <Suspense fallback={<Linkified text={props.text} />}>
      <LazyMarkdown {...props} />
    </Suspense>
  );
}
