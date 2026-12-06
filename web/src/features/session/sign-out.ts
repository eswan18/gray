import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";

import { isApiError } from "@/api/errors";
import { api } from "@/api/routes";
import { browser } from "@/lib/browser";
import { clearAllDrafts } from "@/lib/drafts";
import { stopSnapshots } from "@/lib/snapshot";
import { describeFailure } from "@/lib/report";
import { toast } from "@/ui/toast-store";

/**
 * Signs out: POST /api/v1/logout, then every draft in the tab, the
 * Overview's snapshot (lib/snapshot.ts) and all server state go, and the page is loaded afresh at /, where signing in
 * is asked for, never started. A session already ended counts as signed
 * out; any other failure is told in a toast and nothing is cleared. The
 * account menu's Sign out, and the "Not allowed" screen's, the one way
 * out of it.
 */
export function useSignOut(): () => Promise<void> {
  const qc = useQueryClient();
  return useCallback(async () => {
    try {
      await api.logout();
    } catch (err) {
      // Already signed out is what was asked for; anything else is not.
      if (!(isApiError(err) && err.kind === "signed-out")) {
        const t = describeFailure(err, "signed out", "you");
        if (t) toast.show(t);
        return;
      }
    }
    clearAllDrafts();
    stopSnapshots();
    qc.clear();
    browser.assign("/");
  }, [qc]);
}
