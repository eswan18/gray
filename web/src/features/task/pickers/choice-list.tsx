import { Check } from "lucide-react";
import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import type { FieldLayout } from "@/features/task/fields/field-row";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";
import { menuItem, menuMark } from "@/ui/menu-item";

export type Choice = {
  /** Which it is: what onChoose is given. */
  key: string;
  /** Its words: the option's name, and what the filter matches. */
  label: string;
  /** What it shows in place of its words (Priority's badge); its name stays label. */
  shown?: ReactNode;
  /** A few words beside it, which describe it ("Repeating tasks only"). */
  aside?: string;
  disabled?: boolean;
  /**
   * Not a value but something to do ("New project…"): last, under a rule,
   * never checked, and always offered, whatever the filter holds.
   */
  action?: boolean;
};

export type ChoiceListProps = {
  /** The list's name, the row's label. */
  label: string;
  choices: readonly Choice[];
  /** The key of the choice the task has: checked, and where the keys start. */
  current: string | null;
  onChoose(key: string): void;
  layout: FieldLayout;
  /** A field above the list that narrows it as it is typed in, named so ("Filter projects"). */
  filter?: { label: string; none: string };
  /** What describes the list (a form's notes and refusals, the repeat's). */
  describedBy?: string;
  invalid?: boolean;
};

/** Whether choice is offered for what was typed: its words hold it, case aside. */
function matches(choice: Choice, typed: string): boolean {
  if (choice.action || typed.trim() === "") return true;
  return choice.label.toLocaleLowerCase().includes(typed.trim().toLocaleLowerCase());
}

/**
 * A picker's list of choices (Priority's, When overdue's, Project's): a
 * listbox whose options are drawn as a menu's items (ui/menu-item.ts), the
 * task's own checked and marked selected. The keys move through the
 * choices that can be chosen (the arrows, and Home and End), the one they
 * are on shown as the pointer's is; Enter, Space or a click chooses. Focus
 * stays on the list itself, which names the option it is on
 * (aria-activedescendant).
 *
 * With filter, focus is in a field above it instead, a combobox that
 * narrows the list to the choices whose words hold what is typed; the
 * arrows and Enter work from there, and Home and End stay the field's.
 */
export function ChoiceList({
  label,
  choices,
  current,
  onChoose,
  layout,
  filter,
  describedBy,
  invalid,
}: ChoiceListProps) {
  const id = useId();
  const [typed, setTyped] = useState("");
  const shown = choices.filter((c) => matches(c, typed));
  const usable = shown.filter((c) => !c.disabled);
  const start = () =>
    usable.find((c) => c.key === current && !c.action)?.key ?? usable[0]?.key ?? null;
  const [active, setActive] = useState<string | null>(start);
  // What the keys are on, kept among the choices offered.
  const on = usable.some((c) => c.key === active) ? active : (usable[0]?.key ?? null);
  const optionId = (key: string) => `${id}-${choices.findIndex((c) => c.key === key)}`;

  // Focus starts where the keys are, as it is shown: the list may come
  // after the picker opened (its choices read first), or come back (from
  // Project's new project's form).
  const keys = useRef<HTMLElement>(null);
  useEffect(() => {
    keys.current?.focus();
  }, []);

  useEffect(() => {
    if (on === null) return;
    // jsdom has no scrollIntoView.
    document.getElementById(optionId(on))?.scrollIntoView?.({ block: "nearest" });
  });

  const move = (by: number) => {
    if (usable.length === 0) return;
    const at = usable.findIndex((c) => c.key === on);
    const next = Math.min(usable.length - 1, Math.max(0, at + by));
    setActive(usable[next]!.key);
  };

  const onKeyDown = (e: KeyboardEvent) => {
    const field = filter !== undefined;
    if (e.key === "ArrowDown") move(1);
    else if (e.key === "ArrowUp") move(-1);
    else if (e.key === "Home" && !field) move(-usable.length);
    else if (e.key === "End" && !field) move(usable.length);
    else if (e.key === "Enter" || (e.key === " " && !field)) {
      if (on !== null) onChoose(on);
    } else return;
    e.preventDefault();
  };

  const listId = `${id}-list`;
  const phone = layout === "phone";
  const values = shown.filter((c) => !c.action);
  const actions = shown.filter((c) => c.action);
  const option = (c: Choice, first: boolean) => {
    const selected = !c.action && c.key === current;
    const asideId = `${optionId(c.key)}-aside`;
    return (
      // The listbox takes the keys; an option is only clicked.
      // eslint-disable-next-line jsx-a11y/click-events-have-key-events
      <div
        key={c.key}
        id={optionId(c.key)}
        role="option"
        aria-selected={selected}
        aria-disabled={c.disabled ? true : undefined}
        aria-label={c.shown !== undefined ? c.label : undefined}
        aria-describedby={c.aside ? asideId : undefined}
        data-highlighted={c.key === on ? "" : undefined}
        data-disabled={c.disabled ? "" : undefined}
        // Focus stays where the keys are (the list, or the filter field):
        // an option is reached by aria-activedescendant, never focused.
        tabIndex={-1}
        onMouseDown={(e) => e.preventDefault()}
        onPointerMove={() => {
          if (!c.disabled) setActive(c.key);
        }}
        onClick={() => {
          if (!c.disabled) onChoose(c.key);
        }}
        className={cn(
          menuItem(layout),
          c.disabled ? "cursor-not-allowed" : "cursor-pointer",
          first && c.action && values.length > 0 && "mt-1",
        )}
      >
        <span className={menuMark}>{selected && <Check aria-hidden="true" size={14} />}</span>
        <span dir="auto" className="min-w-0 flex-1 [overflow-wrap:anywhere]">
          {c.shown ?? c.label}
        </span>
        {c.aside && (
          <span id={asideId} aria-hidden="true" className="shrink-0 pl-3 text-meta text-muted">
            {c.aside}
          </span>
        )}
      </div>
    );
  };

  const list = (
    <div
      id={listId}
      ref={filter ? undefined : (el: HTMLDivElement | null) => void (keys.current = el)}
      role="listbox"
      aria-label={label}
      aria-describedby={filter ? undefined : describedBy}
      aria-invalid={invalid ? true : undefined}
      tabIndex={filter ? -1 : 0}
      aria-activedescendant={!filter && on !== null ? optionId(on) : undefined}
      onKeyDown={filter ? undefined : onKeyDown}
      className="flex flex-col rounded-md"
    >
      {values.map((c) => option(c, false))}
      {actions.length > 0 && (
        <div role="presentation" className={cn(values.length > 0 && "border-t border-line pt-1")}>
          {actions.map((c, i) => option(c, i === 0))}
        </div>
      )}
    </div>
  );
  if (!filter) return list;
  return (
    <>
      <div className={cn(phone ? "px-2 pb-1" : "p-1 pb-0")}>
        <input
          ref={(el: HTMLInputElement | null) => void (keys.current = el)}
          type="text"
          role="combobox"
          aria-label={filter.label}
          placeholder={filter.label}
          aria-expanded="true"
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={on !== null ? optionId(on) : undefined}
          autoComplete="off"
          spellCheck={false}
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          onKeyDown={onKeyDown}
          className={cn(controlClass, "w-full", phone && "min-h-11")}
        />
      </div>
      {values.length === 0 && typed.trim() !== "" && (
        <p role="status" className="px-3 py-1.5 text-muted">
          {filter.none}
        </p>
      )}
      {list}
    </>
  );
}
