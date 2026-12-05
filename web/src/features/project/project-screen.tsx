import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";

import { isApiError } from "@/api/errors";
import { useProjects } from "@/api/hooks";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { DateString } from "@/api/types.gen";
import { HeadingCount } from "@/features/home/heading-count";
import { LoadFailure, SectionsLoading, useRefreshFailure } from "@/features/home/list-states";
import { sectionRowIds, Sections, toggled, useSectionSelection } from "@/features/home/sections";
import { ProjectLabels } from "@/features/project/project-labels";
import { useJustAdded } from "@/features/quick-add/just-added";
import { ScreenHeading, useBehindTask } from "@/features/shell/screen-heading";
import { ScreenNotFound } from "@/features/views/screen-not-found";
import { useLayout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { QuickAddSlot, type QuickAddScreen } from "@/slots/quick-add";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** "8 open", as the heading shows its count; "8 open tasks", as it is said. */
function openWords(n: number): { shown: string; said: string } {
  return { shown: `${n} open`, said: n === 1 ? "1 open task" : `${n} open tasks` };
}

/**
 * The project's screen's data (GET /api/internal/projects/{id}/home), as
 * api/hooks.ts's useProjectHome, but behind an open task
 * (useBehindTask) what is cached is not read again as the screen mounts.
 */
function useProjectHomeList(projectId: string) {
  const behind = useBehindTask();
  return useQuery({
    queryKey: keys.projectHome(projectId),
    queryFn: ({ signal }) => api.projectHome(projectId, signal),
    enabled: projectId !== "",
    ...(behind ? { refetchOnMount: false } : {}),
  });
}

/**
 * A project's screen (phase 2 design 6.5), at /projects/<id>, shown afresh
 * for each project, top to bottom:
 *
 *   - the heading, the project's name, with its open count beside it ("8
 *     open"), the sum of its sections' counts, which together hold every
 *     open task of the project (design 10.3);
 *   - its labels, and "New label…" (ProjectLabels);
 *   - quick add, adding to the project (design 8);
 *   - the Overview's sections scoped to the project, and Later, as the
 *     server sends them (GET /api/internal/projects/{id}/home): each rule
 *     the Overview's clause unchanged, its popover saying it is the
 *     project's alone, its "Show all" the search narrowed to the project by
 *     its id, its rows showing their labels.
 *
 * There is no rule of the project's own: project names may repeat, so the
 * heading states the scope, in words (design 4). The name comes from the
 * cached projects, which a rename writes at once, else from the screen's
 * own data. An id that names no project the person can see (the server's
 * not found, now or at a later read: deleted here, in another tab, from
 * the CLI) is "Project not found", and the projects are read again.
 */
export function ProjectScreen({ projectId }: { projectId: string }) {
  const layout = useLayout();
  const qc = useQueryClient();
  const projects = useProjects();
  const home = useProjectHomeList(projectId);
  const listKey = useMemo(() => keys.projectHome(projectId), [projectId]);
  const completion = useRowCompletion();
  const [openDays, setOpenDays] = useState<ReadonlySet<DateString>>(() => new Set());
  const justAdded = useJustAdded(listKey).ids;
  // The rows in the order they are read: the strip's, then each section's.
  const ids = useMemo(
    () => (home.data ? [...justAdded, ...sectionRowIds(home.data.sections, openDays)] : []),
    [home.data, openDays, justAdded],
  );
  const selectedId = useSectionSelection(listKey, ids);

  const notFound = isApiError(home.error) && home.error.kind === "not-found";
  useRefreshFailure({
    isError: home.isError && !notFound,
    data: home.data,
    error: home.error,
    errorUpdatedAt: home.errorUpdatedAt,
  });
  // Gone: the lists that name it (the rail's, the pickers') are read again.
  useEffect(() => {
    if (notFound) void qc.invalidateQueries({ queryKey: keys.projects, exact: true });
  }, [notFound, qc]);

  const name =
    projects.data?.find((p) => p.id === projectId)?.name ?? home.data?.project.name ?? null;
  const quickAdd = useMemo<QuickAddScreen>(
    () => ({ kind: "project", projectId, projectName: name }),
    [projectId, name],
  );

  if (notFound) {
    return (
      <ScreenNotFound
        title="Project not found"
        line="This project was deleted, or you're no longer in it."
      />
    );
  }
  if (name === null && !home.isError) {
    // Neither the projects nor the screen's data has come: nothing to name yet.
    return (
      <div aria-busy="true" className="flex flex-col">
        <VisuallyHidden>Loading…</VisuallyHidden>
        <SectionsLoading layout={layout} />
      </div>
    );
  }

  let content;
  if (home.data) {
    const open = home.data.sections.reduce((n, s) => n + s.count, 0);
    content =
      open === 0 ? (
        <p className="text-muted">No open tasks in this project.</p>
      ) : (
        <Sections
          sections={home.data.sections}
          today={home.data.today}
          layout={layout}
          selectedId={selectedId}
          completion={completion}
          openDays={openDays}
          onToggleDay={(date) => setOpenDays((days) => toggled(days, date))}
          busy={home.isFetching}
          scope={{ projectId, projectName: name ?? home.data.project.name }}
        />
      );
  } else if (home.isError) {
    content = (
      <LoadFailure
        error={home.error}
        busy={home.isFetching}
        onRetry={() => void home.refetch()}
        layout={layout}
      />
    );
  } else {
    content = <SectionsLoading layout={layout} />;
  }

  const count = home.data ? openWords(home.data.sections.reduce((n, s) => n + s.count, 0)) : null;
  return (
    <>
      <div className="flex flex-col gap-3">
        {/* A failed first read with no name to show: the heading is the kind of screen. */}
        <ScreenHeading title={name ?? "Project"}>
          {count ? <HeadingCount shown={count.shown} said={count.said} /> : null}
        </ScreenHeading>
        {name !== null ? (
          <ProjectLabels projectId={projectId} projectName={name} layout={layout} />
        ) : null}
      </div>
      <QuickAddSlot layout={layout} selectedId={selectedId} screen={quickAdd} listKey={listKey} />
      {content}
    </>
  );
}
