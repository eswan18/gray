// The panel's one way to the drafts store. At merge this path becomes
// "@/lib/drafts" (the shared store) and features/task/drafts.ts goes.
import { clearDraft, readDraft, writeDraft } from "@/features/task/drafts";

/**
 * The draft of one field being edited in the panel, named "title:<task id>"
 * or "description:<task id>" (web design 7). It holds text only while it
 * differs from what the task has: typing it back as it was removes it, so
 * no draft is kept for a field the person has not changed. close() removes
 * it once the edit is sent or cancelled. The text is never logged.
 */
export function fieldDraft(name: string) {
  return {
    /** The text kept for the field, "" when there is none. */
    read: (): string => readDraft(name),
    /** Keeps text, typed into the field whose saved value is saved; the same text is no draft. */
    keep: (text: string, saved: string): void => {
      if (text === saved) clearDraft(name);
      else writeDraft(name, text);
    },
    /** The edit was sent or cancelled: nothing is kept. */
    close: (): void => clearDraft(name),
  };
}
