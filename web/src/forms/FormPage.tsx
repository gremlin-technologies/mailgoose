// One signup form's page: its signup and confirmation counts (FRM-6), what
// stops it taking signups, a preview of the saved form and its embed code to
// copy (FRM-2), its own page's link to share with its on/off switch and how
// many signed up there (MG-155; its switch updates the whole page, MG-158),
// and deleting it. Its layout and settings are edited in the
// form builder (MG-152, Builder.tsx), which "Edit form" opens; an image
// without alt text is a warning here, as in emails (MG-153).
import { useCallback, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";

import { useApi } from "../api/context";
import { webWords } from "../api/hints";
import { attempt, type Failure } from "../api/result";
import type { components } from "../api/schema";
import { Badge, CopyButton, FailureNotice, LoadFailed, Loading, PageHeader, useLoad } from "../components";
import { lacksAlt, missingAltOnForm } from "./blocks";

type Form = components["schemas"]["Form"];
type Embed = components["schemas"]["FormEmbed"];

export function FormPage() {
  const api = useApi();
  const { id = "" } = useParams();
  const load = useCallback(() => attempt(() => api.GET("/v1/forms/{form_id}", { params: { path: { form_id: id } } })), [api, id]);
  const { state, reload, replace } = useLoad<Form>(load);

  if (state.status === "loading") return <Loading />;
  if (state.status === "failed") {
    return (
      <section className="page">
        <p className="crumb">
          <Link to="/forms">Signup forms</Link>
        </p>
        <PageHeader title="Signup form" />
        <LoadFailed failure={state.failure} retry={reload} />
      </section>
    );
  }
  const f = state.data;

  return (
    <section className="page">
      <p className="crumb">
        <Link to="/forms">Signup forms</Link>
      </p>
      <PageHeader title={f.name}>
        {f.draft && <Badge tone="warn">Draft</Badge>}
        {f.double_opt_in ? <Badge tone="good">Confirm by email</Badge> : <Badge tone="neutral">No confirmation</Badge>}
        <Link to={`/forms/${f.id}/edit`} className="button primary">
          Edit form
        </Link>
      </PageHeader>
      <dl className="tiles" aria-label="Counts">
        <div className="tile">
          <dt>Signups</dt>
          <dd>{f.signups.toLocaleString()}</dd>
        </div>
        <div className="tile">
          <dt>Confirmed</dt>
          <dd>{f.confirmations.toLocaleString()}</dd>
        </div>
        {(f.hosted || f.hosted_signups > 0) && (
          <div className="tile">
            <dt>Through its page</dt>
            <dd>{f.hosted_signups.toLocaleString()}</dd>
          </div>
        )}
      </dl>
      {f.problems && f.problems.length > 0 && (
        <div className="notice notice-warn" role="status">
          {f.problems.map((p) => {
            // The API's hint names CLI commands; the web app words its own (MG-121).
            const w = webWords(p.code, p.message, p.hint ?? "");
            return (
              <p key={p.code}>
                {w.message} {w.hint && <span className="hint">{w.hint}</span>}
              </p>
            );
          })}
        </div>
      )}
      {lacksAlt(f.blocks) && (
        <div className="notice notice-warn" role="status">
          <p>
            {missingAltOnForm} <span className="hint">Press Edit form, select the image and give it alt text.</span>
          </p>
        </div>
      )}
      <EmbedPanel form={f} saved={replace} />
      <DeleteForm form={f} />
    </section>
  );
}

/**
 * The saved form as it looks on a site, its code to copy, and its own page's
 * link. saved takes the form a change here returned, so the whole page shows it.
 */
function EmbedPanel({ form, saved }: { form: Form; saved: (f: Form) => void }) {
  const formId = form.id;
  const api = useApi();
  const load = useCallback(() => attempt(() => api.GET("/v1/forms/{form_id}/embed", { params: { path: { form_id: formId } } })), [api, formId]);
  const { state, reload } = useLoad<Embed>(load);
  if (state.status === "loading") return <Loading />;
  if (state.status === "failed") return <LoadFailed failure={state.failure} retry={reload} />;
  const e = state.data;
  return (
    <div className="stack embed-panel">
      <section className="panel stack" aria-label="Preview">
        <h2>Preview</h2>
        <p className="muted small">The saved form. On your site it takes your page's fonts. Nothing is sent from here.</p>
        <iframe title="Form preview" sandbox="" srcDoc={e.html} className="form-preview" />
      </section>
      <section className="panel stack" aria-label="Embed code">
        <h2>Put it on your site</h2>
        <p className="muted small">Paste this where the form should go. It works without JavaScript.</p>
        <div className="code-copy">
          <textarea readOnly rows={6} value={e.html} aria-label="Form HTML" className="code" />
          <CopyButton value={e.html} label="form HTML" />
        </div>
        <p className="muted small">
          Optional: paste this after it to show the message in the page instead of on a new one.
        </p>
        <div className="code-copy">
          <textarea readOnly rows={3} value={e.script} aria-label="Script" className="code" />
          <CopyButton value={e.script} label="script" />
        </div>
      </section>
      <SharePanel form={form} saved={saved} />
    </div>
  );
}

/**
 * The form's own page (MG-155): its link to copy or open, and the switch
 * that turns it on or off. The switch saves at once, and the saved form goes
 * to the page, so its counts follow the switch too (MG-158).
 */
function SharePanel({ form: f, saved }: { form: Form; saved: (f: Form) => void }) {
  const api = useApi();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();

  async function turn(on: boolean) {
    setBusy(true);
    setFailure(undefined);
    const res = await attempt(() => api.PATCH("/v1/forms/{form_id}", { params: { path: { form_id: f.id } }, body: { hosted: on } }));
    setBusy(false);
    if (!res.ok) return setFailure(res.failure);
    // The update's answer has no problems (only reading a form adds them),
    // and turning the page on or off doesn't change them: keep the loaded ones.
    if (res.data) saved({ ...res.data, problems: f.problems });
  }

  return (
    <section className="panel stack" aria-label="Share a link">
      <h2>Share a link</h2>
      <p className="muted small">
        The form on a page of its own, for a social profile, a QR code or an email: no site needed. It always shows the saved form.
      </p>
      <label className="check">
        <input type="checkbox" role="switch" checked={f.hosted} disabled={busy} onChange={(e) => void turn(e.target.checked)} />
        <span>
          Page on
          <small className="muted"> Turned off, the link shows nothing. The form on your site keeps working either way.</small>
        </span>
      </label>
      {f.hosted_url ? (
        <div className="link-copy">
          <input readOnly value={f.hosted_url} aria-label="Page link" className="code" onFocus={(e) => e.target.select()} />
          <div className="row">
            <CopyButton value={f.hosted_url} label="page link" />
            <a className="button small" href={f.hosted_url} target="_blank" rel="noreferrer" aria-label="Open the page">
              Open
            </a>
          </div>
        </div>
      ) : (
        <p className="muted small">The page is off.</p>
      )}
      <p className="muted small">The page title is in the form's settings: press Edit form.</p>
      <FailureNotice failure={failure} />
    </section>
  );
}

function DeleteForm({ form: f }: { form: Form }) {
  const api = useApi();
  const navigate = useNavigate();
  const [confirm, setConfirm] = useState(false);
  const [failure, setFailure] = useState<Failure>();

  async function remove() {
    setFailure(undefined);
    const res = await attempt(() => api.DELETE("/v1/forms/{form_id}", { params: { path: { form_id: f.id } } }));
    if (!res.ok) return setFailure(res.failure);
    navigate("/forms");
  }

  return (
    <div className="panel danger-zone">
      <h2>Delete this form</h2>
      <p className="muted">Its code stops taking signups. Contacts who signed up with it stay.</p>
      {confirm ? (
        <div className="row">
          <button type="button" className="button danger" onClick={() => void remove()}>
            Delete {f.name}
          </button>
          <button type="button" className="button" onClick={() => setConfirm(false)}>
            Cancel
          </button>
        </div>
      ) : (
        <div>
          <button type="button" className="button" onClick={() => setConfirm(true)}>
            Delete form
          </button>
        </div>
      )}
      <FailureNotice failure={failure} />
    </div>
  );
}
