// The automation builder's settings panel (MG-146): the selected card's
// settings, on the right of the chart (a bottom sheet on phones), like the
// email designer's properties panel. Every change saves as it's made, through
// the page, which sends the draft's draft_version with it. What to fix shows
// at the top; Move up, Move down and Delete sit in the footer.
import { ArrowDown, ArrowUp, X } from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";

import { useApi } from "../api/context";
import { attempt, type Failure } from "../api/result";
import type { components } from "../api/schema";
import { FailureNotice } from "../components";
import type { EditorFrom } from "../designer/exit";
import type { SignupForm } from "../pages/Forms";
import { TagPicker, type Tag } from "../pages/Tags";
import { triggerChoices, type Automation, type Trigger, type TriggerType } from "./automation";
import {
  earlierSends,
  itemName,
  kindTitle,
  locate,
  moveDownPlace,
  moveUpPlace,
  problemText,
  waitMax,
  type Place,
} from "./edit";
import { stepPlace, type BranchStep, type Condition, type FlowItem, type FlowRefs, type Step } from "./flow";

export type EmailSummary = components["schemas"]["EmailSummary"];
type ContactField = components["schemas"]["ContactField"];
type SendStep = components["schemas"]["SendEmailStep"];
type WaitStep = components["schemas"]["WaitStep"];
type TagStep = components["schemas"]["TagStep"];
type Unit = WaitStep["unit"];

/** The account's lists the settings pick from. */
export type PanelLists = { tags: Tag[]; forms: SignupForm[]; fields: ContactField[]; emails: EmailSummary[] };

/** What the panel can change, each through the page's save queue. Each resolves true once saved. */
export type PanelActions = {
  saveStep: (id: string, fields: Record<string, unknown>) => Promise<boolean>;
  saveTrigger: (trigger: Trigger | null) => Promise<boolean>;
  move: (id: string, place: Place) => Promise<boolean>;
  remove: (id: string) => void;
  close: () => void;
  tagCreated: (tag: Tag) => void;
  emailCreated: (email: EmailSummary) => void;
};

type Props = {
  automation: Automation;
  item: FlowItem;
  refs: FlowRefs;
  lists: PanelLists;
  actions: PanelActions;
  /** Why the last change didn't save, if it didn't. */
  failure?: Failure;
};

/** The selected card's settings. Escape (or the close button) closes it, and the page puts focus back on the card. */
export function SettingsPanel({ automation, item, refs, lists, actions, failure }: Props) {
  const heading = useRef<HTMLHeadingElement>(null);
  const headingId = useId();
  const def = automation.draft;
  const loc = item === "trigger" ? null : locate(def, item);
  const problems = automation.problems.filter((p) => (item === "trigger" ? p.step_id === null : p.step_id === item));

  // Focus moves into the panel when it opens on a card, so its settings are next.
  useEffect(() => {
    heading.current?.focus();
  }, [item]);

  function onKeyDown(e: KeyboardEvent<HTMLElement>) {
    if (e.key !== "Escape") return;
    e.preventDefault();
    e.stopPropagation();
    actions.close();
  }

  if (item !== "trigger" && !loc) return null;
  const title = loc ? kindTitle[loc.step.type] : "Trigger";
  const place = loc ? stepPlace(loc.side, loc.index) : "Starts each run";

  return (
    <section className="flow-panel" aria-labelledby={headingId} onKeyDown={onKeyDown}>
      <div className="flow-panel-head">
        <div>
          <h2 id={headingId} ref={heading} tabIndex={-1}>
            {title}
          </h2>
          <p className="muted small">{place}</p>
        </div>
        <button type="button" className="icon-button" aria-label="Close settings" onClick={actions.close}>
          <X size={18} strokeWidth={1.75} aria-hidden="true" />
        </button>
      </div>
      {problems.length > 0 && (
        <div className="notice notice-error flow-fix">
          <p>
            <strong>To fix</strong>
          </p>
          {problems.map((p, i) => (
            <p key={i}>{problemText(p)}</p>
          ))}
        </div>
      )}
      {automation.status !== "draft" && (
        <p className="muted small">Changes save to a draft. Contacts in the automation keep the published version until the changes are published.</p>
      )}
      <form className="stack" aria-label={`${title} settings`} onSubmit={(e) => e.preventDefault()}>
        {loc ? (
          <StepSettings step={loc.step} automation={automation} lists={lists} actions={actions} refs={refs} />
        ) : (
          <TriggerSettings trigger={def.trigger} lists={lists} actions={actions} />
        )}
      </form>
      <FailureNotice failure={failure} />
      {loc && (
        <StepFooter
          step={loc.step}
          name={itemName(def, loc.step.id, refs, automation.problems)}
          up={moveUpPlace(loc)}
          down={moveDownPlace(loc)}
          actions={actions}
        />
      )}
    </section>
  );
}

