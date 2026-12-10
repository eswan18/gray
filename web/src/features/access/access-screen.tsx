import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

import { useMe } from "@/api/hooks";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { AccountAccess } from "@/api/types.gen";
import { counted, ManageSection, rowClass, Status, Unread } from "@/features/manage/manage-parts";
import { ScreenHeading } from "@/features/shell/screen-heading";
import { Slab } from "@/features/shell/slab";
import { timestampText } from "@/lib/dates";
import { messageOf } from "@/lib/report";
import { useLayout, type Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

export const ACCESS_LINE =
  "Who may use Gray besides its owners: requests waiting for you, the accounts you let in, and those you turned away.";
export const NOT_AN_OWNER = "Only Gray's owners see who may use it.";
export const NO_REQUESTS = "No requests are waiting.";
export const NO_APPROVED = "Nobody else has been let in yet.";
export const NO_DECLINED = "Nobody has been turned away.";

type Decision = "approve" | "decline" | "revoke";

/** An account's name as the page shows it: its identity username, if it gave one. */
export function accountName(a: Pick<AccountAccess, "username">): string {
  return a.username?.trim() || "An account with no username";
}

const verbs: Record<Decision, { button: string; done: string }> = {
  approve: { button: "Approve", done: "Let in" },
  decline: { button: "Decline", done: "Declined" },
  revoke: { button: "Revoke", done: "Revoked access for" },
};

/**
 * Access, at /access, for Gray's owners only (OWNER_USER_IDS; the server
 * refuses anyone else, whatever this page shows): every account that asked
 * to use Gray, in three sections, each a region named by its heading.
 *
 *   - Requests: those waiting, each with its note, and Approve and Decline.
 *   - Let in: the accounts approved, each with Revoke, which shuts it out
 *     at its next request.
 *   - Turned away: those declined or revoked, each with Approve.
 *
 * A decision is sent once a press (the same decision again changes
 * nothing), and the list is then the server's answer. Its status line says
 * what was done, or why not. Reached from the account menu, shown to an
 * owner alone.
 */
export function AccessScreen() {
  const layout = useLayout();
  const me = useMe();
  const owner = me.data?.owner === true;
  const qc = useQueryClient();
  const list = useQuery({
    queryKey: keys.access,
    queryFn: ({ signal }) => api.accessList(signal),
    enabled: owner,
  });
  const [status, setStatus] = useState<ReactNode>(null);
  const [deciding, setDeciding] = useState<ReadonlySet<string>>(new Set());

  async function decide(a: AccountAccess, decision: Decision) {
    if (deciding.has(a.id)) return;
    setDeciding((d) => new Set(d).add(a.id));
    try {
      const after = await api.decideAccess(a.id, decision);
      qc.setQueryData<AccountAccess[]>(keys.access, (rows) =>
        rows?.map((r) => (r.id === after.id ? after : r)),
      );
      setStatus(`${verbs[decision].done} “${accountName(a)}”.`);
    } catch (err) {
      setStatus(`“${accountName(a)}” was not changed: ${messageOf(err)}`);
      void qc.invalidateQueries({ queryKey: keys.access });
    } finally {
      setDeciding((d) => {
        const next = new Set(d);
        next.delete(a.id);
        return next;
      });
    }
  }

  const rows = list.data ?? [];
  const pending = rows.filter((a) => a.standing === "pending");
  const granted = rows.filter((a) => a.standing === "granted");
  const declined = rows.filter((a) => a.standing === "declined" || a.standing === "revoked");
  const known = list.data !== undefined;

  const section = (
    title: string,
    accounts: AccountAccess[],
    empty: string,
    actions: Decision[],
  ) => (
    <ManageSection
      title={title}
      count={
        known
          ? { n: accounts.length, words: counted(accounts.length, "account", "accounts") }
          : undefined
      }
    >
      {list.isError ? (
        <Unread
          message={messageOf(list.error)}
          layout={layout}
          onRetry={() => void list.refetch()}
        />
      ) : !known ? (
        <p className={cn(rowClass(layout), "text-muted")}>Loading…</p>
      ) : accounts.length === 0 ? (
        <p className={cn(rowClass(layout), "text-muted")}>{empty}</p>
      ) : (
        <ul className="flex flex-col">
          {accounts.map((a) => (
            <AccountRow
              key={a.id}
              account={a}
              layout={layout}
              timezone={me.data?.timezone ?? "UTC"}
              actions={actions}
              busy={deciding.has(a.id)}
              onDecide={(d) => void decide(a, d)}
            />
          ))}
        </ul>
      )}
    </ManageSection>
  );

  return (
    <div className={cn("flex flex-col", layout === "phone" ? "gap-7" : "gap-9")}>
      <Slab layout={layout} line={owner ? ACCESS_LINE : undefined}>
        <ScreenHeading title="Access" />
      </Slab>
      {owner ? (
        <>
          <Status>{status}</Status>
          {section("Requests", pending, NO_REQUESTS, ["approve", "decline"])}
          {section("Let in", granted, NO_APPROVED, ["revoke"])}
          {section("Turned away", declined, NO_DECLINED, ["approve"])}
        </>
      ) : (
        <p className="text-muted">{NOT_AN_OWNER}</p>
      )}
    </div>
  );
}

/** One account: who, what it wrote, when it asked, and the decisions it may take. */
function AccountRow({
  account,
  layout,
  timezone,
  actions,
  busy,
  onDecide,
}: {
  account: AccountAccess;
  layout: Layout;
  timezone: string;
  actions: Decision[];
  busy: boolean;
  onDecide(d: Decision): void;
}) {
  const name = accountName(account);
  return (
    <li className={cn(rowClass(layout), "flex-wrap items-start py-2")}>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="font-medium [overflow-wrap:anywhere]">{name}</span>
        {account.note ? (
          <p className="whitespace-pre-wrap text-muted [overflow-wrap:anywhere]">{account.note}</p>
        ) : null}
        <span className="text-small text-muted">
          {account.standing === "revoked" ? "Revoked; " : ""}
          asked{" "}
          <time dateTime={account.requested_at}>
            {timestampText(account.requested_at, timezone)}
          </time>
        </span>
      </div>
      <div className="flex shrink-0 gap-2">
        {actions.map((d) => (
          <Button
            key={d}
            variant={d === "approve" ? "plain" : "danger"}
            size={layout}
            aria-label={`${verbs[d].button} “${name}”`}
            aria-disabled={busy || undefined}
            onClick={() => onDecide(d)}
          >
            {verbs[d].button}
          </Button>
        ))}
      </div>
    </li>
  );
}
