import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";

import { Results } from "@/features/search/results";
import { useSearchResults } from "@/features/search/use-search";
import { isApiError } from "@/api/errors";
import { useProjectHome, useProjects } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useShownSections, useShownTasks } from "@/features/complete/completions";
import { LoadFailure, SectionsLoading, useRefreshFailure } from "@/features/home/list-states";
import { Sections, useLaidOutSections, useSectionSelection } from "@/features/home/sections";
import { ProjectHeading } from "@/features/project/project-actions";
import { ProjectLabels } from "@/features/project/project-labels";
import { projectCountWords } from "@/features/rail/rail-model";
import { useJustAdded } from "@/features/quick-add/just-added";
import { useBehindTask } from "@/features/shell/screen-heading";
import { ScreenNotFound } from "@/features/views/screen-not-found";
import { useLayout } from "@/lib/use-layout";
import { useRowCompletion } from "@/slots/complete";
import { QuickAddSlot, type QuickAddScreen } from "@/slots/quick-add";

/** "8 open tasks", as the slab shows and says its count, and as the rail says it. */
function openWords(n: number): { shown: string; said: string } {
  return { shown: projectCountWords(n), said: projectCountWords(n) };
}

/**
 * A project's screen, at /projects/<id>, shown afresh
 * for each project, top to bottom:
 *
 *   - its slab: the heading, the project's name, with its open count
 *     under it ("8 open tasks"), the sum of its sections' counts, which
 *     together hold every open task of the project, and its ⋮, to rename
 *     or delete it (ProjectHeading); its labels, and "New label…"
 *     (ProjectLabels); and quick add, adding to the project;
 *   - the Overview's sections scoped to the project, laid out as the
 *     Overview lays them out (useLaidOutSections: Beyond the last group of
 *     Coming up, closed until opened), and Later, as the server sends them
 *     (GET /api/internal/projects/{id}/home): each rule the Overview's
 *     clause unchanged, its popover saying it is the project's alone, its
 *     "Show all" the search narrowed to the project by its id, its rows
 *     showing their labels.
 *
 * There is no rule of the project's own: project names may repeat, so the
 * heading states the scope, in words. The name comes from the
 * cached projects, which a rename writes at once, else from the screen's
 * own data. An id that names no project the person can see (the server's
 * not found, now or at a later read: deleted here, in another tab, from
 * the CLI) is "Project not found", and the projects are read again.
 */
export function ProjectScreen({ projectId }: { projectId: string }) {
  const layout = useLayout();
  const qc = useQueryClient();
  const projects = useProjects();
  // Behind an open task, what is cached is not read again as it mounts.
  const home = useProjectHome(projectId, { behind: useBehindTask() });
  const listKey = useMemo(() => keys.projectHome(projectId), [projectId]);
  const [label, setLabel] = useState<string | null>(null);
  const matches = useSearchResults(
    label === null
      ? null
      : {
          mode: "where",
          where: `completed_at IS NULL AND '${label.replaceAll("'", "''")}' = ANY(labels)`,
        },
    { project: projectId },
  );
  // Without the rows checked off and gone, until the lists are read again.
  const tasks = useShownTasks(
    useMemo(
      () => (matches.isPlaceholderData ? [] : (matches.data?.pages.flat() ?? [])),
      [matches.data, matches.isPlaceholderData],
    ),
  );
  const completion = useRowCompletion();
  const justAdded = useJustAdded(listKey).ids;
  const sections = useShownSections(home.data?.sections);
  const { laidOut, rowIds } = useLaidOutSections(sections);
  // The rows in the order they are read: the strip's, then each section's,
  // Beyond's after Coming up's days.
  const ids = useMemo(
    () => (label !== null ? tasks.map((t) => t.id) : laidOut ? [...justAdded, ...rowIds] : []),
    [laidOut, rowIds, justAdded, label, tasks],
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
    // Neither the projects nor the screen's data has come: nothing to name
    // yet, so the heading is its line's skeleton, in its place.
    return (
      <>
        <ProjectHeading
          pending
          name="Project"
          project={undefined}
          layout={layout}
          count={null}
          openTasks={null}
          aside={
            layout === "desktop" ? (
              <QuickAddSlot
                layout={layout}
                selectedId={selectedId}
                screen={quickAdd}
                listKey={listKey}
                part="field"
              />
            ) : undefined
          }
        />
        <QuickAddSlot
          layout={layout}
          selectedId={selectedId}
          screen={quickAdd}
          listKey={listKey}
          part="strip"
        />
        <SectionsLoading layout={layout} />
      </>
    );
  }

  let content;
  if (home.data && laidOut) {
    const open = (sections ?? home.data.sections).reduce((n, s) => n + s.count, 0);
    if (label !== null && matches.isError) {
      content = (
        <LoadFailure
          error={matches.error}
          busy={matches.isFetching}
          onRetry={() => void matches.refetch()}
          layout={layout}
        />
      );
    } else if (label !== null && (matches.isPending || matches.isPlaceholderData)) {
      content = <SectionsLoading layout={layout} />;
    } else if (label !== null) {
      content = tasks.length ? (
        <Results
          tasks={tasks}
          today={home.data.today}
          layout={layout}
          selectedId={selectedId}
          {...completion}
          complete={!matches.hasNextPage}
          onNearEnd={() => {
            if (matches.hasNextPage && !matches.isFetching) void matches.fetchNextPage();
          }}
          label={`Open tasks labeled ${label}`}
        />
      ) : (
        <p role="status" className="text-muted">
          No open tasks with this label.
        </p>
      );
    } else
      content =
        open === 0 ? (
          <p className="text-muted">No open tasks in this project.</p>
        ) : (
          <Sections
            {...laidOut}
            today={home.data.today}
            layout={layout}
            selectedId={selectedId}
            completion={completion}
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

  const openTasks = sections ? sections.reduce((n, s) => n + s.count, 0) : null;
  const project = projects.data?.find((p) => p.id === projectId) ?? home.data?.project;
  return (
    <>
      {/* A failed first read with no name to show: the heading is the kind of screen. */}
      <ProjectHeading
        name={name ?? "Project"}
        project={project}
        layout={layout}
        count={openTasks === null ? null : openWords(openTasks)}
        openTasks={openTasks}
        below={
          name !== null ? (
            <ProjectLabels
              selected={label}
              onSelect={setLabel}
              projectId={projectId}
              projectName={name}
              layout={layout}
            />
          ) : undefined
        }
        aside={
          layout === "desktop" ? (
            <QuickAddSlot
              layout={layout}
              selectedId={selectedId}
              screen={quickAdd}
              listKey={listKey}
              part="field"
            />
          ) : undefined
        }
      />
      <QuickAddSlot
        layout={layout}
        selectedId={selectedId}
        screen={quickAdd}
        listKey={listKey}
        part="strip"
      />
      {content}
    </>
  );
}
