// The automation builder's dialogs (MG-147): turning on, publishing and
// resuming from a summary the person confirms, as a campaign launch does;
// sending a test; the repeat setting; deleting, discarding changes and
// taking a contact out; and a send step's email report.
import { useEffect, useRef, useState, type FormEvent } from "react";

import { useApi } from "../api/context";
import { attempt, type Failure } from "../api/result";
import type { components } from "../api/schema";
import { share } from "../campaigns/Report";
import { SharedDomainNudge } from "../campaigns/steps";
import { FailureNotice, formatDate } from "../components";
import { Dialog } from "../dialog";
export { ConfirmDialog } from "../dialog";
import { useSession } from "../session";
import { triggerText, type Automation } from "./automation";
import { count, waitTotal, type StepReport } from "./counts";
import { itemName, locate } from "./edit";
import type { FlowItem, FlowRefs } from "./flow";
import {
  automationConfirmationOf,
  launchWords,
  stepProblemsOf,
  type AutomationConfirmation,
  type LaunchAction,
  type StepProblem,
  type SummaryWarning,
} from "./lifecycle";

type Published = components["schemas"]["AutomationPublished"];
type TestResult = components["schemas"]["AutomationTestResult"];
type Address = { name: string; email: string };

function address(a: Address): string {
  return a.name ? `${a.name} <${a.email}>` : a.email;
}

/** The step a problem or warning is on, as a link that shows it on the chart; the trigger's too. */
function StepLink({ automation, refs, item, onShowStep }: { automation: Automation; refs: FlowRefs; item: FlowItem; onShowStep: (item: FlowItem) => void }) {
  // A step the draft no longer has (a live one it removed) has no card to show.
  const found = item === "trigger" || locate(automation.draft, item) !== null;
  if (!found) return <>A removed step</>;
  const name = itemName(automation.draft, item, refs, automation.problems);
  return (
    <button type="button" className="link" onClick={() => onShowStep(item)}>
      {name}
    </button>
  );
}

/** What stops it, each on its step with a link to it, the account's own last. */
export function StepProblems({
  problems,
  automation,
  refs,
  onShowStep,
}: {
  problems: StepProblem[];
  automation: Automation;
  refs: FlowRefs;
  onShowStep: (item: FlowItem) => void;
}) {
  return (
    <ul className="problems-list">
      {problems.map((p, i) => (
        <li key={i}>
          {p.step_id !== undefined && (
            <>
              <StepLink automation={automation} refs={refs} item={p.step_id ?? "trigger"} onShowStep={onShowStep} />:{" "}
            </>
          )}
          {p.message}
          {p.hint && <span className="hint"> {p.hint}</span>}
        </li>
      ))}
    </ul>
  );
}

type LaunchState =
  | { kind: "checking" }
  | { kind: "summary"; confirmation: AutomationConfirmation }
  | { kind: "problems"; failure: Failure; problems: StepProblem[] }
  | { kind: "failed"; failure: Failure };

/**
 * Turning on, publishing or resuming, as a campaign launch works: it asks
 * the API for the summary first (nothing changes), shows it with the email
 * check's warnings, or what has to be fixed with links to the steps, and
 * goes ahead only when the person presses confirm, sending the summary's
 * code back. A resume with nothing to publish needs no summary: it's done
 * on the first call.
 */
