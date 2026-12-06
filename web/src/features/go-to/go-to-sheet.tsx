import * as Dialog from "@radix-ui/react-dialog";
import { ChevronDown, Search, X } from "lucide-react";
import {
  useId,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react";
import { Link, useLocation, useNavigate } from "react-router";

import { useFilters, useHome, useProjects } from "@/api/hooks";
import { useSheetDrag } from "@/features/phone/use-sheet-drag";
import { useVisibleArea } from "@/features/phone/viewport";
import {
  countFigure,
  currentScreen,
  linesOf,
  manageLine,
  narrowed,
  railLists,
  readsTheHome,
  screenName,
  type RailItem,
} from "@/features/rail/rail-model";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { fieldFrame, framedField } from "@/ui/field-frame";
import { scrim } from "@/ui/surface";

/** The least room the sheet leaves above itself, so the page behind still shows (the add sheet's). */
const SHEET_TOP_GAP = 24;

/**
 * The phone's way to every screen (phase 2 design 5.6 and 5.7): in the
 * header, after the wordmark and a separator, the screen's name with a
 * chevron, a 44 px button named "Go to: <name>" that opens "Go to", a
 * sheet of every view, project and saved filter. The name is the screen
 * on show's (the list behind an open task, while one is open), cut with
 * an ellipsis when long.
 *
 * The projects and the saved filters are asked for while the sheet is
 * open, or on a project's or a filter's screen, whose name the button
 * shows; the Overview's data, for the counts, while the sheet is open, on
 * a screen that does not read it already.
 */
export function PhoneGoTo() {
  const location = useLocation();
  const current = currentScreen(location);
  const [open, setOpen] = useState(false);
  const projects = useProjects({ enabled: open || current?.kind === "project" });
  const filters = useFilters({ enabled: open || current?.kind === "filter" });
  const home = useHome({ enabled: open && !readsTheHome(current) });
  const name = screenName(current, projects.data, filters.data);
  const lists = railLists({
    projects: projects.data,
    filters: filters.data,
    home: home.data,
    current,
  });
  /** A line was chosen: focus goes to the new screen's heading, not back to the button. */
  const chosen = useRef(false);

  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        if (next) chosen.current = false;
        setOpen(next);
      }}
    >
      <Dialog.Trigger
        aria-label={name === null ? "Go to" : `Go to: ${name}`}
        className={cn(
          "inline-flex min-h-11 min-w-0 items-center gap-1 rounded-md px-1 font-medium",
          "mouse-hover:bg-chip",
        )}
      >
        <span dir="auto" className="min-w-0 truncate">
          {name ?? "Go to"}
        </span>
        <ChevronDown aria-hidden="true" size={16} className="shrink-0 text-muted" />
      </Dialog.Trigger>
      <Dialog.Portal>
        <GoToSheet
          lists={lists}
          manage={manageLine(current)}
          onClose={() => setOpen(false)}
          onChosen={() => {
            chosen.current = true;
            setOpen(false);
          }}
          keepFocus={() => chosen.current}
        />
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/**
 * "Go to" (phase 2 design 5.7): a modal dialog in the add sheet's style,
 * rising from the bottom over the scrim (not under reduced motion), its
 * foot on the visual viewport's, so that the on-screen keyboard never
 * covers its field. Its header (the grab handle, the title and Close) is
 * where a finger drags it down to close it, as the task's sheet closes
 * (use-sheet-drag.ts). Then the field "Find a view, project or filter",
 * which narrows the lines by name as typed entry folds names, Enter going
 * to the first; then the views, the projects and the saved filters, as
 * the rail lists them, each a 44 px line with its count, the current
 * screen's on the chip ground with aria-current="page"; and at its foot,
 * whatever is typed, Manage.
 *
 * Focus goes to its title as it opens (not to the field, whose focus
 * would bring up the on-screen keyboard over the list), stays in it, and
 * goes back to the header's button as it closes, unless a line was chosen:
 * then to the new screen's heading. The current screen's line only closes
 * it. Escape, Close, a tap on the scrim and the drag close it. It is not
 * an address: the system's Back is the browser's history.
 */
