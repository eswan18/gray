import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient, type QueryClient, type QueryKey } from "@tanstack/react-query";
import { useId, useMemo, useState, type FormEvent, type RefObject } from "react";

import { isApiError } from "@/api/errors";
import { keys } from "@/api/keys";
import { useRefetchGate, type RefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { User } from "@/api/types.gen";
import { describeFailure, messageOf } from "@/lib/report";
import { browserTimeZone } from "@/lib/sign-in";
import { isIanaZone, timezones } from "@/lib/timezones";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { toast } from "@/ui/toast-store";

export const ZONE_WARNING = "Dates, “today” and what is overdue will be read in the new time zone.";

type Layout = "desktop" | "phone";

/** Whether reading key runs the server's roll-forward: a task list or a task (query-client.ts). */
function rollsForward(key: QueryKey): boolean {
  return key[0] === keys.taskLists[0] || key[0] === keys.task("")[0];
}

/**
 * After a change of zone, everything the server computes from it (today,
 * what is overdue or ready, every date a task shows) is read again. The
 * task lists and tasks go through the refetch gate, since reading them runs
 * roll-forward, which must wait while an undo window is open (web design
 * 6); everything else is read now. me is not: the PATCH answered with it.
 */
function readAgain(qc: QueryClient, gate: RefetchGate): void {
  void qc.invalidateQueries({
    predicate: (q) => !rollsForward(q.queryKey) && q.queryKey[0] !== keys.me[0],
  });
  for (const q of qc.getQueryCache().findAll({ queryKey: keys.task("").slice(0, 1) })) {
    const taskId = q.queryKey[1];
    if (typeof taskId === "string") gate.taskChanged(taskId);
  }
  gate.invalidateLists();
}

/**
 * The account's time zone (web design 6, "Time zone"): a native select of
 * the zones Gray accepts (lib/timezones.ts), the device's offered when it
 * differs, and a warning that dates will be read in the new zone. Save
 * sends PATCH /api/v1/me with the zone alone; a refusal shows the server's
 * message here, and the dialog stays open. Opened from the account menu,
 * which passes the element focus returns to.
 */
export function TimezoneDialog(props: {
  me: User;
  open: boolean;
  onOpenChange(open: boolean): void;
  layout: Layout;
  /** Where focus goes when the dialog closes; Radix's default when left out. */
  returnFocusTo?: RefObject<HTMLElement | null>;
}) {
  const phone = props.layout === "phone";
  return (
    <Dialog.Root open={props.open} onOpenChange={props.onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-inverse/40" />
        <Dialog.Content
          onCloseAutoFocus={(event) => {
            const target = props.returnFocusTo?.current;
            if (!target) return;
            event.preventDefault();
            target.focus();
          }}
          className={cn(
            "fixed top-1/2 left-1/2 z-50 flex w-[440px] max-w-[calc(100vw-32px)] -translate-x-1/2 -translate-y-1/2 flex-col gap-3",
            "rounded-lg border border-line bg-raised p-6 text-fg shadow-[0_4px_14px_rgba(0,0,0,0.22)]",
            phone && "px-4 py-5",
          )}
        >
          <Dialog.Title className="text-[19px] leading-[1.3] font-semibold">Time zone</Dialog.Title>
          <Dialog.Description className="text-muted">{ZONE_WARNING}</Dialog.Description>
          <ZoneForm me={props.me} phone={phone} onDone={() => props.onOpenChange(false)} />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/** The dialog's form: mounted while the dialog is open, so each opening starts afresh. */
function ZoneForm({ me, phone, onDone }: { me: User; phone: boolean; onDone(): void }) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const device = useMemo(() => browserTimeZone(), []);
  const zones = useMemo(() => timezones(me.timezone, device), [me.timezone, device]);
  const [choice, setChoice] = useState(zones.includes(me.timezone) ? me.timezone : "");
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const selectId = useId();
  const errorId = useId();

  async function save(event: FormEvent) {
    event.preventDefault();
    if (saving) return;
    if (!zones.includes(choice) || !isIanaZone(choice)) {
      setError("Choose a time zone from the list.");
      return;
    }
    if (choice === me.timezone) {
      onDone();
      return;
    }
    setSaving(true);
    setError(null);
    try {
      const saved = await api.updateMe({ timezone: choice });
      qc.setQueryData(keys.me, saved);
      readAgain(qc, gate);
      toast.show({ title: `Time zone is now ${saved.timezone}.` });
      onDone();
    } catch (err) {
      if (isApiError(err) && err.kind === "signed-out") return; // the gate shows sign-in
      let message = messageOf(err); // a refusal's own words: the field's, or the server's
      if (isApiError(err) && err.kind === "outcome-unknown") {
        // It may have been changed: read the account again, and say so.
        void qc.invalidateQueries({ queryKey: keys.me });
        message = describeFailure(err, "changed", "the time zone")?.title ?? message;
      }
      setError(message);
      setSaving(false);
    }
  }

  const control = phone ? "min-h-11" : "min-h-8";
  return (
    <form onSubmit={(e) => void save(e)} className="flex flex-col gap-3">
      <label htmlFor={selectId} className="text-muted">
        Time zone
      </label>
      <select
        id={selectId}
        value={choice}
        onChange={(e) => {
          setChoice(e.target.value);
          setError(null);
        }}
        aria-describedby={error ? errorId : undefined}
        aria-invalid={error ? true : undefined}
        className={cn("w-full rounded-md border border-control bg-raised px-2 text-fg", control)}
      >
        {choice === "" ? (
          <option value="" disabled>
            Choose a time zone
          </option>
        ) : null}
        {zones.map((zone) => (
          <option key={zone} value={zone}>
            {zone.replaceAll("_", " ")}
          </option>
        ))}
      </select>
      {device !== choice && zones.includes(device) && device !== me.timezone ? (
        <Button
          variant="ghost"
          className={cn("self-start px-0 underline underline-offset-2", phone && "min-h-11")}
          onClick={() => {
            setChoice(device);
            setError(null);
          }}
        >
          Use this device's zone ({device})
        </Button>
      ) : null}
      {error ? (
        <p id={errorId} role="alert" className="text-warn [overflow-wrap:anywhere]">
          {error}
        </p>
      ) : null}
      <div className="mt-2 flex justify-end gap-2">
        <Dialog.Close asChild>
          <Button variant="plain" className={cn(phone && "min-h-11")}>
            Cancel
          </Button>
        </Dialog.Close>
        <Button
          type="submit"
          variant="plain"
          aria-disabled={saving || undefined}
          className={cn("font-medium", phone && "min-h-11")}
        >
          {saving ? "Saving…" : "Save"}
        </Button>
      </div>
    </form>
  );
}
