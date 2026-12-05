import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { Link, useParams, useSearchParams } from "react-router";

import { useApi } from "../api/context";
import { attempt, type Failure, type Result } from "../api/result";
import { Badge, FailureNotice, LoadFailed, Loading, useLoad, type Loaded } from "../components";
import { Dialog } from "../dialog";
import { useEmails } from "../pages/Emails";
import { useContactFields } from "../pages/Fields";
import { useForms } from "../pages/Forms";
import { useTags, type Tag } from "../pages/Tags";
import { statusBadge, type Automation, type Named, type Trigger } from "./automation";
import { fixCount, itemName, locate, newStep, problemItem, stepsInside, type Place, type StepType } from "./edit";
import { flowMoves, type FlowItem, type FlowRefs } from "./flow";
import { Flowchart, type FlowEditor } from "./Flowchart";
import { SettingsPanel, type EmailSummary, type PanelActions, type PanelLists } from "./Panel";

/** What the page says when a save finds the draft changed elsewhere. */
export const conflictText = "This automation was changed somewhere else, so it's been reloaded. Check it, then make your change again.";

/**
 * One automation's page, the builder (MG-145, MG-146): a top bar with its
 * name (click to rename), status and what's left to fix, then its draft as a
 * flowchart. A + on a connector inserts a step; clicking a card opens its
 * settings in a panel beside the chart, which saves each change as it's
 * made. Every change goes through one queue, in order, each with the
 * draft_version the one before it left, so the API's version check only
 * trips on a change made somewhere else; that reloads with a message.
 */
