/**
 * The questions asked before a delete. Manage's (phase 2 design 7.1 to
 * 7.3) each say in words what the server does, in the CLI's facts: there
 * is no undelete, so there is no Undo, and each says so. A task's (web
 * design 6) names it. Names and titles are the person's text, shown as
 * text (ConfirmDialog's).
 */

export type Question = {
  /** The dialog's title, which names it. */
  title: string;
  description: string;
  /** The button that goes ahead, in the warning colour. */
  confirm: string;
};

const GONE_FOR_GOOD = "Nothing deleted can be brought back.";

/**
 * A project's: the server soft-deletes the project row alone, and its
 * tasks, open and completed, with their comments, and its labels are then
 * not found anywhere (ops.DeleteProject). open is its open task count from
 * the Overview's data (0 when the data leaves it out), or null when that
 * could not be read: then all its tasks go, as gray project rm asks when it
 * could not count.
 */
export function projectQuestion(name: string, open: number | null): Question {
  let description: string;
  if (open === null) {
    description = `All its tasks go with it, with its labels and every comment on them. ${GONE_FOR_GOOD}`;
  } else if (open === 0) {
    description = `It has no open tasks. Any completed ones go with it, with its labels and their comments. ${GONE_FOR_GOOD}`;
  } else {
    const tasks =
      open === 1 ? "Its open task goes" : `Its ${open.toLocaleString("en-GB")} open tasks go`;
    description = `${tasks} with it, with any completed ones, its labels and every comment on them. ${GONE_FOR_GOOD}`;
  }
  return { title: `Delete the project “${name}”?`, description, confirm: "Delete project" };
}

/** A label's: the server takes it off every task that has it, in the same transaction; the tasks stay (ops.DeleteLabel). */
export function labelQuestion(name: string, projectName: string): Question {
  return {
    title: `Delete the label “${name}” in ${projectName}?`,
    description: `It comes off every task that has it. The tasks stay. ${GONE_FOR_GOOD}`,
    confirm: "Delete label",
  };
}

/** A task's: the panel's and the sheet's Delete task, and a row's Delete…. */
export function taskQuestion(title: string): Question {
  return {
    title: "Delete this task?",
    description: `“${title}” will be deleted.`,
    confirm: "Delete",
  };
}

/** A saved filter's: tasks are not changed. */
export function filterQuestion(name: string): Question {
  return {
    title: `Delete the filter “${name}”?`,
    description: `Your tasks are not changed. ${GONE_FOR_GOOD}`,
    confirm: "Delete filter",
  };
}
