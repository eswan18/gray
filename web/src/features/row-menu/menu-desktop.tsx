import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Check, ChevronRight } from "lucide-react";
import { useEffect, useId, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { useLabels, useProjects } from "@/api/hooks";
import type { Opener } from "@/features/row-menu/store";
import type { Box, RowActions } from "@/features/row-menu/session";
import { PRIORITIES, priorityText } from "@/features/task/fields/priority-field";
import { AT_MOST, MAX_LABELS, NO_LABELS, offered } from "@/features/task/fields/labels-field";
import { messageOf } from "@/features/task/notices";
import { canClearDueDate, quickDates } from "@/features/task/pickers/due-dates";
import { dueText } from "@/lib/dates";
import { cn } from "@/ui/cn";
import { menuItem, menuMark } from "@/ui/menu-item";
import { popover } from "@/ui/surface";

/** The menu's and its submenus' box: the account menu's, a popover (ui/surface.ts). */
const menuClass = cn(
  popover,
  "z-50 min-w-[200px] max-w-[min(320px,calc(100vw-16px))] p-1",
  "max-h-[var(--radix-dropdown-menu-content-available-height)] overflow-y-auto",
);

/** An item, as every menu's and picker's is (ui/menu-item.ts). */
const itemClass = menuItem();

/** A value beside an item's name (Priority's P2): shown, and said as the item's description. */
function Value({ id, children }: { id: string; children: string }) {
  return (
    <span
      id={id}
      aria-hidden="true"
      dir="auto"
      className="ml-auto max-w-[140px] truncate pl-4 text-meta text-muted"
    >
      {children}
    </span>
  );
}

/** A radio or checkbox item's mark, in a column of its own. */
function Mark() {
  return (
    <span className={menuMark}>
      <DropdownMenu.ItemIndicator>
        <Check aria-hidden="true" size={14} />
      </DropdownMenu.ItemIndicator>
    </span>
  );
}

/**
 * The trigger's props a hidden anchor must not carry: it is a place on
 * the page, never a control (the row's ⋮ is the button that says the
 * menu is open).
 */
const NOT_A_BUTTON = {
  "aria-haspopup": undefined,
  "aria-expanded": undefined,
  "aria-controls": undefined,
  "data-state": undefined,
  "data-disabled": undefined,
  disabled: undefined,
  id: undefined,
  type: undefined,
} as unknown as ComponentProps<"span">;

/**
 * Where the menu hangs from: an empty box at box, placed on the document
 * (not the viewport), so that it scrolls with the page, and the menu with
 * it, as the row does. Radix's trigger, which the menu is placed by, but
 * nothing a person can reach.
 */
function Anchor({ box }: { box: Box }) {
  return createPortal(
    <DropdownMenu.Trigger asChild>
      <span
        aria-hidden="true"
        data-row-menu-anchor=""
        {...NOT_A_BUTTON}
        style={{
          position: "absolute",
          left: box.left + window.scrollX,
          top: box.top + window.scrollY,
          width: box.width,
          height: box.height,
          pointerEvents: "none",
        }}
      />
    </DropdownMenu.Trigger>,
    document.body,
  );
}

export type DesktopMenuProps = {
  open: boolean;
  onClose(): void;
  actions: RowActions;
  anchor: Box;
  opener: Opener;
  /** The row's ⋮: a press on it toggles the menu, so it is not "outside". */
  more: HTMLElement | null;
  onCloseAutoFocus(e: Event): void;
  /** The menu was left by a click or focus elsewhere. */
  onOutside(): void;
};

/**
 * A row's menu on desktop: Radix's dropdown
 * menu, not modal (a click elsewhere closes it and does what it does; a
 * right-click on another row opens that row's), hung from the row's ⋮ or
 * from the pointer of a right-click, flipping and shifting to stay in the
 * window. Inside main, so that it is in the page's landmark (axe's region
 * rule). Arrow keys, Home and End, typing a name's first letters, Enter
 * and Escape are Radix's; a menu opened by a key starts on its first item.
 *
 * Its items, in order: Open; Complete (an open task); Reopen (where the
 * server would take it); Skip this one (an open repeating task with a due
 * date); Due, Priority, Project and Labels, submenus, each with its
 * value beside it; then Delete…, set apart. A task being completed offers
 * Open alone; a completed one, Open, Reopen and Delete…. Projects and
 * labels are read from the cache, and from the server only once their
 * submenu opens. Labels toggle with the menu open.
 */
export function DesktopMenu({
  open,
  onClose,
  actions,
  anchor,
  opener,
  more,
  onCloseAutoFocus,
  onOutside,
}: DesktopMenuProps) {
  const { task, done, completing } = actions;
  const ids = { due: useId(), priority: useId(), project: useId(), labels: useId() };
  const point = opener.kind === "point";
  const byKey = opener.kind === "key" || (opener.kind === "more" && opener.byKey);
  const main = document.getElementById("main");
  const content = useRef<HTMLDivElement>(null);
  // Opened by a key: focus starts on the first item, as Radix's own menus
  // do for a key they saw (the menu mounts after this one's key went
  // down). After Radix has focused the menu itself, as it mounts.
  useEffect(() => {
    if (!open || !byKey) return;
    content.current
      ?.querySelector<HTMLElement>("[role^='menuitem']:not([data-disabled])")
      ?.focus({ preventScroll: true });
  }, [open, byKey]);
  return (
    <DropdownMenu.Root
      open={open}
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
      modal={false}
    >
      <Anchor box={anchor} />
      <DropdownMenu.Portal container={main}>
        <DropdownMenu.Content
          aria-label={`Actions for “${task.title}”`}
          aria-labelledby={undefined}
          side="bottom"
          align={point ? "start" : "end"}
          sideOffset={point ? 2 : 4}
          collisionPadding={8}
          ref={content}
          onCloseAutoFocus={onCloseAutoFocus}
          onPointerDownOutside={(e) => {
            // The ⋮ that opened it toggles it itself, as it goes down.
            if (more && e.target instanceof Node && more.contains(e.target)) e.preventDefault();
            else onOutside();
          }}
          onFocusOutside={onOutside}
          // Inside the menu, the browser's own menu is in the way; with
          // Shift it is still the browser's.
          onContextMenu={(e) => {
            if (!e.shiftKey) e.preventDefault();
          }}
          className={menuClass}
        >
          <DropdownMenu.Item className={itemClass} onSelect={actions.open}>
            Open
          </DropdownMenu.Item>
          {!done ? (
            <DropdownMenu.Item className={itemClass} onSelect={actions.complete}>
              Complete
            </DropdownMenu.Item>
          ) : null}
          {!completing && actions.reopenable ? (
            <DropdownMenu.Item className={itemClass} onSelect={actions.reopen}>
              Reopen
            </DropdownMenu.Item>
          ) : null}
          {!done && actions.skippable ? (
            <DropdownMenu.Item className={itemClass} onSelect={actions.skip}>
              Skip this one
            </DropdownMenu.Item>
          ) : null}
          {!done ? (
            <>
              <DueSub actions={actions} valueId={ids.due} container={main} />
              <DropdownMenu.Separator className="my-1 h-px bg-line" />
              <PrioritySub actions={actions} valueId={ids.priority} container={main} />
              <ProjectSub actions={actions} valueId={ids.project} container={main} />
              <LabelsSub actions={actions} valueId={ids.labels} container={main} />
            </>
          ) : null}
          {!completing ? (
            <>
              <DropdownMenu.Separator className="my-1 h-px bg-line" />
              <DropdownMenu.Item className={cn(itemClass, "text-warn")} onSelect={actions.remove}>
                Delete…
              </DropdownMenu.Item>
            </>
          ) : null}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

type SubProps = { actions: RowActions; valueId: string; container: HTMLElement | null };

/** A submenu's trigger: its name, its value beside it (said as its description), and ▸. */
function SubTrigger({ name, value, valueId }: { name: string; value: string; valueId: string }) {
  return (
    <DropdownMenu.SubTrigger className={itemClass} aria-describedby={valueId} textValue={name}>
      {name}
      <Value id={valueId}>{value}</Value>
      <ChevronRight aria-hidden="true" size={14} className="shrink-0 text-muted" />
    </DropdownMenu.SubTrigger>
  );
}

function SubContent({
  container,
  children,
}: {
  container: HTMLElement | null;
  children: ReactNode;
}) {
  return (
    <DropdownMenu.Portal container={container}>
      <DropdownMenu.SubContent
        sideOffset={4}
        alignOffset={-5}
        collisionPadding={8}
        className={menuClass}
      >
        {children}
      </DropdownMenu.SubContent>
    </DropdownMenu.Portal>
  );
}

function DueSub({ actions, valueId, container }: SubProps) {
  const { task, today } = actions;
  return (
    <DropdownMenu.Sub>
      <SubTrigger name="Due" value={dueText(task, today)} valueId={valueId} />
      <SubContent container={container}>
        <DropdownMenu.RadioGroup
          aria-label="Due"
          value={task.due_date ?? ""}
          onValueChange={actions.chooseDate}
        >
          {quickDates(today).map(({ date, label }) => (
            <DropdownMenu.RadioItem key={date} value={date} className={itemClass}>
              <Mark />
              {label}
            </DropdownMenu.RadioItem>
          ))}
        </DropdownMenu.RadioGroup>
        {canClearDueDate(task) ? (
          <DropdownMenu.Item className={itemClass} onSelect={() => actions.chooseDate(null)}>
            <span aria-hidden="true" className={menuMark} />
            No date
          </DropdownMenu.Item>
        ) : null}
        <DropdownMenu.Separator className="my-1 h-px bg-line" />
        <DropdownMenu.Item className={itemClass} onSelect={actions.moreDates}>
          <span aria-hidden="true" className={menuMark} />
          More…
        </DropdownMenu.Item>
      </SubContent>
    </DropdownMenu.Sub>
  );
}

/** Priority ▸: P1, P2, P3 and None, as the panel names them, the task's checked. */
function PrioritySub({ actions, valueId, container }: SubProps) {
  const { task } = actions;
  return (
    <DropdownMenu.Sub>
      <SubTrigger name="Priority" value={priorityText(task.priority)} valueId={valueId} />
      <SubContent container={container}>
        <DropdownMenu.RadioGroup
          aria-label="Priority"
          value={String(task.priority)}
          onValueChange={(v) => actions.priority(Number(v))}
        >
          {[
            ...PRIORITIES.filter((p) => p.value !== 4),
            ...PRIORITIES.filter((p) => p.value === 4),
          ].map((p) => (
            <DropdownMenu.RadioItem key={p.value} value={String(p.value)} className={itemClass}>
              <Mark />
              {p.label}
            </DropdownMenu.RadioItem>
          ))}
        </DropdownMenu.RadioGroup>
      </SubContent>
    </DropdownMenu.Sub>
  );
}

/**
 * Project ▸: the caller's projects, the task's checked; choosing another
 * moves the task (asked first for a task with labels, useMoveTask). Read
 * once it opens; a new project is made from the panel's Project.
 */
function ProjectSub({ actions, valueId, container }: SubProps) {
  const { task } = actions;
  const [open, setOpen] = useState(false);
  const projects = useProjects({ enabled: open });
  const listed = projects.data?.some((p) => p.id === task.project_id) ?? false;
  const value = actions.moving !== null ? `Moving to ${actions.moving}…` : task.project_name;
  return (
    <DropdownMenu.Sub open={open} onOpenChange={setOpen}>
      <SubTrigger name="Project" value={value} valueId={valueId} />
      <SubContent container={container}>
        {projects.data ? (
          <DropdownMenu.RadioGroup
            aria-label="Project"
            value={task.project_id}
            onValueChange={(id) => {
              const to = projects.data.find((p) => p.id === id);
              if (to) actions.project(to);
            }}
          >
            {!listed ? (
              <DropdownMenu.RadioItem value={task.project_id} className={itemClass}>
                <Mark />
                <span dir="auto" className="truncate">
                  {task.project_name}
                </span>
              </DropdownMenu.RadioItem>
            ) : null}
            {projects.data.map((p) => (
              <DropdownMenu.RadioItem
                key={p.id}
                value={p.id}
                disabled={actions.moving !== null}
                textValue={p.name}
                className={itemClass}
              >
                <Mark />
                <span dir="auto" className="truncate">
                  {p.name}
                </span>
              </DropdownMenu.RadioItem>
            ))}
          </DropdownMenu.RadioGroup>
        ) : (
          <Loading
            what="projects"
            failed={projects.isError ? messageOf(projects.error) : null}
            retry={() => void projects.refetch()}
          />
        )}
      </SubContent>
    </DropdownMenu.Sub>
  );
}

/**
 * Labels ▸: the project's labels, the task's checked; each toggles the
 * label at once, the menu staying open (useLabelsChange, as the panel's).
 * At 50 chosen the others are disabled, saying why. Read once it opens; a
 * new label is made from the panel's Labels.
 */
function LabelsSub({ actions, valueId, container }: SubProps) {
  const { task } = actions;
  const [open, setOpen] = useState(false);
  const labels = useLabels(task.project_id, { enabled: open });
  const chosen = new Set(task.label_ids);
  const full = chosen.size >= MAX_LABELS;
  const value = task.labels.length === 0 ? "None" : task.labels.join(", ");
  return (
    <DropdownMenu.Sub open={open} onOpenChange={setOpen}>
      <SubTrigger name="Labels" value={value} valueId={valueId} />
      <SubContent container={container}>
        {labels.data ? (
          <LabelItems
            actions={actions}
            choices={offered(task, labels.data)}
            chosen={chosen}
            full={full}
          />
        ) : (
          <Loading
            what="labels"
            failed={labels.isError ? messageOf(labels.error) : null}
            retry={() => void labels.refetch()}
          />
        )}
      </SubContent>
    </DropdownMenu.Sub>
  );
}

function LabelItems({
  actions,
  choices,
  chosen,
  full,
}: {
  actions: RowActions;
  choices: { id: string; name: string }[];
  chosen: ReadonlySet<string>;
  full: boolean;
}) {
  if (choices.length === 0) {
    // An item, disabled, so that the submenu is a menu of something (axe's
    // aria-required-children), and the words are read as it opens.
    return (
      <DropdownMenu.Item disabled className={itemClass}>
        {NO_LABELS}
      </DropdownMenu.Item>
    );
  }
  return (
    <>
      {full ? (
        <DropdownMenu.Label className="px-3 py-1.5 text-small text-muted">
          {AT_MOST}
        </DropdownMenu.Label>
      ) : null}
      <DropdownMenu.Group aria-label="Labels">
        {choices.map((l) => {
          const on = chosen.has(l.id);
          return (
            <DropdownMenu.CheckboxItem
              key={l.id}
              checked={on}
              disabled={full && !on}
              textValue={l.name}
              onCheckedChange={(checked) => actions.label(l, checked === true)}
              // Toggling keeps the menu open.
              onSelect={(e) => e.preventDefault()}
              className={itemClass}
            >
              <Mark />
              <span dir="auto" className="truncate">
                {l.name}
              </span>
            </DropdownMenu.CheckboxItem>
          );
        })}
      </DropdownMenu.Group>
    </>
  );
}

/** A submenu's list on its way, or not read: why, and Try again, which keeps the menu open. */
function Loading({ what, failed, retry }: { what: string; failed: string | null; retry(): void }) {
  if (failed === null) {
    return (
      <DropdownMenu.Item disabled className={itemClass}>
        Loading {what}…
      </DropdownMenu.Item>
    );
  }
  return (
    <>
      <DropdownMenu.Label className="px-3 py-1.5 text-small text-muted">
        {failed}
      </DropdownMenu.Label>
      <DropdownMenu.Item
        className={itemClass}
        onSelect={(e) => {
          e.preventDefault();
          retry();
        }}
      >
        Try again
      </DropdownMenu.Item>
    </>
  );
}