export function AutomationPage() {
  const api = useApi();
  const { id = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const load = useCallback(
    () => attempt(() => api.GET("/v1/automations/{automation_id}", { params: { path: { automation_id: id } } })),
    [api, id],
  );
  const { state, reload, replace } = useLoad(load);
  const tags = useTags();
  const forms = useForms();
  const fields = useContactFields();
  const emails = useEmails();
  // The designer's "Save and exit" comes back with the send step it opened from (?step=).
  const [selected, setSelected] = useState<FlowItem | null>(() => params.get("step"));
  const [failure, setFailure] = useState<Failure>();
  const [notice, setNotice] = useState<string>();
  const [reloads, setReloads] = useState(0);
  const [confirming, setConfirming] = useState<string | null>(null);
  const latest = useRef<Automation | null>(null);
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  const chart = useRef<HTMLDivElement>(null);
  const focusNext = useRef<FlowItem | null>(null);
  const cancel = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (state.status === "ok") latest.current = state.data;
  }, [state]);

  useEffect(() => {
    if (params.has("step")) setParams({}, { replace: true });
  }, [params, setParams]);

  // Focus a card once it's drawn: after the panel closes, or a step is deleted or moved.
  useEffect(() => {
    const item = focusNext.current;
    if (!item) return;
    const el = chart.current?.querySelector<HTMLElement>(`[data-item="${item}"]`);
    if (!el) return;
    focusNext.current = null;
    el.focus();
    el.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  });

  const apply = useCallback(
    (a: Automation) => {
      latest.current = a;
      replace(a);
    },
    [replace],
  );

  /**
   * Runs one change after those before it, with the draft as they left it,
   * and answers what it saved. A version conflict reloads the automation
   * and says so (null); any other failure is kept to show in the panel,
   * unless quiet, and answered.
   */
  const run = useCallback(
    <T,>(op: (a: Automation) => Promise<Result<T | undefined>>, automationOf: (t: T) => Automation, quiet = false): Promise<Result<T> | null> => {
      const next = queue.current.then(async (): Promise<Result<T> | null> => {
        const a = latest.current;
        if (!a) return null;
        const res = await op(a);
        if (res.ok) {
          if (!res.data) return null;
          apply(automationOf(res.data));
          setFailure(undefined);
          setNotice(undefined);
          return { ok: true, data: res.data };
        }
        if (res.failure.code === "version_conflict") {
          const fresh = await attempt(() => api.GET("/v1/automations/{automation_id}", { params: { path: { automation_id: a.id } } }));
          if (fresh.ok && fresh.data) apply(fresh.data);
          setFailure(undefined);
          setNotice(conflictText);
          setReloads((n) => n + 1);
          return null;
        }
        if (!quiet) setFailure(res.failure);
        return res;
      });
      queue.current = next.catch(() => null);
      return next;
    },
    [api, apply],
  );

  const path = (a: Automation) => ({ automation_id: a.id });

  const insert = useCallback(
    async (place: Place, type: StepType) => {
      const done = await run(
        (a) =>
          attempt(() =>
            api.POST("/v1/automations/{automation_id}/steps", {
              params: { path: path(a) },
              body: { draft_version: a.draft_version, step: newStep(type), ...place },
            }),
          ),
        (r) => r.automation,
      );
      if (done?.ok) setSelected(done.data.step.id);
    },
    [api, run],
  );

  const saveStep = useCallback(
    async (stepId: string, fields: Record<string, unknown>) =>
      (await run(
        (a) =>
          attempt(() =>
            api.PATCH("/v1/automations/{automation_id}/steps/{step_id}", {
              params: { path: { ...path(a), step_id: stepId } },
              // The schema leaves fields open (any of the step's settings).
              body: { draft_version: a.draft_version, fields: fields as Record<string, never> },
            }),
          ),
        (r) => r.automation,
      ))?.ok === true,
    [api, run],
  );

  const move = useCallback(
    async (stepId: string, place: Place) =>
      (await run(
        (a) =>
          attempt(() =>
            api.POST("/v1/automations/{automation_id}/steps/{step_id}/move", {
              params: { path: { ...path(a), step_id: stepId } },
              body: { draft_version: a.draft_version, ...place },
            }),
          ),
        (r) => r.automation,
      ))?.ok === true,
    [api, run],
  );

  const update = useCallback(
    async (body: { name?: string; trigger?: Trigger | null }, quiet = false) =>
      run(
        (a) => attempt(() => api.PATCH("/v1/automations/{automation_id}", { params: { path: path(a) }, body })),
        (r) => r,
        quiet,
      ),
    [api, run],
  );

  /** Deletes a step and puts focus on the card above it. */
  const removeNow = useCallback(
    async (stepId: string) => {
      const a = latest.current;
      // Set before the change, so the render that draws it moves focus.
      focusNext.current = a ? (flowMoves(a.draft).get(stepId)?.up ?? "trigger") : "trigger";
      const done = await run(
        (cur) =>
          attempt(() =>
            api.DELETE("/v1/automations/{automation_id}/steps/{step_id}", {
              params: { path: { ...path(cur), step_id: stepId }, query: { draft_version: cur.draft_version } },
            }),
          ),
        (r) => r.automation,
      );
      if (!done?.ok) {
        focusNext.current = null;
        return;
      }
      const removed = done.data.removed_step_ids;
      setSelected((s) => (s !== null && removed.includes(s) ? null : s));
    },
    [api, run],
  );

  /** Delete from the panel or a card's menu: at once, unless it's an if/else with steps on its paths. The Delete key always asks. */
  const remove = useCallback(
    (stepId: string, ask: boolean) => {
      const step = latest.current ? locate(latest.current.draft, stepId)?.step : undefined;
      if (!step) return;
      if (ask || stepsInside(step) > 0) setConfirming(stepId);
      else void removeNow(stepId);
    },
    [removeNow],
  );

  const editor: FlowEditor = useMemo(
    () => ({
      insert: (place, type) => void insert(place, type),
      // From a card's menu, focus follows the card to its new place.
      move: (stepId, place) => {
        focusNext.current = stepId;
        void move(stepId, place).then((ok) => {
          if (!ok) focusNext.current = null;
        });
      },
      remove,
    }),
    [insert, move, remove],
  );

  const select = useCallback((item: FlowItem | null) => {
    setFailure(undefined);
    setSelected(item);
  }, []);

  const crumb = (
    <p className="crumb">
      <Link to="/automations">Automations</Link>
    </p>
  );
  if (state.status === "loading") return <Loading />;
  if (state.status === "failed") {
    return (
      <section className="page">
        {crumb}
        <header className="page-head">
          <h1>Automation</h1>
        </header>
        <LoadFailed failure={state.failure} retry={reload} />
      </section>
    );
  }
  const a = state.data;
  const lists = [tags, forms, fields, emails];
  const failed = lists.find((l) => l.state.status === "failed");
  const ready = lists.every((l) => l.state.status === "ok");
  const refs: FlowRefs = { tags: named(tags.state), forms: named(forms.state), fields: named(fields.state), emails: named(emails.state) };
  const open = selected !== null && (selected === "trigger" || locate(a.draft, selected)) ? selected : null;

  const panelLists: PanelLists = {
    tags: tags.state.status === "ok" ? tags.state.data : [],
    forms: forms.state.status === "ok" ? forms.state.data : [],
    fields: fields.state.status === "ok" ? fields.state.data : [],
    emails: emails.state.status === "ok" ? emails.state.data : [],
  };
  const actions: PanelActions = {
    saveStep,
    saveTrigger: async (trigger) => (await update({ trigger }))?.ok === true,
    move,
    remove: (stepId) => remove(stepId, false),
    close: () => {
      focusNext.current = open;
      select(null);
    },
    tagCreated: (t: Tag) => tags.replace([...panelLists.tags, t].sort((x, y) => x.name.localeCompare(y.name))),
    emailCreated: (e: EmailSummary) => emails.replace([e, ...panelLists.emails]),
  };

  const confirmStep = confirming ? locate(a.draft, confirming)?.step : undefined;
  const inside = confirmStep ? stepsInside(confirmStep) : 0;

  return (
    <section className="page automation-page">
      {crumb}
      <header className="page-head flow-head">
        <Title name={a.name} rename={(name) => update({ name }, true)} />
        <div className="flow-head-state">
          <Badge tone={statusBadge[a.status].tone}>{statusBadge[a.status].label}</Badge>
          {a.has_unpublished_changes && <Badge tone="info">Unpublished changes</Badge>}
          {ready && a.problems.length > 0 && (
            <button type="button" className="button small flow-fixes" onClick={() => select(problemItem(a.problems[0]))}>
              <span className="flow-dot" aria-hidden="true" />
              {fixCount(a.problems.length)}
            </button>
          )}
        </div>
      </header>
      {notice && (
        <div className="notice notice-warn" role="status">
          <p>{notice}</p>
        </div>
      )}
      {failed?.state.status === "failed" ? (
        <LoadFailed failure={failed.state.failure} retry={failed.reload} />
      ) : !ready ? (
        <Loading />
      ) : (
        <div ref={chart} className={open ? "flow-builder with-panel" : "flow-builder"}>
          <Flowchart definition={a.draft} refs={refs} problems={a.problems} selected={open} onSelect={select} editor={editor} />
          {open && (
            <SettingsPanel
              key={`${open}:${reloads}`}
              automation={a}
              item={open}
              refs={refs}
              lists={panelLists}
              actions={actions}
              failure={failure}
            />
          )}
        </div>
      )}
      {confirmStep && (
        <Dialog
          title={confirmStep.type === "branch" ? "Delete this if/else?" : "Delete this step?"}
          onClose={() => setConfirming(null)}
          initialFocus={cancel}
        >
          <div className="stack">
            <p>{itemName(a.draft, confirmStep.id, refs, a.problems)}</p>
            {inside > 0 && (
              <p>
                {inside === 1
                  ? "The 1 step on its Yes and No paths goes with it."
                  : `The ${inside.toLocaleString()} steps on its Yes and No paths go with it.`}
              </p>
            )}
            <div className="modal-actions">
              <button ref={cancel} type="button" className="button" onClick={() => setConfirming(null)}>
                Cancel
              </button>
              <button
                type="button"
                className="button danger"
                onClick={() => {
                  setConfirming(null);
                  void removeNow(confirmStep.id);
                }}
              >
                {inside > 0 ? `Delete ${inside + 1} steps` : "Delete step"}
              </button>
            </div>
          </div>
        </Dialog>
      )}
    </section>
  );
}

