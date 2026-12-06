import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import {
  useCallback,
  useEffect,
  useEffectEvent,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";

import { useRefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { FilterError, SavedFilter } from "@/api/types.gen";
import { createFilter, updateFilter } from "@/features/manage/writes";
import { nameProblem, normalizeName } from "@/features/pickers/names";
import { phraseText } from "@/lib/phrase";
import { clauseTooLong, MAX_WHERE_BYTES } from "@/features/search/parse-input";
import { commandKey } from "@/features/search/search-help";
import { WhereError } from "@/features/search/where-error";
import { clearDraft, readDraft, writeDraft } from "@/lib/drafts";
import { messageOf } from "@/lib/report";
import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { control, controlClass } from "@/ui/control";
import { Kbd } from "@/ui/kbd";

/** How long after the last key the clause is checked. */
export const CHECK_DELAY_MS = 400;

export const CLAUSE_REQUIRED = "Write a WHERE clause.";
export const CLAUSE_TOO_LONG = `The clause is longer than ${MAX_WHERE_BYTES.toLocaleString("en-GB")} bytes.`;
/** A clause the server's check found valid: in Manage, where no list is shown. */
export const VALID_NEW = "The clause is valid.";
/** The same on the filter's screen, where the list below is the saved filter's until Save. */
export const VALID_EDIT =
  "The clause is valid. Save runs it; the list below is still the saved one.";

/** What the server's check said of a clause, for the text it checked. */
type Verdict =
  | { text: string; state: "valid" }
  | { text: string; state: "refused"; refusal: FilterError }
  /** The check itself failed (no answer, busy): Save checks again. */
  | { text: string; state: "failed"; message: string };

export type FilterEditorProps = {
  /** The saved filter changed, on its own screen; left out, a new one, in Manage. */
  filter?: SavedFilter;
  layout: Layout;
  /** Saved (or nothing changed): the filter as it is now. The caller closes the editor and puts focus where it belongs. */
  onSaved(filter: SavedFilter): void;
  /** Cancel or Escape: the caller closes the editor, the screen as it was; the clause's draft is gone. */
  onCancel(): void;
  /** The filter was deleted elsewhere: a toast said so; the caller closes the editor. Cancel's when left out. */
  onGone?(): void;
  /** Whether focus goes to the name as the editor opens: not when it opens of itself, on a draft kept from before a reload. */
  focusOnOpen?: boolean;
};

/** The name of the clause's draft (lib/drafts.ts): filter:<id>, or filter:new. */
export function filterDraftName(filter?: Pick<SavedFilter, "id">): string {
  return `filter:${filter?.id ?? "new"}`;
}

const checkable = (text: string) => text.trim() !== "" && !clauseTooLong(text);

/**
 * A saved filter's editor (phase 2 design 7.3): a name, and a WHERE clause
 * in the search's monospace field, used for a new filter in Manage and for
 * a saved one on its own screen.
 *
 *   - The clause is checked as it is typed, CHECK_DELAY_MS after the last
 *     key, by POST /filters/validate, which runs nothing, takes no filter
 *     turn and touches no table. Valid, a polite status says so; refused,
 *     the search's WhereError (the server's message, a caret at its
 *     position) in an alert, the field invalid. A check still on its way
 *     when the text changes is stopped, and its answer never shown.
 *   - Save (or ⌘/Ctrl+Enter in either field, or Enter in the name) sends
 *     only when the name passes names.ts and the clause was last found
 *     valid; a clause not yet checked is checked first, at once. A new
 *     filter is a POST; a saved one's change a PATCH of what changed
 *     (features/manage/writes.ts). One save at a time.
 *   - Cancel, or Escape in either field (heard before anything else, and
 *     no further, so the screen around keeps it), puts the screen back.
 *   - The clause is a draft while it is edited (lib/drafts.ts,
 *     filterDraftName), opened with when there is one, gone once saved or
 *     cancelled; for a saved filter, only while it differs from the saved
 *     clause. The name is a name, not a draft, as a picker's is.
 *   - The clause is stored exactly as typed: never trimmed or changed.
 */
export function FilterEditor({
  filter,
  layout,
  onSaved,
  onCancel,
  onGone,
  focusOnOpen = true,
}: FilterEditorProps) {
  const phone = layout === "phone";
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const draftName = filterDraftName(filter);
  const [name, setName] = useState(filter?.name ?? "");
  const [clause, setClause] = useState(() => readDraft(draftName) || filter?.where || "");
  const [verdict, setVerdict] = useState<Verdict | null>(null);
  // Save was pressed: a blank name or clause is said until it changes.
  const [nameTried, setNameTried] = useState(false);
  const [clauseTried, setClauseTried] = useState(false);
  /** What the server said of a save, beside its field, or under the buttons. */
  const [problem, setProblem] = useState<{ message: string; field?: "name" | "where" } | null>(
    null,
  );
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const mounted = useRef(true);
  const root = useRef<HTMLFormElement>(null);
  const nameRef = useRef<HTMLInputElement>(null);
  const clauseRef = useRef<HTMLTextAreaElement>(null);
  const pending = useRef<{
    text: string;
    controller: AbortController;
    promise: Promise<Verdict | null>;
  } | null>(null);
  const ids = {
    name: useId(),
    nameMessage: useId(),
    clause: useId(),
    clauseMessage: useId(),
    status: useId(),
    problem: useId(),
  };

  useEffect(() => {
    mounted.current = true;
    if (focusOnOpen) nameRef.current?.focus({ preventScroll: true });
    root.current?.scrollIntoView({ block: "nearest" });
    return () => {
      mounted.current = false;
      pending.current?.controller.abort();
    };
  }, [focusOnOpen]);

  /** Checks text with the server, once for each text; null when stopped. */
  const check = useCallback((text: string): Promise<Verdict | null> => {
    if (pending.current?.text === text) return pending.current.promise;
    pending.current?.controller.abort();
    const controller = new AbortController();
    const promise = (async (): Promise<Verdict | null> => {
      try {
        const v = await api.validateFilter(text, controller.signal);
        return v.valid
          ? { text, state: "valid" }
          : {
              text,
              state: "refused",
              refusal: v.error ?? {
                kind: "invalid",
                message: "The clause was refused.",
                position: null,
              },
            };
      } catch (err) {
        if (controller.signal.aborted) return null;
        return { text, state: "failed", message: messageOf(err) };
      }
    })().then((v) => {
      if (pending.current?.controller === controller) pending.current = null;
      if (v !== null && mounted.current) setVerdict(v);
      return v;
    });
    pending.current = { text, controller, promise };
    return promise;
  }, []);

  // The clause checked CHECK_DELAY_MS after the last key; a check of an
  // older text stopped at once.
  useEffect(() => {
    if (pending.current !== null && pending.current.text !== clause) {
      pending.current.controller.abort();
      pending.current = null;
    }
    if (!checkable(clause) || verdict?.text === clause) return;
    const timer = setTimeout(() => void check(clause), CHECK_DELAY_MS);
    return () => clearTimeout(timer);
  }, [clause, verdict, check]);

  // The draft follows the clause; a saved filter's only while it differs.
  useEffect(() => {
    if (filter !== undefined && clause === filter.where) clearDraft(draftName);
    else writeDraft(draftName, clause);
  }, [clause, filter, draftName]);

  const cancel = () => {
    if (inFlight.current) return;
    clearDraft(draftName);
    onCancel();
  };
  const onEscape = useEffectEvent((e: globalThis.KeyboardEvent) => {
    if (e.key !== "Escape" || e.isComposing || e.keyCode === 229) return;
    if (!(e.target instanceof Node) || !root.current?.contains(e.target)) return;
    e.preventDefault();
    e.stopPropagation();
    cancel();
  });
  useEffect(() => {
    const listener = (e: globalThis.KeyboardEvent) => onEscape(e);
    window.addEventListener("keydown", listener, true);
    return () => window.removeEventListener("keydown", listener, true);
  }, []);

  async function save() {
    if (inFlight.current) return;
    setProblem(null);
    if (nameProblem(name, "filter", { adding: true }) !== null) {
      setNameTried(true);
      nameRef.current?.focus();
      return;
    }
    if (clause.trim() === "" || clauseTooLong(clause)) {
      setClauseTried(true);
      clauseRef.current?.focus();
      return;
    }
    inFlight.current = true;
    setBusy(true);
    try {
      const text = clause;
      const known = verdict?.text === text && verdict.state !== "failed" ? verdict : null;
      const v = known ?? (await check(text));
      if (!mounted.current) return;
      if (v === null || v.state !== "valid") {
        clauseRef.current?.focus();
        return;
      }
      const sent = normalizeName(name);
      const result = filter
        ? await updateFilter({ qc, gate }, filter, { name: sent, where: text })
        : await createFilter({ qc, gate }, sent, text);
      if (result.ok) {
        clearDraft(draftName);
        onSaved(result.value);
        return;
      }
      if (result.gone) {
        clearDraft(draftName);
        (onGone ?? onCancel)();
        return;
      }
      if (!mounted.current) return;
      // A filter's refusals are the app's words or the server's, never a name of the person's.
      setProblem({ message: phraseText(result.message), field: result.field });
      if (result.field === "name") nameRef.current?.focus();
      else if (result.field === "where") clauseRef.current?.focus();
    } finally {
      inFlight.current = false;
      if (mounted.current) setBusy(false);
    }
  }

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement | HTMLTextAreaElement>) => {
    if (e.key !== "Enter" || e.nativeEvent.isComposing || e.keyCode === 229) return;
    if (e.metaKey || e.ctrlKey) {
      e.preventDefault();
      if (!e.repeat) void save();
    }
  };

  // What is said of the name: a refusal of names.ts, else the server's.
  const nameMessage =
    nameProblem(name, "filter", { adding: nameTried }) ??
    (problem?.field === "name" ? problem.message : null);

  // What is said of the clause: too long, missing, the server's refusal on
  // save, or the check's verdict for the text as it is now.
  const current = verdict?.text === clause ? verdict : null;
  let clauseAlert = null;
  if (clauseTooLong(clause)) clauseAlert = <p className="text-warn">{CLAUSE_TOO_LONG}</p>;
  else if (clause.trim() === "" && clauseTried)
    clauseAlert = <p className="text-warn">{CLAUSE_REQUIRED}</p>;
  else if (problem?.field === "where")
    clauseAlert = <p className="text-warn [overflow-wrap:anywhere]">{problem.message}</p>;
  else if (current?.state === "failed")
    clauseAlert = <p className="text-warn">{current.message}</p>;
  const refusal = clauseAlert === null && current?.state === "refused" ? current.refusal : null;
  const valid = clauseAlert === null && current?.state === "valid";
  const clauseInvalid = clauseAlert !== null || refusal !== null;
  const general = problem !== null && problem.field === undefined ? problem.message : null;

  const fieldClass = cn(controlClass, "w-full min-w-0", phone && "min-h-11");

  return (
    <form
      ref={root}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
      className="flex w-full min-w-0 flex-col gap-3"
    >
      <div className="flex flex-col gap-1.5">
        <label htmlFor={ids.name} className="text-small text-muted">
          {filter ? "Name" : "Name of the new filter"}
        </label>
        <input
          ref={nameRef}
          id={ids.name}
          type="text"
          value={name}
          onChange={(e) => {
            setName(e.target.value);
            setNameTried(false);
            if (problem?.field === "name") setProblem(null);
          }}
          onKeyDown={onKeyDown}
          readOnly={busy}
          autoComplete="off"
          enterKeyHint="done"
          aria-invalid={nameMessage !== null ? true : undefined}
          aria-describedby={nameMessage !== null ? ids.nameMessage : undefined}
          className={cn(fieldClass, !phone && "max-w-[400px]")}
        />
        {nameMessage !== null && (
          <p
            id={ids.nameMessage}
            role="alert"
            className="text-small text-warn [overflow-wrap:anywhere]"
          >
            {nameMessage}
          </p>
        )}
      </div>
      <div className="flex flex-col gap-1.5">
        <label htmlFor={ids.clause} className="text-small text-muted">
          WHERE clause
        </label>
        <textarea
          ref={clauseRef}
          id={ids.clause}
          value={clause}
          onChange={(e) => {
            setClause(e.target.value);
            setClauseTried(false);
            if (problem?.field === "where") setProblem(null);
          }}
          onKeyDown={onKeyDown}
          readOnly={busy}
          rows={3}
          placeholder="is_ready AND priority = 1"
          autoComplete="off"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          aria-invalid={clauseInvalid ? true : undefined}
          aria-describedby={clauseInvalid ? ids.clauseMessage : undefined}
          className={cn(
            control,
            "w-full min-w-0 resize-y py-2 font-mono text-[13px] leading-[1.5]",
            // Three lines, and taller as it grows, where the browser can.
            "field-sizing-content min-h-[calc(4.5em+18px)] max-h-[60vh]",
          )}
        />
        {refusal !== null ? (
          <WhereError
            clause={clause}
            message={refusal.message}
            position={refusal.position}
            id={ids.clauseMessage}
          />
        ) : clauseAlert !== null ? (
          <div role="alert" id={ids.clauseMessage} className="text-small">
            {clauseAlert}
          </div>
        ) : null}
        {/* Always there, so that what it comes to say is announced. */}
        <p
          role="status"
          id={ids.status}
          className="flex min-h-[17px] items-center gap-1.5 text-small text-muted"
        >
          {valid ? (
            <>
              <Check aria-hidden="true" size={14} className="shrink-0" />
              {filter ? VALID_EDIT : VALID_NEW}
            </>
          ) : null}
        </p>
      </div>
      {general !== null && (
        <p role="alert" id={ids.problem} className="text-small text-warn [overflow-wrap:anywhere]">
          {general}
        </p>
      )}
      {/* The panel's editors' order: the action, then Cancel, under the fields. */}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="plain" size={layout} aria-disabled={busy || undefined}>
          {filter ? "Save" : "Save filter"}
        </Button>
        <Button variant="ghost" size={layout} aria-disabled={busy || undefined} onClick={cancel}>
          Cancel
        </Button>
        {phone ? null : (
          <span className="text-small text-muted">
            <Kbd>{commandKey()}</Kbd> <Kbd>Enter</Kbd> saves
          </span>
        )}
      </div>
    </form>
  );
}
