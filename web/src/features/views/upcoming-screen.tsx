import { ScreenHeading } from "@/features/shell/screen-heading";

/**
 * Upcoming (phase 2 design 6.4), at /upcoming: Coming up, open, each day of
 * the next seven a heading of its own. For now its heading alone; Task 2.7
 * gives it the days.
 */
export function UpcomingScreen() {
  return <ScreenHeading title="Upcoming" />;
}
