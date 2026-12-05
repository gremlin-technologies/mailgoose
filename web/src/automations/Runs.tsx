// An automation's Runs tab (MG-147): each contact's way through it, newest
// first, with the step it's on and how it ended, and Take out for one in
// progress (DELETE …/runs/{run}).
import { useCallback, useState } from "react";
import { Link } from "react-router";

import { useApi } from "../api/context";
import { attempt } from "../api/result";
import { Badge, formatDate, LoadFailed, Loading, useLoad } from "../components";
import type { Automation } from "./automation";
import { endReasonText, runStatusBadge, type Run, type RunStatus } from "./counts";
import { itemName, locate } from "./edit";
import type { FlowRefs } from "./flow";
import { ConfirmDialog } from "./Lifecycle";

type Page = { data: Run[]; next_cursor: string | null };

/** Runs a page lists. */
export const runsPageSize = 50;

const filters: { value: RunStatus | ""; label: string }[] = [
  { value: "", label: "All" },
  { value: "active", label: "In progress" },
  { value: "completed", label: "Completed" },
  { value: "exited", label: "Ended early" },
];

/** The step a run is on, or stopped at, in words: from the live version, else the draft. */
export function runStep(a: Automation, refs: FlowRefs, stepId: string | null): string {
  if (!stepId) return "";
  for (const def of [a.live, a.draft]) {
    if (def && locate(def, stepId)) return itemName(def, stepId, refs, def === a.draft ? a.problems : []);
  }
  return "A step since removed";
}

export function Runs({ automation: a, refs, onRemoved }: { automation: Automation; refs: FlowRefs; onRemoved: () => void }) {
  const api = useApi();
  const [status, setStatus] = useState<RunStatus | "">("");
  const [cursors, setCursors] = useState<string[]>([]);
  const cursor = cursors.at(-1);
  const load = useCallback(
    () =>
      attempt(() =>
        api.GET("/v1/automations/{automation_id}/runs", {
          params: { path: { automation_id: a.id }, query: { status: status || undefined, limit: runsPageSize, cursor } },
        }),
      ),
    [api, a.id, status, cursor],
  );
  const { state, reload, replace } = useLoad<Page>(load);
  const [removing, setRemoving] = useState<Run | null>(null);
  const [notice, setNotice] = useState<string>();

  async function remove(run: Run) {
    const res = await attempt(() =>
      api.DELETE("/v1/automations/{automation_id}/runs/{run_id}", { params: { path: { automation_id: a.id, run_id: run.id } } }),
    );
    if (!res.ok) return res.failure;
    if (state.status === "ok" && res.data) {
      const ended = res.data;
      replace({ ...state.data, data: state.data.data.map((r) => (r.id === ended.id ? ended : r)) });
    }
    setRemoving(null);
    setNotice(`Took ${run.email ?? "the contact"} out. They take no more steps.`);
    onRemoved();
    return undefined;
  }

  return (
    <section className="stack" aria-label="Runs">
      <div className="row-form">
        <label className="field">
          <span>Show</span>
          <select
            value={status}
            onChange={(e) => {
              setStatus(e.target.value as RunStatus | "");
              setCursors([]);
            }}
          >
            {filters.map((f) => (
              <option key={f.value} value={f.value}>
                {f.label}
              </option>
            ))}
          </select>
        </label>
        <button type="button" className="button" onClick={reload}>
          Refresh
        </button>
      </div>
      {notice && (
        <div className="notice notice-good" role="status">
          <p>{notice}</p>
        </div>
      )}
      {state.status === "loading" && <Loading />}
      {state.status === "failed" && <LoadFailed failure={state.failure} retry={reload} />}
      {state.status === "ok" &&
        (state.data.data.length === 0 && !cursor ? (
          <p className="empty">
            {a.status === "draft"
              ? "No one yet. Contacts start it once it's turned on and its trigger happens."
              : status
                ? "No runs like that."
                : "No one yet. Contacts start it the next time its trigger happens."}
          </p>
        ) : (
          <>
            <div className="table-scroll">
              <table className="table">
                <thead>
                  <tr>
                    <th>Contact</th>
                    <th>Status</th>
                    <th>Step</th>
                    <th>Started</th>
                    <th>Ended</th>
                    <th>
                      <span className="visually-hidden">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {state.data.data.map((r) => (
                    <tr key={r.id}>
                      <td>{r.contact_id ? <Link to={`/contacts/${r.contact_id}`}>{r.email}</Link> : <span className="muted">Deleted contact</span>}</td>
                      <td>
                        <Badge tone={runStatusBadge[r.status].tone}>{runStatusBadge[r.status].label}</Badge>
                      </td>
                      <td>{r.status === "completed" ? <span className="muted">Reached the end</span> : runStep(a, refs, r.step_id)}</td>
                      <td className="muted">{formatDate(r.started_at)}</td>
                      <td className="muted">
                        {r.ended_at ? formatDate(r.ended_at) : ""}
                        {r.end_reason && <span className="run-reason">{endReasonText[r.end_reason]}</span>}
                      </td>
                      <td>
                        {r.status === "active" && (
                          <button
                            type="button"
                            className="button small"
                            aria-label={`Take ${r.email ?? "this contact"} out`}
                            onClick={() => setRemoving(r)}
                          >
                            Take out
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <nav className="row pager" aria-label="Pages of runs">
              <button type="button" className="button small" disabled={cursors.length === 0} onClick={() => setCursors((c) => c.slice(0, -1))}>
                Previous
              </button>
              <button
                type="button"
                className="button small"
                disabled={!state.data.next_cursor}
                onClick={() => state.data.next_cursor && setCursors((c) => [...c, state.data.next_cursor as string])}
              >
                Next
              </button>
            </nav>
          </>
        ))}
      {removing && (
        <ConfirmDialog
          title={`Take ${removing.email ?? "this contact"} out?`}
          action="Take out"
          busyAction="Taking out…"
          danger
          onClose={() => setRemoving(null)}
          onConfirm={() => remove(removing)}
        >
          <p>
            They take no more steps in {a.name}. An email still waiting to go to them isn't sent, and its credit comes back.
            This can't be undone.
          </p>
          {!(a.live ?? a.draft).reentry && <p className="muted small">They can't go through it again, since it lets contacts through once.</p>}
        </ConfirmDialog>
      )}
    </section>
  );
}