function StepFooter({
  step,
  name,
  up,
  down,
  actions,
}: {
  step: Step;
  name: string;
  up: Place | null;
  down: Place | null;
  actions: PanelActions;
}) {
  // Move buttons that can't move are aria-disabled rather than disabled, so
  // focus stays on one that just moved its step to the end of its path.
  return (
    <div className="flow-panel-foot" role="group" aria-label={`Move or delete ${name}`}>
      <button
        type="button"
        className="button small"
        aria-disabled={!up || undefined}
        onClick={() => up && void actions.move(step.id, up)}
      >
        <ArrowUp size={14} strokeWidth={1.75} aria-hidden="true" />
        Move up
      </button>
      <button
        type="button"
        className="button small"
        aria-disabled={!down || undefined}
        onClick={() => down && void actions.move(step.id, down)}
      >
        <ArrowDown size={14} strokeWidth={1.75} aria-hidden="true" />
        Move down
      </button>
      <button type="button" className="button small danger" onClick={() => actions.remove(step.id)}>
        Delete
      </button>
    </div>
  );
}

function StepSettings({
  step,
  automation,
  lists,
  actions,
  refs,
}: {
  step: Step;
  automation: Automation;
  lists: PanelLists;
  actions: PanelActions;
  refs: FlowRefs;
}) {
  switch (step.type) {
    case "send_email":
      return <SendSettings step={step} automationId={automation.id} emails={lists.emails} actions={actions} />;
    case "wait":
      return <WaitSettings step={step} actions={actions} />;
    case "add_tag":
    case "remove_tag":
      return <TagSettings step={step} tags={lists.tags} actions={actions} />;
    case "branch":
      return <BranchSettings step={step} automation={automation} lists={lists} actions={actions} refs={refs} />;
  }
}

/**
 * Calls save with the newest value a moment after the last change, and at
 * once when flushed (on blur) or when the panel closes, so typing doesn't
 * save every key.
 */
function useDebouncedSave<T>(save: (value: T) => void, ms = 400) {
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const pending = useRef<{ value: T } | null>(null);
  const latest = useRef(save);
  useEffect(() => {
    latest.current = save;
  });
  const flush = useCallback(() => {
    clearTimeout(timer.current);
    const p = pending.current;
    pending.current = null;
    if (p) latest.current(p.value);
  }, []);
  const schedule = useCallback(
    (value: T) => {
      pending.current = { value };
      clearTimeout(timer.current);
      timer.current = setTimeout(flush, ms);
    },
    [flush, ms],
  );
  const cancel = useCallback(() => {
    clearTimeout(timer.current);
    pending.current = null;
  }, []);
  useEffect(() => flush, [flush]);
  return { schedule, flush, cancel };
}

