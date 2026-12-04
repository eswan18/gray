// The panel's pieces' one way to the toaster and to the words for failed
// actions (web design 7): the app's toast store and its report.
import { describeFailure } from "@/lib/report";
import { toast } from "@/ui/toast-store";

export { resetToasts, toast, useToasts, type ShownToast } from "@/ui/toast-store";
export { describeFailure, messageOf, report } from "@/lib/report";

/**
 * Tells of a failed change in a toast, as report (lib/report.ts) does, but
 * without its refetch of the lists: for a change of the task, after which
 * the task and every list are read again anyway (useTaskChange), so that
 * the lists are not asked for twice. verbed and subject make the words for
 * an unknown outcome: "the task may or may not have been moved".
 */
export function tell(err: unknown, verbed: string, subject?: string): void {
  const t = describeFailure(err, verbed, subject);
  if (t) toast.show(t);
}
