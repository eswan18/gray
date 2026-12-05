import { useLocation, useMatch } from "react-router";

import { HomeScreen } from "@/features/home/home-screen";
import { listBehind, listScreenOf } from "@/features/task/task-entry";
import {
  FilterScreenSlot,
  ProjectScreenSlot,
  TodayScreenSlot,
  UpcomingScreenSlot,
} from "@/slots/screens";
import { SearchBehindSlot } from "@/slots/search";

/**
 * The one element the list screens' routes and a task's render (phase 2
 * design 6.9): /, /today, /upcoming, /projects/:id, /filters/:id and
 * /task/:id. At a list's own address it shows that list; at a task's, the
 * list the task was opened from (task-entry.ts's listBehind: the address
 * a row's link, Enter or quick add's Open put in the task's history
 * entry), beside or under the task's panel on desktop and under its sheet
 * on a phone, or the Overview when there is none (a task opened from
 * outside the app). Because every one of those routes renders this same
 * element, a list keeps its state (Coming up's open days, the selection,
 * the window's place) while a task opens and closes over it.
 *
 * A project's or a filter's id is read from the address the list is at,
 * never from the router's params, which at /task/:id are the task's. The
 * search keeps its own route; behind a task it is SearchBehind, which
 * names no page, takes no focus and reads nothing again as it mounts.
 */
export function ListHost() {
  const location = useLocation();
  const atTask = useMatch("/task/:id") !== null;
  const behind = atTask ? listBehind(location.state) : null;
  const screen = listScreenOf(atTask ? (behind?.pathname ?? "/") : location.pathname);
  switch (screen?.kind) {
    case "today":
      return <TodayScreenSlot />;
    case "upcoming":
      return <UpcomingScreenSlot />;
    case "project":
      return <ProjectScreenSlot key={screen.id} projectId={screen.id} />;
    case "filter":
      return <FilterScreenSlot key={screen.id} filterId={screen.id} />;
    case "search":
      if (behind) return <SearchBehindSlot location={behind} />;
      return <HomeScreen />;
    default:
      return <HomeScreen />;
  }
}