/** A send step: its email (with a preview and its subject), New email, and tracking. */
function SendSettings({
  step,
  automationId,
  emails,
  actions,
}: {
  step: SendStep;
  automationId: string;
  emails: EmailSummary[];
  actions: PanelActions;
}) {
  const api = useApi();
  const navigate = useNavigate();
  const [making, setMaking] = useState(false);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const email = emails.find((e) => e.id === step.email_id);
  // The editor's "Save and exit" comes back here, with this step open.
  const from: EditorFrom = { from: `/automations/${automationId}?step=${step.id}` };

  async function create() {
    if (!name.trim() || busy) return;
    setBusy(true);
    setFailure(undefined);
    const res = await attempt(() => api.POST("/v1/emails", { body: { name: name.trim(), kind: "blocks" } }));
    if (!res.ok || !res.data) {
      setBusy(false);
      if (!res.ok) setFailure(res.failure);
      return;
    }
    const made = res.data;
    const settings = (made.document as { settings?: { subject?: string } }).settings;
    actions.emailCreated({
      id: made.id,
      name: made.name,
      kind: made.kind,
      version: made.version,
      subject: settings?.subject ?? "",
      block_count: 0,
      created_at: made.created_at,
      updated_at: made.updated_at,
    });
    const saved = await actions.saveStep(step.id, { email_id: made.id });
    setBusy(false);
    if (saved) void navigate(`/emails/${made.id}`, { state: from });
  }

  return (
    <>
      <label className="field">
        <span>Email</span>
        <select value={email ? email.id : (step.email_id ?? "")} onChange={(e) => void actions.saveStep(step.id, { email_id: e.target.value || null })}>
          <option value="">Choose an email</option>
          {step.email_id && !email && <option value={step.email_id}>An email that isn't in your list</option>}
          {emails.map((e) => (
            <option key={e.id} value={e.id}>
              {e.name}
            </option>
          ))}
        </select>
      </label>
      {email && (
        <div className="flow-email">
          <Thumbnail email={email} />
          <div className="flow-email-words">
            <p className="small">
              <span className="muted">Subject</span>
              <br />
              {email.subject ? <span>{email.subject}</span> : <span className="muted">No subject yet</span>}
            </p>
            <Link to={`/emails/${email.id}`} state={from} className="small">
              Edit email
            </Link>
          </div>
        </div>
      )}
      {making ? (
        <div className="row-form">
          <label className="field grow">
            <span>New email name</span>
            <input
              value={name}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  void create();
                }
              }}
              maxLength={200}
              autoComplete="off"
              placeholder="Welcome"
            />
          </label>
          <button type="button" className="button" disabled={busy || !name.trim()} onClick={() => void create()}>
            {busy ? "Creating…" : "Create and design"}
          </button>
        </div>
      ) : (
        <div>
          <button type="button" className="button small" onClick={() => setMaking(true)}>
            New email
          </button>
        </div>
      )}
      <FailureNotice failure={failure} />
      <label className="check">
        <input
          type="checkbox"
          role="switch"
          checked={step.tracking}
          onChange={(e) => void actions.saveStep(step.id, { tracking: e.target.checked })}
        />
        <span>
          Count opens and clicks
          <small className="muted"> Needed for an if/else that checks whether this email was opened or clicked.</small>
        </span>
      </label>
    </>
  );
}

/** The email as the server renders it, small, in a frame that runs no scripts. Nothing shows if it can't load. */
function Thumbnail({ email }: { email: EmailSummary }) {
  const api = useApi();
  const [html, setHtml] = useState<string | null>(null);
  useEffect(() => {
    let current = true;
    void attempt(() =>
      api.GET("/v1/emails/{email_id}/preview", { params: { path: { email_id: email.id }, query: { width: "desktop" } }, parseAs: "text" }),
    ).then((res) => {
      if (current) setHtml(res.ok && typeof res.data === "string" ? res.data : null);
    });
    return () => {
      current = false;
    };
  }, [api, email.id, email.version]);
  if (html === null) return <div className="flow-thumb" />;
  // Inert: a picture of the email, so its links are never tab stops.
  return (
    <div className="flow-thumb" inert>
      <iframe title={`Preview of ${email.name}`} sandbox="" srcDoc={html} />
    </div>
  );
}

const units: { value: Unit; label: string }[] = [
  { value: "minutes", label: "Minutes" },
  { value: "hours", label: "Hours" },
  { value: "days", label: "Days" },
];

