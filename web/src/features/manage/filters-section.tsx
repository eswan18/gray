import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";

import { useFilters } from "@/api/hooks";
import { useRefetchGate } from "@/api/refetch-gate";
import type { SavedFilter } from "@/api/types.gen";
import { EDIT_FILTER_STATE } from "@/features/manage/edit-entry";
import { FilterEditor } from "@/features/manage/filter-editor";
import {
  counted,
  ManageSection,
  nameLinkClass,
  neighbours,
  NewButton,
  rowClass,
  Status,
  Unread,
  useFocusLater,
  type SectionProps,
} from "@/features/manage/manage-parts";
import { filterQuestion } from "@/features/manage/questions";
import { deleteFilter } from "@/features/manage/writes";
import { ConfirmDialog } from "@/features/task/confirm-dialog";
import { messageOf } from "@/lib/report";
import { ActionsMenu, MoreButton } from "@/ui/actions-menu";
import { cn } from "@/ui/cn";

const NEW = "new";
const more = (id: string) => `more:${id}`;

/** A filter's ⋮'s and its menu's name. */
export function filterActionsName(name: string): string {
  return `Actions for the filter “${name}”`;
}

export const NO_FILTERS =
  "No saved filters yet. Save one from a search's WHERE clause, or make one here.";

/**
 * Manage's Saved filters (phase 2 design 6.8): a row for each, by name as
 * the server lists them (code point order), its name a link to its screen,
 * its clause in the rules' monospace on one line, cut with an ellipsis,
 * and its ⋮ with Edit… (to the filter's screen, its editor open) and
 * Delete filter…; then "New filter", which opens the filter's editor in
 * its place. A clause's draft kept from before a reload opens the editor
 * again (the screen decides, restored), without taking focus.
 */
export function FiltersSection({
  layout,
  open,
  onOpen,
  restored,
}: SectionProps & {
  /** The editor was opened as the screen opened, on a draft kept from before. */
  restored: boolean;
}) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const navigate = useNavigate();
  const filters = useFilters();
  const focus = useFocusLater();
  const [status, setStatus] = useState<ReactNode>(null);
  const [asking, setAsking] = useState<SavedFilter | null>(null);
  const [deleting, setDeleting] = useState<ReadonlySet<string>>(new Set());
  const [focusEditor, setFocusEditor] = useState(!restored);
  const returnFocus = useRef<HTMLElement | null>(null);
  const phone = layout === "phone";

  const list = filters.data;
  const ids = list?.map((f) => f.id) ?? [];

  async function remove(f: SavedFilter) {
    if (deleting.has(f.id)) return;
    const after = neighbours(ids, f.id, more, NEW);
    setDeleting((d) => new Set(d).add(f.id));
    const r = await deleteFilter({ qc, gate }, f);
    setDeleting((d) => {
      const next = new Set(d);
      next.delete(f.id);
      return next;
    });
    if (!r.ok) return;
    setStatus(
      <>
        Deleted the filter “<bdi>{f.name}</bdi>”.
      </>,
    );
    focus.later(after, more(f.id));
  }

  const closeEditor = () => {
    onOpen(null);
    focus.later([NEW]);
  };

  const question = asking ? filterQuestion(asking.name) : null;

  let body;
  if (list === undefined) {
    body = filters.isError ? (
      <Unread
        message={messageOf(filters.error)}
        layout={layout}
        onRetry={() => void filters.refetch()}
      />
    ) : (
      <p className="border-t border-line py-2 text-muted">Loading saved filters…</p>
    );
  } else if (list.length === 0) {
    body = <p className="border-t border-line py-2 text-muted">{NO_FILTERS}</p>;
  } else {
    body = (
      <ul>
        {list.map((f) => {
          const name = filterActionsName(f.name);
          return (
            <li key={f.id} className={rowClass(layout)} aria-busy={deleting.has(f.id) || undefined}>
              <div
                className={cn(
                  "flex min-w-0 flex-1",
                  phone ? "flex-col items-start pb-1" : "items-center gap-4",
                )}
              >
                <Link
                  to={`/filters/${encodeURIComponent(f.id)}`}
                  dir="auto"
                  className={cn(nameLinkClass(layout), !phone && "w-[200px] shrink-0")}
                >
                  <span className="truncate">{f.name}</span>
                </Link>
                <code
                  className={cn(
                    "block max-w-full min-w-0 truncate font-mono text-muted",
                    phone ? "text-[11px]" : "text-sql",
                  )}
                >
                  {f.where}
                </code>
              </div>
              {deleting.has(f.id) ? (
                <span className="shrink-0 text-small text-muted">Deleting…</span>
              ) : null}
              <ActionsMenu
                name={name}
                title={f.name}
                layout={layout}
                actions={[
                  {
                    label: "Edit…",
                    onSelect: () =>
                      void navigate(`/filters/${encodeURIComponent(f.id)}`, {
                        state: EDIT_FILTER_STATE,
                      }),
                  },
                  {
                    label: "Delete filter…",
                    danger: true,
                    onSelect: () => {
                      returnFocus.current = focus.element(more(f.id));
                      setStatus(null);
                      setAsking(f);
                    },
                  },
                ]}
              >
                <MoreButton ref={focus.register(more(f.id))} name={name} layout={layout} />
              </ActionsMenu>
            </li>
          );
        })}
      </ul>
    );
  }

  return (
    <ManageSection
      title="Saved filters"
      count={
        list
          ? { n: list.length, words: counted(list.length, "saved filter", "saved filters") }
          : undefined
      }
    >
      {body}
      <div className="flex flex-col gap-1 border-t border-line pt-2">
        {open === "new-filter" ? (
          <div className="py-1">
            <FilterEditor
              layout={layout}
              focusOnOpen={focusEditor}
              onSaved={(f) => {
                setStatus(
                  <>
                    Created the filter “<bdi>{f.name}</bdi>”.
                  </>,
                );
                closeEditor();
              }}
              onCancel={closeEditor}
              onGone={closeEditor}
            />
          </div>
        ) : (
          <NewButton
            ref={focus.register(NEW)}
            layout={layout}
            onClick={() => {
              setStatus(null);
              setFocusEditor(true);
              onOpen("new-filter");
            }}
          >
            New filter
          </NewButton>
        )}
        <Status>{status}</Status>
      </div>
      <ConfirmDialog
        open={asking !== null}
        onOpenChange={(o) => {
          if (!o) setAsking(null);
        }}
        title={question?.title ?? ""}
        description={question?.description ?? ""}
        confirmLabel={question?.confirm ?? ""}
        danger
        onConfirm={() => {
          if (asking) void remove(asking);
        }}
        layout={layout}
        returnFocus={returnFocus}
      />
    </ManageSection>
  );
}