export function LaunchDialog({
  automation: a,
  action,
  refs,
  onClose,
  onDone,
  onShowStep,
}: {
  automation: Automation;
  action: LaunchAction;
  refs: FlowRefs;
  onClose: () => void;
  onDone: (p: Published) => void;
  onShowStep: (item: FlowItem) => void;
}) {
  const api = useApi();
  const [state, setState] = useState<LaunchState>({ kind: "checking" });
  const [busy, setBusy] = useState(false);
  const words = launchWords[action];
  const cancel = useRef<HTMLButtonElement>(null);

  async function call(code?: string) {
    const params = { params: { path: { automation_id: a.id } }, body: code ? { confirm: code } : {} };
    const res = await attempt(() =>
      action === "activate"
        ? api.POST("/v1/automations/{automation_id}/activate", params)
        : action === "publish"
          ? api.POST("/v1/automations/{automation_id}/publish", params)
          : api.POST("/v1/automations/{automation_id}/resume", params),
    );
    if (res.ok) {
      if (res.data) onDone(res.data);
      return;
    }
    const c = automationConfirmationOf(res.failure);
    if (c) return setState({ kind: "summary", confirmation: c });
    const problems = stepProblemsOf(res.failure.details?.problems);
    if (problems.length > 0) return setState({ kind: "problems", failure: res.failure, problems });
    setState({ kind: "failed", failure: res.failure });
  }

  // Ask for the summary as the dialog opens.
  const asked = useRef(false);
  useEffect(() => {
    if (asked.current) return;
    asked.current = true;
    void call();
    // Once, when it opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function confirm(code: string) {
    setBusy(true);
    await call(code);
    setBusy(false);
  }

  async function again() {
    setState({ kind: "checking" });
    await call();
  }

  const show = (item: FlowItem) => {
    onClose();
    onShowStep(item);
  };

  return (
    <Dialog title={words.title(a.name)} onClose={onClose} initialFocus={state.kind === "checking" ? undefined : cancel}>
      {state.kind === "checking" && <p role="status">Checking the automation and its emails…</p>}
      {state.kind === "summary" && <Summary automation={a} confirmation={state.confirmation} refs={refs} onShowStep={show} />}
      {state.kind === "problems" && (
        <div className="notice notice-error" role="alert">
          <p>{action === "activate" ? "Fix these before you turn it on:" : action === "publish" ? "Fix these before you publish:" : "Fix these before you resume it:"}</p>
          <StepProblems problems={state.problems} automation={a} refs={refs} onShowStep={show} />
        </div>
      )}
      {state.kind === "failed" && <FailureNotice failure={state.failure} />}
      <div className="modal-actions">
        <button ref={cancel} type="button" className="button" onClick={onClose} disabled={busy}>
          {state.kind === "summary" ? "Not yet" : "Close"}
        </button>
        {state.kind === "summary" && (
          <button type="button" className="button primary" disabled={busy} onClick={() => void confirm(state.confirmation.code)}>
            {busy ? words.busy : words.confirm}
          </button>
        )}
        {state.kind === "failed" && state.failure.code === "invalid_confirmation" && (
          <button type="button" className="button primary" onClick={() => void again()}>
            Get a new summary
          </button>
        )}
      </div>
    </Dialog>
  );
}

function Summary({
  automation: a,
  confirmation: { summary: s, expires_at },
  refs,
  onShowStep,
}: {
  automation: Automation;
  confirmation: AutomationConfirmation;
  refs: FlowRefs;
  onShowStep: (item: FlowItem) => void;
}) {
  const shared = s.emails.find((e) => e.shared_domain);
  const longest = `${count(s.longest.steps, "step")}, ${count(s.longest.emails, "email")}, ${waitTotal(s.longest.wait_minutes)}`;
  return (
    <div className="stack launch-summary-body">
      <dl className="facts">
        <dt>Starts when</dt>
        <dd>{triggerText(s.trigger, refs.tags, refs.forms)}</dd>
        <dt>Steps</dt>
        <dd>{count(s.steps, "step")}</dd>
        <dt>Longest way through</dt>
        <dd>{longest}</dd>
        {s.action !== "activate" && (
          <>
            <dt>In progress</dt>
            <dd>{count(s.runs_active, "contact")}</dd>
          </>
        )}
      </dl>
      {s.emails.length === 0 ? (
        <p>It sends no emails.</p>
      ) : (
        <>
          <p>{s.emails.length === 1 ? "It sends 1 email:" : `It sends ${s.emails.length.toLocaleString()} emails:`}</p>
          <ul className="summary-emails">
            {s.emails.map((e) => (
              <li key={e.step_id}>
                <strong>{e.name}</strong>
                {e.changed && <span className="muted"> (changed since it was published)</span>}
                <br />
                <span className="small">
                  “{e.subject}” from {address(e.from)}
                  {e.reply_to.length > 0 && `, replies to ${e.reply_to.map(address).join(", ")}`}
                  {!e.tracking && ", opens and clicks not tracked"}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {s.removed_steps.length > 0 && (
        <p>
          {s.removed_steps.length === 1 ? "It removes 1 step" : `It removes ${s.removed_steps.length.toLocaleString()} steps`}
          {s.runs_ending > 0
            ? `. The ${count(s.runs_ending, "contact")} on ${s.removed_steps.length === 1 ? "it stop" : "them stop"} there.`
            : ", which no one is on."}
        </p>
      )}
      {s.test_mode && (
        <p className="notice" role="note">
          Your account is in test mode, so its emails go only to your test addresses and to you. Everyone else is skipped.
        </p>
      )}
      {shared && <SharedDomainNudge from={shared.from} replyTo={shared.reply_to} />}
      {s.warnings.length > 0 && (
        <>
          <p>The email check has warnings. They don't stop it:</p>
          <Warnings warnings={s.warnings} automation={a} refs={refs} onShowStep={onShowStep} />
        </>
      )}
      <p className="muted small">
        {s.action === "activate"
          ? "Contacts who already match the trigger don't start it; only the next ones do. "
          : ""}
        This summary is good until {formatDate(expires_at)}. A change to the automation or its emails needs a new one.
      </p>
    </div>
  );
}

function Warnings({
  warnings,
  automation,
  refs,
  onShowStep,
}: {
  warnings: SummaryWarning[];
  automation: Automation;
  refs: FlowRefs;
  onShowStep: (item: FlowItem) => void;
}) {
  return (
    <ul className="issues issues-warning" aria-label="Warnings">
      {warnings.map((w, i) => (
        <li key={i}>
          {w.step_id && (
            <>
              <StepLink automation={automation} refs={refs} item={w.step_id} onShowStep={onShowStep} />:{" "}
            </>
          )}
          {w.line ? `Line ${w.line}: ` : w.url ? `${w.url}: ` : ""}
          {w.message}
        </li>
      ))}
    </ul>
  );
}

/**
 * Sends each send step's email once, now, to one address: the owner's by
 * default (MG-143). Steps that can't go are listed with what to fix.
 */
export function TestDialog({
  automation: a,
  refs,
  onClose,
  onShowStep,
}: {
  automation: Automation;
  refs: FlowRefs;
  onClose: () => void;
  onShowStep: (item: FlowItem) => void;
}) {
  const api = useApi();
  const { state } = useSession();
  const owner = state.status === "signed-in" ? state.session.user.email : "";
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const [result, setResult] = useState<TestResult>();
  const field = useRef<HTMLInputElement>(null);

  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setFailure(undefined);
    setResult(undefined);
    const address = to.trim();
    const res = await attempt(() =>
      api.POST("/v1/automations/{automation_id}/test", { params: { path: { automation_id: a.id } }, body: address ? { to: address } : {} }),
    );
    setBusy(false);
    if (!res.ok) return setFailure(res.failure);
    setResult(res.data);
  }

  const show = (item: FlowItem) => {
    onClose();
    onShowStep(item);
  };
  const skipped = result?.steps.filter((s) => s.status === "skipped") ?? [];

  return (
    <Dialog title="Send a test" onClose={onClose} initialFocus={field}>
      <form className="stack" onSubmit={send}>
        <p className="muted">
          Each email the automation sends goes once, now, with no waits and no tags changed. It's free, and it counts toward
          your 50 test emails a day.
        </p>
        <label className="field">
          <span>Send it to</span>
          <input
            ref={field}
            type="email"
            value={to}
            onChange={(e) => setTo(e.target.value)}
            placeholder={owner ? `${owner} (you), if left empty` : "You, if left empty"}
            autoComplete="off"
          />
        </label>
        {result && (
          <div className={result.sent > 0 ? "notice notice-good" : "notice"} role="status">
            <p>
              {result.sent > 0 ? `Sent ${count(result.sent, "email")} to ${result.to}.` : "Nothing was sent."}{" "}
              {`${result.sent_today.toLocaleString()} of ${result.daily_limit.toLocaleString()} test emails used today.`}
            </p>
          </div>
        )}
        {skipped.length > 0 && (
          <div className="notice notice-warn" role="note">
            <p>{skipped.length === 1 ? "1 email was skipped:" : `${skipped.length.toLocaleString()} emails were skipped:`}</p>
            <StepProblems
              problems={skipped.flatMap((s) =>
                stepProblemsOf(s.problems).map((p) => ({ ...p, step_id: s.step_id }) satisfies StepProblem),
              )}
              automation={a}
              refs={refs}
              onShowStep={show}
            />
          </div>
        )}
        <FailureNotice failure={failure} />
        <div className="modal-actions">
          <button type="button" className="button" onClick={onClose}>
            Close
          </button>
          <button type="submit" className="button primary" disabled={busy}>
            {busy ? "Sending…" : "Send test"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** The repeat setting (reentry): whether a contact can go through the automation more than once. */
export function SettingsDialog({
  automation: a,
  onClose,
  save,
}: {
  automation: Automation;
  onClose: () => void;
  /** Saves the setting; resolves to whether it saved, with why not. */
  save: (reentry: boolean) => Promise<{ ok: true } | { ok: false; failure?: Failure }>;
}) {
  const [reentry, setReentry] = useState(a.draft.reentry);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const box = useRef<HTMLInputElement>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (reentry === a.draft.reentry) return onClose();
    setBusy(true);
    setFailure(undefined);
    const res = await save(reentry);
    setBusy(false);
    if (res.ok) return onClose();
    setFailure(res.failure);
  }

  return (
    <Dialog title="Settings" onClose={onClose} initialFocus={box}>
      <form className="stack" onSubmit={submit}>
        <label className="choice">
          <input ref={box} type="checkbox" checked={reentry} onChange={(e) => setReentry(e.target.checked)} />
          Contacts can go through this more than once
        </label>
        <p className="muted small">
          Off, a contact goes through it once, ever. On, a contact whose earlier way through has ended starts again the next
          time the trigger happens. A contact is never in it twice at once.
        </p>
        {a.status !== "draft" && <p className="muted small">Like any change, it reaches contacts once you publish it.</p>}
        <FailureNotice failure={failure} />
        <div className="modal-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="button primary" disabled={busy}>
            {busy ? "Saving…" : "Save"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/**
 * What a send step's email did, from its backing campaign's report: the
 * numbers a campaign's report shows, and clicks per link. Backing
 * campaigns have no page of their own, so it opens here.
 */
export function StepReportDialog({ name, step, onClose }: { name: string; step: StepReport; onClose: () => void }) {
  const r = step.report;
  if (!r) return null;
  const n = r.recipients;
  const tiles: [string, string][] = [
    ["Sent", n.toLocaleString()],
    ["Delivered", share(r.delivered, n)],
    ["Bounced", share(r.bounced, n)],
    ["Complaints", share(r.complaints, n)],
    ["Unsubscribes", share(r.unsubscribes, n)],
  ];
  if (r.opens && r.clicks) {
    tiles.push(["Opens", share(r.opens.unique, r.delivered)]);
    tiles.push(["Clicks", `${share(r.clicks.unique, r.delivered)} unique, ${r.clicks.total.toLocaleString()} total`]);
  }
  tiles.push(["Credits used", r.credits_used.toLocaleString()]);
  return (
    <Dialog title={`Report: ${name}`} onClose={onClose}>
      <div className="stack">
        <p className="muted small">
          Every copy this step sent, through each version of the automation. As of {formatDate(r.as_of)}.
        </p>
        <dl className="tiles" aria-label="Numbers">
          {tiles.map(([label, value]) => (
            <div key={label} className="tile">
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
        {r.opens && r.clicks ? (
          <p className="muted small">
            Opens and clicks are shares of the emails delivered. Opens can run high: some mail apps load the tracking image
            without anyone reading.
          </p>
        ) : (
          <p className="muted small">Opens and clicks weren't counted for this step.</p>
        )}
        {r.opens && r.clicks && r.links.length > 0 && (
          <ol className="link-clicks" aria-label="Clicks per link">
            {r.links.map((l) => (
              <li key={l.position}>
                <span className="link-url">
                  {l.position}. {l.url}
                  {l.varies && <span className="muted"> (differs per contact)</span>}
                </span>
                <span className="link-counts">
                  {l.unique_clicks.toLocaleString()} unique, {l.total_clicks.toLocaleString()} total
                </span>
              </li>
            ))}
          </ol>
        )}
      </div>
    </Dialog>
  );
}