/** A wait: an amount and a unit, 1 minute to 365 days. */
function WaitSettings({ step, actions }: { step: WaitStep; actions: PanelActions }) {
  const [amount, setAmount] = useState(step.amount === null ? "" : String(step.amount));
  const [unit, setUnit] = useState<Unit>(step.unit);
  const debounced = useDebouncedSave((v: { amount: number; unit: Unit }) => void actions.saveStep(step.id, v));
  const n = Number(amount);
  const valid = /^\d+$/.test(amount.trim()) && n >= 1 && n <= waitMax[unit];
  const errorId = useId();

  function change(nextAmount: string, nextUnit: Unit) {
    setAmount(nextAmount);
    setUnit(nextUnit);
    const v = Number(nextAmount);
    if (/^\d+$/.test(nextAmount.trim()) && v >= 1 && v <= waitMax[nextUnit]) debounced.schedule({ amount: v, unit: nextUnit });
    else debounced.cancel();
  }

  return (
    <>
      <div className="row-form flow-wait">
        <label className="field">
          <span>Wait for</span>
          <input
            type="number"
            inputMode="numeric"
            min={1}
            max={waitMax[unit]}
            step={1}
            value={amount}
            aria-invalid={!valid || undefined}
            aria-describedby={valid ? undefined : errorId}
            onChange={(e) => change(e.target.value, unit)}
            onBlur={debounced.flush}
          />
        </label>
        <label className="field">
          <span>Unit</span>
          <select
            value={unit}
            onChange={(e) => {
              change(amount, e.target.value as Unit);
              debounced.flush();
            }}
          >
            {units.map((u) => (
              <option key={u.value} value={u.value}>
                {u.label}
              </option>
            ))}
          </select>
        </label>
      </div>
      {!valid && (
        <p id={errorId} className="field-error">
          Enter a whole number from 1 to {waitMax[unit].toLocaleString()} {unit}. A wait is at most 365 days.
        </p>
      )}
    </>
  );
}

/** Add or remove tag: the tag, picked or made here. */
function TagSettings({ step, tags, actions }: { step: TagStep; tags: Tag[]; actions: PanelActions }) {
  return (
    <TagPicker
      label={step.type === "add_tag" ? "Tag to add" : "Tag to remove"}
      tags={tags}
      value={step.tag_id && tags.some((t) => t.id === step.tag_id) ? step.tag_id : ""}
      onChange={(id) => void actions.saveStep(step.id, { tag_id: id || null })}
      onCreated={actions.tagCreated}
    />
  );
}

type ConditionType = Condition["type"];

/** The if/else's choices, as the middle of "Contacts go down the Yes path when they …". */
const conditionChoices: { type: ConditionType; label: string }[] = [
  { type: "has_tag", label: "have the tag" },
  { type: "field_set", label: "have a value in the field" },
  { type: "field_empty", label: "have no value in the field" },
  { type: "field_equals", label: "have the field set to" },
  { type: "opened", label: "opened the email of" },
  { type: "clicked", label: "clicked a link in the email of" },
];

/**
 * The condition a new choice starts with, keeping what still fits from the
 * one before (the tag, the field, the send step) and, for opened or
 * clicked, the nearest earlier send step.
 */
export function conditionFor(type: ConditionType, before: Condition | null, sends: Step[]): Condition {
  const tagId = before?.type === "has_tag" ? before.tag_id : null;
  const fieldId = before && "field_id" in before ? before.field_id : null;
  const stepId = before && (before.type === "opened" || before.type === "clicked") ? before.step_id : (sends[sends.length - 1]?.id ?? null);
  switch (type) {
    case "has_tag":
      return { type, tag_id: tagId };
    case "field_set":
    case "field_empty":
      return { type, field_id: fieldId };
    case "field_equals":
      return { type, field_id: fieldId, value: before?.type === "field_equals" ? before.value : null };
    case "opened":
    case "clicked":
      return { type, step_id: stepId };
  }
}

