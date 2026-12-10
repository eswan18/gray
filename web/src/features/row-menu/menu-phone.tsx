import * as Dialog from "@radix-ui/react-dialog";
import { ChevronDown, X } from "lucide-react";
import { useId, useRef, useState, type ReactNode, type Ref } from "react";

import { useProjects } from "@/api/hooks";
import { SheetContent } from "@/features/phone/sheet";
import type { RowActions } from "@/features/row-menu/session";
import { Choices } from "@/features/task/fields/labels-field";
import { PRIORITIES } from "@/features/task/fields/priority-field";
import { messageOf } from "@/features/task/notices";
import { canClearDueDate, quickDates } from "@/features/task/pickers/due-dates";
import { dueText } from "@/lib/dates";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { scrim } from "@/ui/surface";

/** One of the sheet's actions: a whole line, 44 px tall at least. */
const lineClass = cn(
  "flex min-h-11 w-full items-center gap-3 px-4 py-2 text-left",
  "hover:bg-chip active:bg-chip disabled:text-muted",
);

function Line({
  children,
  onClick,
  value,
  valueId,
  className,
  ref,
  expanded,
  controls,
}: {
  children: ReactNode;
  onClick(): void;
  value?: string;
  valueId?: string;
  className?: string;
  ref?: Ref<HTMLButtonElement>;
  expanded?: boolean;
  controls?: string;
}) {
  return (
    <button
      ref={ref}
      type="button"
      onClick={onClick}
      aria-describedby={value !== undefined ? valueId : undefined}
      aria-expanded={expanded}
      aria-controls={controls}
      className={cn(lineClass, className)}
    >
      <span className="shrink-0">{children}</span>
      {value !== undefined ? (
        <span
          id={valueId}
          aria-hidden="true"
          dir="auto"
          className="ml-auto min-w-0 truncate text-meta text-muted"
        >
          {value}
        </span>
      ) : null}
      {expanded !== undefined ? (
        <ChevronDown
          aria-hidden="true"
          size={16}
          className={cn(
            "shrink-0 text-muted motion-safe:transition-transform",
            value === undefined && "ml-auto",
            expanded && "rotate-180",
          )}
        />
      ) : null}
    </button>
  );
}

/** A choice of a group (Priority's, Project's): pressed when it is the task's. */
function Choice({
  pressed,
  onClick,
  disabled,
  children,
  className,
}: {
  pressed: boolean;
  onClick(): void;
  disabled?: boolean;
  children: ReactNode;
  className?: string;
}) {
  return (
    <button
      type="button"
      aria-pressed={pressed}
      disabled={disabled}
      onClick={onClick}
      className={cn(
        "inline-flex min-h-11 min-w-11 items-center justify-center rounded-full border px-3.5",
        "disabled:cursor-not-allowed disabled:opacity-60",
        pressed ? "border-inverse bg-inverse text-on-inverse" : "border-control bg-raised text-fg",
        className,
      )}
    >
      {children}
    </button>
  );
}

export type PhoneSheetProps = {
  open: boolean;
  onClose(): void;
  actions: RowActions;
  onCloseAutoFocus(e: Event): void;
};

/**
 * A row's menu on a phone: a sheet over
 * the page, as the add button's is, a modal dialog named "Actions for
 * “<title>”", rising from the bottom (not with reduced motion), in every
 * phone sheet's box (SheetContent), every target at least 44 px. Opened by a
 * finger held on the row. Its lines, in the desktop menu's order: Open,
 * Complete, Reopen, Skip this one, Due (quick dates and More…); then Priority (its four choices
 * in a row), Project and Labels (each a section that opens in place, read
 * only then: the projects as choices, the labels as the panel's own
 * picker, "New label…" with it), and Delete…. Focus starts on its first
 * line; Close, Escape, a tap above it close it, and focus goes back to
 * the row.
 */
