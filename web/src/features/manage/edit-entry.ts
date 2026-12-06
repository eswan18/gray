/**
 * How Manage's "Edit…" opens a saved filter's screen with its editor open
 * (phase 2 design 6.8): the address's state, which the filter's screen
 * reads as it arrives (Task 3.5). Nothing else of the state is read here,
 * and a state from anything else, or from an older build, is not this.
 */
export const EDIT_FILTER_STATE = { editFilter: true } as const;

/** Whether an address's state says to open the filter's editor: Manage's "Edit…". */
export function arrivedToEdit(state: unknown): boolean {
  return (
    typeof state === "object" &&
    state !== null &&
    (state as { editFilter?: unknown }).editFilter === true
  );
}
