import { useProjects } from "@/api/hooks";
import { ScreenHeading } from "@/features/shell/screen-heading";

/**
 * A project's screen (phase 2 design 6.5), at /projects/<id>, shown afresh
 * for each project: the Overview's sections scoped to it, and Later. Its
 * name comes from the cached projects, which a rename writes at once; an
 * id that names no project the person can see is "Project not found"
 * (design 6.1). For now its heading alone; Task 2.9 gives it the rest.
 */
export function ProjectScreen({ projectId }: { projectId: string }) {
  const projects = useProjects();
  if (!projects.data) return null;
  const project = projects.data.find((p) => p.id === projectId);
  return <ScreenHeading title={project ? project.name : "Project not found"} />;
}
