import { useCallback, useRef, useState } from "react";

import { isApiError } from "@/api/errors";
import type { TaskPatch } from "@/api/types.gen";
import { useTaskPanelHost } from "@/features/task/task-host";

/** Sends one field's patch: the panel's useTaskEdit(task).mutateAsync, which rejects with the ApiError. */
export type SaveTask = (patch: TaskPatch) => Promise<unknown>;

/** The server's messages for the members names, from a refusal of the patch; null when it has none for them. */
export function fieldMessage(err: unknown, names: readonly string[]): string | null {
  if (!isApiError(err) || err.kind !== "validation") return null;
  const messages = names.flatMap((name) => err.fields[name] ?? []);
  return messages.length > 0 ? messages.join(" ") : null;
}

/**
 * How a field sends its edit and hears back. send does not wait: the
 * screen already shows the edit (useTaskEdit). A refusal with a message
 * for one of the field's members (names) is error, shown beside the field;
 * any other failure goes to the host's report, except not found, for
 * which the panel closes (TaskView). A message from an earlier edit of the
 * field is dropped once a later one is sent.
 *
 * refuse says, in the same place, why an edit was not sent at all (a lead
 * that is no number of days), or takes that back with undefined: the
 * picker it was typed in may have closed, and the message is then beside
 * the field, as the server's would be.
 */
export function useFieldSave(save: SaveTask, names: readonly string[]) {
  const host = useTaskPanelHost();
  const [error, setError] = useState<string>();
  const latest = useRef(0);
  const send = useCallback(
    (patch: TaskPatch, onFailure?: () => void) => {
      const n = ++latest.current;
      setError(undefined);
      save(patch).catch((err: unknown) => {
        if (n !== latest.current) return;
        if (!(isApiError(err) && err.kind === "not-found")) onFailure?.();
        const message = fieldMessage(err, names);
        if (message !== null) setError(message);
        else if (!(isApiError(err) && err.kind === "not-found")) host.report(err, "saved");
      });
    },
    [save, names, host],
  );
  return { error, send, refuse: setError };
}
