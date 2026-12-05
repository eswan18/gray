import type { DateString, UUID, User } from "@/api/types.gen";

/** The screens quick add is on, as its defaults read them (phase 2 design 8). */
export type ScreenKind = "overview" | "today" | "upcoming" | "project" | "filter";

/**
 * The project a new task goes to when the person does not choose one: the
 * screen's project, on a project's screen (phase 2 design 8), else the
 * personal project (owner's decision, web design 5 and 12). This is the one
 * place the app reads the personal project's id; a later setting for
 * another default project replaces this function's body and nothing else.
 * defaults.test.ts fails if any other code reads it.
 */
export function defaultProjectId(me: User, screenProjectId?: UUID | null): UUID {
  return screenProjectId ?? me.personal_project_id;
}

/**
 * The due date a new task gets when the person neither types nor chooses
 * one: today on Today's screen (phase 2 design 8, question 2: a task added
 * there undated would leave the screen at the next read), none anywhere
 * else. today is the account's (lib/dates.ts: dates are strings).
 */
export function defaultDueDate(screen: ScreenKind, today: DateString): DateString | null {
  return screen === "today" ? today : null;
}
