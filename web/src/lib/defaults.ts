import type { UUID, User } from "@/api/types.gen";

/**
 * The project a new task goes to when the person does not choose one: the
 * personal project (owner's decision, web design 5 and 12). This is the one place the app
 * reads it; a later setting for another default project replaces this
 * function's body and nothing else. defaults.test.ts fails if any other
 * code reads the personal project's id.
 */
export function defaultProjectId(me: User): UUID {
  return me.personal_project_id;
}