/** If/else: the condition as a sentence of pickers. */
function BranchSettings({
  step,
  automation,
  lists,
  actions,
  refs,
}: {
  step: BranchStep;
  automation: Automation;
  lists: PanelLists;
  actions: PanelActions;
  refs: FlowRefs;
}) {
  const c = step.condition;
  const sends = earlierSends(automation.draft, step.id);
  const save = (condition: Condition | null) => void actions.saveStep(step.id, { condition });
  const [value, setValue] = useState(c?.type === "field_equals" ? (c.value ?? "") : "");
  const debounced = useDebouncedSave((v: string) => {
    if (c?.type === "field_equals") save({ ...c, value: v.trim() === "" ? null : v.trim() });
  });

  let target: ReactNode = null;
  if (c?.type === "has_tag") {
    target = (
      <TagPicker
        label="Tag"
        tags={lists.tags}
        value={c.tag_id && lists.tags.some((t) => t.id === c.tag_id) ? c.tag_id : ""}
        onChange={(id) => save({ ...c, tag_id: id || null })}
        onCreated={actions.tagCreated}
      />
    );
  } else if (c?.type === "field_set" || c?.type === "field_empty" || c?.type === "field_equals") {
    target = (
      <>
        {lists.fields.length === 0 ? (
          <p className="muted small">
            You have no contact fields yet. Add one on the <Link to="/fields">Fields page</Link>.
          </p>
        ) : (
          <label className="field">
            <span>Field</span>
            <select value={c.field_id ?? ""} onChange={(e) => save({ ...c, field_id: e.target.value || null })}>
              <option value="">Choose a field</option>
              {c.field_id && !lists.fields.some((f) => f.id === c.field_id) && <option value={c.field_id}>A deleted field</option>}
              {lists.fields.map((f) => (
                <option key={f.id} value={f.id}>
                  {f.name}
                </option>
              ))}
            </select>
          </label>
        )}
        {c.type === "field_equals" && (
          <label className="field">
            <span>Value (case and spaces at the ends don't matter)</span>
            <input
              value={value}
              maxLength={500}
              autoComplete="off"
              onChange={(e) => {
                setValue(e.target.value);
                debounced.schedule(e.target.value);
              }}
              onBlur={debounced.flush}
            />
          </label>
        )}
      </>
    );
  } else if (c?.type === "opened" || c?.type === "clicked") {
    target =
      sends.length === 0 && !c.step_id ? (
        <p className="muted small">Add a send step before this if/else on its path first; it checks an email sent earlier.</p>
      ) : (
        <label className="field">
          <span>Send step</span>
          <select value={c.step_id ?? ""} onChange={(e) => save({ ...c, step_id: e.target.value || null })}>
            <option value="">Choose a send step</option>
            {c.step_id && !sends.some((s) => s.id === c.step_id) && <option value={c.step_id}>A step that isn't earlier on this path</option>}
            {sends.map((s) => (
              <option key={s.id} value={s.id}>
                {itemName(automation.draft, s.id, refs, automation.problems)}
              </option>
            ))}
          </select>
        </label>
      );
  }

  return (
    <>
      <label className="field">
        <span>Contacts go down the Yes path when they</span>
        <select
          value={c?.type ?? ""}
          onChange={(e) => {
            const type = e.target.value as ConditionType | "";
            debounced.cancel();
            setValue("");
            save(type === "" ? null : conditionFor(type, c, sends));
          }}
        >
          <option value="">Choose what to check</option>
          {conditionChoices.map((o) => (
            <option key={o.type} value={o.type}>
              {o.label}
            </option>
          ))}
        </select>
      </label>
      {target}
      <p className="muted small">Everyone else goes down the No path.</p>
    </>
  );
}

/** The trigger: what starts a run, and its form or tag. */
function TriggerSettings({ trigger, lists, actions }: { trigger: Trigger | null; lists: PanelLists; actions: PanelActions }) {
  function choose(type: TriggerType) {
    if (type === trigger?.type) return;
    if (type === "signed_up") return void actions.saveTrigger({ type, form_id: null });
    // Switching between added and removed keeps the tag.
    const tagId = trigger && trigger.type !== "signed_up" ? trigger.tag_id : null;
    void actions.saveTrigger({ type, tag_id: tagId });
  }
  return (
    <>
      <fieldset className="choices">
        <legend>What starts it</legend>
        {triggerChoices.map((c) => (
          <label key={c.type} className="choice">
            <input type="radio" name="trigger" checked={trigger?.type === c.type} onChange={() => choose(c.type)} />
            <span>
              {c.label}
              <br />
              <small className="muted">{c.about}</small>
            </span>
          </label>
        ))}
      </fieldset>
      {trigger?.type === "signed_up" && (
        <label className="field">
          <span>Form</span>
          <select value={trigger.form_id ?? ""} onChange={(e) => void actions.saveTrigger({ type: "signed_up", form_id: e.target.value || null })}>
            <option value="">Any form</option>
            {trigger.form_id && !lists.forms.some((f) => f.id === trigger.form_id) && <option value={trigger.form_id}>A deleted form</option>}
            {lists.forms.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </label>
      )}
      {trigger && trigger.type !== "signed_up" && (
        <TagPicker
          label="Tag"
          tags={lists.tags}
          value={trigger.tag_id && lists.tags.some((t) => t.id === trigger.tag_id) ? trigger.tag_id : ""}
          onChange={(id) => void actions.saveTrigger({ type: trigger.type, tag_id: id || null })}
          onCreated={actions.tagCreated}
        />
      )}
    </>
  );
}