function GoToSheet({
  lists,
  manage,
  onClose,
  onChosen,
  keepFocus,
}: {
  lists: ReturnType<typeof railLists>;
  /** Manage's line, at the foot whatever is typed. */
  manage: RailItem;
  onClose(): void;
  onChosen(): void;
  keepFocus(): boolean;
}) {
  const navigate = useNavigate();
  const titleRef = useRef<HTMLHeadingElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const [typed, setTyped] = useState("");
  const shown = narrowed(lists, typed);
  const first = linesOf(shown)[0];
  const visible = useVisibleArea();
  const drag = useSheetDrag(onClose);

  const choose = (line: RailItem, e?: MouseEvent) => {
    if (line.current) {
      e?.preventDefault();
      onClose();
      return;
    }
    onChosen();
    if (!e) void navigate(line.to);
  };

  const onFieldKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key !== "Enter" || e.nativeEvent.isComposing || !first) return;
    e.preventDefault();
    choose(first);
  };

  const dragging = drag.offset > 0 && !drag.settling && !drag.leaving;
  const moved = drag.leaving ? "0 100%" : drag.offset > 0 ? `0 ${drag.offset}px` : undefined;
  const style: CSSProperties = {
    ...(visible
      ? {
          bottom: visible.bottom,
          maxHeight: Math.max(0, visible.height - SHEET_TOP_GAP),
        }
      : {}),
    ...(moved ? { translate: moved } : {}),
  };

  return (
    <>
      <Dialog.Overlay
        style={
          drag.leaving
            ? { opacity: 0 }
            : drag.offset > 0
              ? { opacity: 1 - drag.progress }
              : undefined
        }
        className={cn(
          scrim,
          "motion-safe:transition-opacity motion-safe:duration-200 motion-safe:starting:opacity-0",
          dragging && "transition-none",
        )}
      />
      <Dialog.Content
        ref={contentRef}
        // A phone's sheet: the toasts lie under its header (ui/toast.tsx).
        data-phone-sheet=""
        aria-describedby={undefined}
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          titleRef.current?.focus();
        }}
        onCloseAutoFocus={(e) => {
          if (keepFocus()) e.preventDefault();
        }}
        style={style}
        className={cn(
          "fixed inset-x-0 bottom-0 z-50 flex max-h-[calc(100dvh-24px)] flex-col outline-none",
          "rounded-t-lg border-t border-line bg-raised text-fg",
          "shadow-[0_-4px_14px_rgba(0,0,0,0.12)]",
          "motion-safe:transition-transform motion-safe:duration-200 motion-safe:ease-out",
          "motion-safe:starting:translate-y-full",
          dragging && "transition-none",
        )}
      >
        <div {...drag.bind} data-sheet-header="" className="shrink-0 touch-none px-4 select-none">
          <div aria-hidden="true" className="mx-auto mt-2 mb-1 h-1 w-10 rounded-full bg-control" />
          <div className="flex min-h-11 items-center justify-between gap-2">
            <Dialog.Title ref={titleRef} tabIndex={-1} className="font-semibold outline-none">
              Go to
            </Dialog.Title>
            <Dialog.Close asChild>
              <Button variant="icon" size="phone" aria-label="Close" className="-mr-3">
                <X aria-hidden="true" size={20} />
              </Button>
            </Dialog.Close>
          </div>
        </div>
        <div className="shrink-0 px-4 pt-1 pb-3">
          {/* The label is the field's frame, which draws its focus (ui/field-frame.ts). */}
          <label
            className={cn(
              fieldFrame,
              "flex min-h-11 w-full items-center gap-2 rounded-md border-control bg-raised px-2.5 text-muted",
            )}
          >
            <Search aria-hidden="true" size={16} className="shrink-0" />
            <input
              aria-label="Find a view, project or filter"
              placeholder="A view, project or filter"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              onKeyDown={onFieldKey}
              enterKeyHint="go"
              autoComplete="off"
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
              data-framed-field=""
              className={cn(framedField, "min-h-11 min-w-0 flex-1 text-fg placeholder:text-muted")}
            />
          </label>
        </div>
        <div
          className={cn(
            "min-h-0 flex-1 overflow-y-auto overscroll-contain border-t border-line pt-1",
            visible && visible.bottom > 0 ? "pb-2" : "pb-[calc(8px+env(safe-area-inset-bottom))]",
          )}
        >
          {linesOf(shown).length === 0 ? (
            <p className="px-4 py-3 text-muted">
              Nothing matches “<bdi>{typed}</bdi>”.
            </p>
          ) : (
            <>
              <Lines lines={shown.views} onChoose={choose} />
              <Group name="Projects" listName="Projects" lines={shown.projects} onChoose={choose} />
              <Group
                name="Filters"
                listName="Saved filters"
                lines={shown.filters}
                onChoose={choose}
              />
            </>
          )}
          <div className="mt-1 border-t border-line pt-1">
            <LineLink line={manage} onChoose={choose} />
          </div>
        </div>
      </Dialog.Content>
    </>
  );
}