/** The automation's name as the page's title; clicking it renames it in place. Enter or leaving the box saves, Escape cancels. */
function Title({ name, rename }: { name: string; rename: (name: string) => Promise<Result<Automation> | null> }) {
  const [editing, setEditing] = useState(false);
  const [value, setValue] = useState(name);
  const [error, setError] = useState<string>();
  const [failure, setFailure] = useState<Failure>();
  const button = useRef<HTMLButtonElement>(null);
  const done = useRef(false);
  const hintId = useId();

  function start() {
    setValue(name);
    setError(undefined);
    setFailure(undefined);
    done.current = false;
    setEditing(true);
  }

  function stop() {
    setEditing(false);
    requestAnimationFrame(() => button.current?.focus());
  }

  async function save(e?: FormEvent) {
    e?.preventDefault();
    if (done.current) return;
    const next = value.trim();
    if (next === name) return stop();
    if (!next) return setError("Give the automation a name.");
    setError(undefined);
    done.current = true;
    const saved = await rename(next);
    if (saved?.ok) return stop();
    done.current = false;
    // A conflict (null) reloaded the page's automation; take its name back up.
    if (saved === null) return stop();
    setFailure(saved.failure);
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Escape") {
      e.preventDefault();
      done.current = true;
      stop();
    }
  }

  if (editing) {
    return (
      <form className="flow-rename" onSubmit={(e) => void save(e)}>
        <label className="field">
          <span className="visually-hidden">Automation name</span>
          <input
            value={value}
            maxLength={100}
            autoComplete="off"
            autoFocus
            aria-invalid={error ? true : undefined}
            onChange={(e) => setValue(e.target.value)}
            onKeyDown={onKeyDown}
            onBlur={() => void save()}
          />
        </label>
        {error && (
          <p className="field-error" role="alert">
            {error}
          </p>
        )}
        <FailureNotice failure={failure} />
      </form>
    );
  }
  return (
    <div>
      <h1>
        <button ref={button} type="button" className="flow-title" title="Rename" onClick={start} aria-describedby={hintId}>
          {name}
        </button>
      </h1>
      <span id={hintId} className="visually-hidden">
        Click to rename
      </span>
    </div>
  );
}

function named(state: Loaded<Named[]>): Named[] {
  return state.status === "ok" ? state.data : [];
}