export function PhoneSheet({ open, onClose, actions, onCloseAutoFocus }: PhoneSheetProps) {
  const first = useRef<HTMLButtonElement>(null);
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay
          className={cn(
            scrim,
            "motion-safe:transition-opacity motion-safe:duration-200 motion-safe:starting:opacity-0",
          )}
        />
        <ActionsSheet
          actions={actions}
          first={first}
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            first.current?.focus();
          }}
          onCloseAutoFocus={onCloseAutoFocus}
        />
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/** The sheet itself: the task's title and Close, then a line for each action. */
function ActionsSheet({
  actions,
  first,
  onOpenAutoFocus,
  onCloseAutoFocus,
}: {
  actions: RowActions;
  first: Ref<HTMLButtonElement>;
  onOpenAutoFocus(e: Event): void;
  onCloseAutoFocus(e: Event): void;
}) {
  const { task, done, completing } = actions;
  const ids = {
    due: useId(),
    dates: useId(),
    priority: useId(),
    project: useId(),
    projects: useId(),
    labels: useId(),
    labelList: useId(),
  };
  const [datesOpen, setDatesOpen] = useState(false);
  const [projectsOpen, setProjectsOpen] = useState(false);
  const [labelsOpen, setLabelsOpen] = useState(false);
  return (
    <SheetContent
      aria-label={`Actions for “${task.title}”`}
      aria-labelledby={undefined}
      aria-describedby={undefined}
      onOpenAutoFocus={onOpenAutoFocus}
      onCloseAutoFocus={onCloseAutoFocus}
    >
      <div className="flex shrink-0 items-center gap-2 border-b border-line pr-1 pl-4">
        {/* The dialog is named "Actions for “<title>”"; its heading shows the title. */}
        <Dialog.Title dir="auto" className="min-w-0 flex-1 truncate font-bold">
          {task.title}
        </Dialog.Title>
        <Dialog.Close asChild>
          <Button variant="icon" size="phone" aria-label="Close">
            <X aria-hidden="true" size={20} />
          </Button>
        </Dialog.Close>
      </div>
      <div
        className={cn(
          "min-h-0 flex-1 overflow-y-auto overscroll-contain py-1",
          "pb-[calc(8px+env(safe-area-inset-bottom)+var(--sheet-covered,0px))]",
        )}
      >
        <Line ref={first} onClick={actions.open}>
          Open
        </Line>
        {!done ? <Line onClick={actions.complete}>Complete</Line> : null}
        {!completing && actions.reopenable ? <Line onClick={actions.reopen}>Reopen</Line> : null}
        {!done && actions.skippable ? <Line onClick={actions.skip}>Skip this one</Line> : null}
        {!done ? (
          <>
            <Line
              onClick={() => setDatesOpen((o) => !o)}
              value={dueText(task, actions.today)}
              valueId={ids.due}
              expanded={datesOpen}
              controls={ids.dates}
            >
              Due
            </Line>
            <div id={ids.dates} hidden={!datesOpen} className="px-4 pb-2">
              {datesOpen ? (
                <div role="group" aria-label="Due" className="flex flex-wrap gap-1.5">
                  {quickDates(actions.today).map(({ date, label }) => (
                    <Choice
                      key={date}
                      pressed={date === task.due_date}
                      onClick={() => actions.chooseDate(date)}
                    >
                      {label}
                    </Choice>
                  ))}
                  {canClearDueDate(task) ? (
                    <Button variant="ghost" size="phone" onClick={() => actions.chooseDate(null)}>
                      No date
                    </Button>
                  ) : null}
                  <Button variant="plain" size="phone" onClick={actions.moreDates}>
                    More…
                  </Button>
                </div>
              ) : null}
            </div>
            <div className="flex items-center gap-3 px-4 py-2">
              <span id={ids.priority} className="shrink-0">
                Priority
              </span>
              <div
                role="group"
                aria-labelledby={ids.priority}
                className="ml-auto flex flex-wrap justify-end gap-1.5"
              >
                {[
                  ...PRIORITIES.filter((p) => p.value !== 4),
                  ...PRIORITIES.filter((p) => p.value === 4),
                ].map((p) => (
                  <Choice
                    key={p.value}
                    pressed={task.priority === p.value}
                    onClick={() => actions.priority(p.value)}
                  >
                    {p.label}
                  </Choice>
                ))}
              </div>
            </div>
            <Line
              onClick={() => setProjectsOpen((o) => !o)}
              value={actions.moving !== null ? `Moving to ${actions.moving}…` : task.project_name}
              valueId={ids.project}
              expanded={projectsOpen}
              controls={ids.projects}
            >
              Project
            </Line>
            <div id={ids.projects} hidden={!projectsOpen} className="px-4 pb-2">
              {projectsOpen ? <Projects actions={actions} /> : null}
            </div>
            <Line
              onClick={() => setLabelsOpen((o) => !o)}
              value={task.labels.length === 0 ? "None" : task.labels.join(", ")}
              valueId={ids.labels}
              expanded={labelsOpen}
              controls={ids.labelList}
            >
              Labels
            </Line>
            <div id={ids.labelList} hidden={!labelsOpen} className="flex flex-col gap-2 px-4 pb-2">
              {labelsOpen ? (
                <>
                  {actions.labelsRefused ? (
                    <p role="alert" className="text-small text-warn">
                      {actions.labelsRefused}
                    </p>
                  ) : null}
                  <Choices
                    task={task}
                    layout="phone"
                    onToggle={actions.label}
                    onAdd={actions.addLabel}
                  />
                </>
              ) : null}
            </div>
          </>
        ) : null}
        {!completing ? (
          <div className="mt-1 border-t border-line pt-1">
            <Line onClick={actions.remove} className="text-warn">
              Delete…
            </Line>
          </div>
        ) : null}
      </div>
    </SheetContent>
  );
}

/** Project's section: the caller's projects, the task's pressed; one chosen moves the task. */
function Projects({ actions }: { actions: RowActions }) {
  const { task } = actions;
  const projects = useProjects();
  if (projects.data === undefined) {
    if (!projects.isError) return <p className="py-2 text-muted">Loading projects…</p>;
    return (
      <div className="flex flex-col items-start gap-2 py-1">
        <p className="text-muted">{messageOf(projects.error)}</p>
        <Button variant="plain" size="phone" onClick={() => void projects.refetch()}>
          Try again
        </Button>
      </div>
    );
  }
  const listed = projects.data.some((p) => p.id === task.project_id);
  const all = listed
    ? projects.data
    : [{ id: task.project_id, name: task.project_name }, ...projects.data];
  return (
    <div role="group" aria-label="Project" className="flex flex-wrap gap-1.5">
      {all.map((p) => (
        <Choice
          key={p.id}
          pressed={p.id === task.project_id}
          disabled={actions.moving !== null}
          onClick={() => {
            const to = projects.data.find((x) => x.id === p.id);
            if (to) actions.project(to);
          }}
          className="max-w-full"
        >
          <span dir="auto" className="truncate">
            {p.name}
          </span>
        </Choice>
      ))}
    </div>
  );
}