/** A group of the sheet: its name in small caps, hidden from assistive technology (the list has its own), then its lines. */
function Group({
  name,
  listName,
  lines,
  onChoose,
}: {
  name: string;
  listName: string;
  lines: RailItem[] | undefined;
  onChoose(line: RailItem, e?: MouseEvent): void;
}) {
  if (!lines || lines.length === 0) return null;
  return (
    <>
      <div
        aria-hidden="true"
        className="px-4 pt-4 pb-1 text-small font-semibold tracking-[0.08em] text-muted uppercase"
      >
        {name}
      </div>
      <Lines lines={lines} label={listName} onChoose={onChoose} />
    </>
  );
}

function Lines({
  lines,
  label,
  onChoose,
}: {
  lines: RailItem[];
  label?: string;
  onChoose(line: RailItem, e?: MouseEvent): void;
}) {
  if (lines.length === 0) return null;
  return (
    <ul aria-label={label}>
      {lines.map((line) => (
        <Line key={line.key} line={line} onChoose={onChoose} />
      ))}
    </ul>
  );
}

/** One line of a list. */
function Line(props: {
  line: RailItem;
  onChoose(line: RailItem, e?: MouseEvent): void;
}): ReactNode {
  return (
    <li>
      <LineLink {...props} />
    </li>
  );
}

/** A line's link: 44 px, named by the whole name, described by its count in words, its count at the right. */
function LineLink({
  line,
  onChoose,
}: {
  line: RailItem;
  onChoose(line: RailItem, e?: MouseEvent): void;
}): ReactNode {
  const descriptionId = useId();
  return (
    <Link
      to={line.to}
      onClick={(e) => onChoose(line, e)}
      aria-current={line.current ? "page" : undefined}
      aria-describedby={line.description === null ? undefined : descriptionId}
      className={cn(
        "flex min-h-11 items-center gap-3 px-4",
        line.current ? "bg-chip font-medium" : "mouse-hover:bg-chip",
      )}
    >
      <span dir="auto" className="min-w-0 flex-1 truncate">
        {line.name}
      </span>
      {line.count !== null ? (
        <span
          aria-hidden="true"
          className={cn(
            "shrink-0 tabular-nums",
            line.warn ? "font-semibold text-warn" : "text-muted",
          )}
        >
          {countFigure(line.count)}
        </span>
      ) : null}
      {line.description === null ? null : (
        <span id={descriptionId} hidden>
          {line.description}
        </span>
      )}
    </Link>
  );
}
