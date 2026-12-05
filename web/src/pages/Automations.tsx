import { useCallback, useRef, useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router";

import { useApi } from "../api/context";
import { attempt, type Failure } from "../api/result";
import type { components } from "../api/schema";
import { limitText, statusBadge, triggerChoices, triggerText, type TriggerType } from "../automations/automation";
import { Badge, FailureNotice, LoadFailed, Loading, PageHeader, useLoad } from "../components";
import { Dialog } from "../dialog";
import { useForms, type SignupForm } from "./Forms";
import { TagPicker, useTags, type Tag } from "./Tags";

type Page = components["schemas"]["AutomationList"];
type CreateRequest = components["schemas"]["CreateAutomationRequest"];

/**
 * The account's automations (MG-144), by name, with each one's trigger,
 * status and runs, and New automation, which asks for a name and a trigger
 * and opens the new automation. An account has at most automation_limit
 * (GET /v1/plan), so one page of 100 holds them all.
 */
export function Automations() {
  const api = useApi();
  const load = useCallback(() => attempt(() => api.GET("/v1/automations", { params: { query: { limit: 100 } } })), [api]);
  const { state, reload } = useLoad<Page>(load);
  const loadPlan = useCallback(() => attempt(() => api.GET("/v1/plan")), [api]);
  const plan = useLoad(loadPlan);
  const tags = useTags();
  const forms = useForms();
  const [creating, setCreating] = useState(false);

  const limit = plan.state.status === "ok" ? plan.state.data.automation_limit : undefined;
  const list = state.status === "ok" ? state.data.data : [];
  const full = state.status === "ok" && limit !== undefined && list.length >= limit;
  const tagList = tags.state.status === "ok" ? tags.state.data : [];
  const formList = forms.state.status === "ok" ? forms.state.data : [];

  const newButton = (
    <button type="button" className="button primary" onClick={() => setCreating(true)}>
      New automation
    </button>
  );

  return (
    <section className="page">
      <PageHeader
        title="Automations"
        about="Send emails on their own when someone signs up through a form, or a tag is added or removed."
      >
        {state.status === "ok" &&
          list.length > 0 &&
          (full && limit !== undefined ? (
            <p className="muted small limit-note" role="status">
              {limitText(list.length, limit)}
            </p>
          ) : (
            newButton
          ))}
      </PageHeader>

      {state.status === "loading" && <Loading />}
      {state.status === "failed" && <LoadFailed failure={state.failure} retry={reload} />}
      {state.status === "ok" &&
        (list.length === 0 ? (
          <div className="empty stack">
            <p>No automations yet. Make one to welcome new subscribers, or follow up when a tag is added.</p>
            {full && limit !== undefined ? <p role="status">{limitText(list.length, limit)}</p> : <div>{newButton}</div>}
          </div>
        ) : (
          <>
            <table className="table">
              <thead>
                <tr>
                  <th>Automation</th>
                  <th>Trigger</th>
                  <th>Status</th>
                  <th className="num">Started, last 30 days</th>
                  <th className="num">Completed</th>
                </tr>
              </thead>
              <tbody>
                {list.map((a) => (
                  <tr key={a.id}>
                    <td>
                      <Link to={`/automations/${a.id}`}>{a.name}</Link>
                    </td>
                    <td className="muted">{triggerText(a.draft.trigger, tagList, formList)}</td>
                    <td>
                      <Badge tone={statusBadge[a.status].tone}>{statusBadge[a.status].label}</Badge>
                    </td>
                    <td className="num">{a.summary.started_last_30_days.toLocaleString()}</td>
                    <td className="num">{a.summary.completed.toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {limit !== undefined && !full && <p className="muted small">{limitText(list.length, limit)}</p>}
          </>
        ))}

      {creating && (
        <NewAutomation
          tags={tagList}
          forms={formList}
          onTagCreated={(t) => tags.replace([...tagList, t].sort((a, b) => a.name.localeCompare(b.name)))}
          onClose={() => setCreating(false)}
        />
      )}
    </section>
  );
}

/** The trigger a new automation starts with: the API's body for it, or what's missing. */
export function triggerBody(type: TriggerType, tagId: string, formId: string): CreateRequest["trigger"] | "missing_tag" {
  if (type === "signed_up") return { type, form_id: formId || null };
  if (!tagId) return "missing_tag";
  return { type, tag_id: tagId };
}

/** Asks for a new automation's name and trigger, makes it, and opens it. */
function NewAutomation({
  tags,
  forms,
  onTagCreated,
  onClose,
}: {
  tags: Tag[];
  forms: SignupForm[];
  onTagCreated: (t: Tag) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const navigate = useNavigate();
  const nameRef = useRef<HTMLInputElement>(null);
  const [name, setName] = useState("");
  const [type, setType] = useState<TriggerType>("signed_up");
  const [tagId, setTagId] = useState("");
  const [formId, setFormId] = useState("");
  const [missingTag, setMissingTag] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();

  async function create(e: FormEvent) {
    e.preventDefault();
    const trigger = triggerBody(type, tagId, formId);
    if (trigger === "missing_tag") return setMissingTag(true);
    setBusy(true);
    setFailure(undefined);
    const res = await attempt(() => api.POST("/v1/automations", { body: { name: name.trim(), trigger, reentry: false } }));
    setBusy(false);
    if (!res.ok) return setFailure(res.failure);
    if (res.data) navigate(`/automations/${res.data.id}`);
  }

  return (
    <Dialog title="New automation" onClose={onClose} initialFocus={nameRef}>
      <form className="stack" aria-label="New automation" onSubmit={create}>
        <label className="field">
          <span>Name</span>
          <input
            ref={nameRef}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Welcome series"
            maxLength={100}
            autoComplete="off"
            required
          />
        </label>
        <fieldset className="choices">
          <legend>Trigger</legend>
          {triggerChoices.map((c) => (
            <label key={c.type} className="choice">
              <input
                type="radio"
                name="trigger"
                checked={type === c.type}
                onChange={() => {
                  setType(c.type);
                  setMissingTag(false);
                }}
              />
              <span>
                {c.label}
                <br />
                <small className="muted">{c.about}</small>
              </span>
            </label>
          ))}
        </fieldset>
        {type === "signed_up" ? (
          <label className="field">
            <span>Form</span>
            <select value={formId} onChange={(e) => setFormId(e.target.value)}>
              <option value="">Any form</option>
              {forms.map((f) => (
                <option key={f.id} value={f.id}>
                  {f.name}
                </option>
              ))}
            </select>
          </label>
        ) : (
          <div className="stack">
            <TagPicker
              label="Tag"
              tags={tags}
              value={tagId}
              onChange={(id) => {
                setTagId(id);
                setMissingTag(false);
              }}
              onCreated={onTagCreated}
            />
            {missingTag && (
              <p className="field-error" role="alert">
                Choose a tag, or add a new one.
              </p>
            )}
          </div>
        )}
        <FailureNotice failure={failure} />
        <div className="modal-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="button primary" disabled={busy}>
            {busy ? "Creating…" : "Create automation"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
