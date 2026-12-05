// The steps before a launch: check the email, send a test, and launch from
// a summary the person confirms (CAM-2 to CAM-4, DES-12).
import { useCallback, useId, useState, type FormEvent } from "react";
import { Link, useLocation } from "react-router";

import { useApi } from "../api/context";
import { webWords } from "../api/hints";
import { attempt, type Failure } from "../api/result";
import type { components } from "../api/schema";
import { UpgradeButton } from "../billing/upgrade";
import { FailureNotice, formatDate, useLoad } from "../components";
import type { EditorFrom } from "../designer/exit";
import { useSession } from "../session";
import { plural, type Campaign } from "./campaign";

type Check = components["schemas"]["EmailCheck"];
type CheckIssue = { code: string; message: string; path?: string; line?: number; url?: string };
type Problem = {
  code: string;
  message: string;
  hint: string;
  /** unverified_from's From, and whether shared sending is on (MG-100). */
  unverified?: { from: string; shared: boolean };
};
type Address = { name: string; email: string };

export type Summary = {
  subject: string;
  from: Address;
  reply_to: Address[];
  recipient_count: number;
  send_at: string | null;
  credits: number;
  balance: number;
  warnings: CheckIssue[];
  /** True when it goes from mailgoose's shared domain (MG-85); sender is then the person's own address. */
  shared_domain: boolean;
  sender: string | null;
  /** True when no From was set, so it goes as the owner's sign-in address (sender) by default (MG-108). */
  default_from: boolean;
};

export type Confirmation = { summary: Summary; code: string; expires_at: string };

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;
const isAddress = (v: unknown): v is Address => isObject(v) && typeof v.email === "string" && typeof v.name === "string";
const isIssue = (v: unknown): v is CheckIssue => isObject(v) && typeof v.code === "string" && typeof v.message === "string";

/** The problems a not_ready answer lists, skipping any it can't read. */
export function problemsOf(failure: Failure | undefined): Problem[] {
  const list = failure?.details?.problems;
  if (!Array.isArray(list)) return [];
  return list
    .filter((p): p is Record<string, unknown> => isObject(p) && typeof p.message === "string")
    .map((p) => {
      const code = String(p.code ?? "");
      // Each problem's hint is worded for the web app too (MG-121).
      const problem: Problem = { code, ...webWords(code, p.message as string, typeof p.hint === "string" ? p.hint : "") };
      if (problem.code === "unverified_from" && typeof p.from_email === "string" && typeof p.shared_sending === "boolean") {
        problem.unverified = { from: p.from_email, shared: p.shared_sending };
      }
      return problem;
    });
}

/**
 * The web app's own words for unverified_from (MG-100): where to fix it
 * here, not the CLI commands the API's hint names. With shared sending on,
 * the sign-in address sends as it is, and a sender address can be confirmed;
 * otherwise only a verified domain sends.
 */
function UnverifiedFrom({ from, shared }: { from: string; shared: boolean }) {
  const { state } = useSession();
  const owner = state.status === "signed-in" ? state.session.user.email : undefined;
  if (!shared) {
    return (
      <>
        {from} isn't on a verified domain of this account.{" "}
        <span className="hint">
          Verify its domain on <Link to="/domains">Domains</Link>, or send from an address on one.
        </span>
      </>
    );
  }
  return (
    <>
      {from} isn't on a verified domain of this account, or one of its sender addresses.{" "}
      <span className="hint">
        Send from your sign-in address{owner ? `, ${owner},` : ","} which works as it is, or confirm {from} on{" "}
        <Link to="/sender-addresses">Sender addresses</Link>. Your own <Link to="/domains">domain</Link> is better for
        deliverability.
      </span>
    </>
  );
}

/** The launch summary and code in a confirmation_required answer; undefined if it isn't one. */
export function confirmationOf(failure: Failure): Confirmation | undefined {
  const d = failure.details;
  if (failure.code !== "confirmation_required" || !d || !isObject(d.summary)) return undefined;
  const s = d.summary;
  if (typeof d.code !== "string" || typeof d.expires_at !== "string") return undefined;
  if (typeof s.subject !== "string" || !isAddress(s.from) || typeof s.recipient_count !== "number") return undefined;
  if (typeof s.credits !== "number" || typeof s.balance !== "number") return undefined;
  return {
    code: d.code,
    expires_at: d.expires_at,
    summary: {
      subject: s.subject,
      from: s.from,
      reply_to: Array.isArray(s.reply_to) ? s.reply_to.filter(isAddress) : [],
      recipient_count: s.recipient_count,
      send_at: typeof s.send_at === "string" ? s.send_at : null,
      credits: s.credits,
      balance: s.balance,
      warnings: Array.isArray(s.warnings) ? s.warnings.filter(isIssue) : [],
      shared_domain: s.shared_domain === true,
      sender: typeof s.sender === "string" ? s.sender : null,
      default_from: s.default_from === true,
    },
  };
}

function address(a: Address): string {
  return a.name ? `${a.name} <${a.email}>` : a.email;
}

/**
 * Says a test or launch goes from mailgoose's shared domain because the
 * account has no domain of its own, and points to adding one (MG-85). With
 * defaultFrom, the owner's sign-in address, it also says no From was set
 * (MG-108).
 */
export function SharedDomainNudge({ from, replyTo, defaultFrom }: { from: Address; replyTo: Address[]; defaultFrom?: string }) {
  const replies = replyTo.length ? replyTo.map((a) => a.email).join(", ") : "you";
  return (
    <p className="notice" role="note">
      {defaultFrom && (
        <>
          No From is set on the email or in <Link to="/settings">Settings</Link>, so it goes as your sign-in address,{" "}
          {defaultFrom}.{" "}
        </>
      )}
      Sending from {from.email}, mailgoose's shared domain, with replies to {replies}.{" "}
      <Link to="/domains">Add your own domain</Link> for better deliverability and trust.
    </p>
  );
}

/**
 * What stops a test or a launch, each with what to do about it. With
 * onSendTest, an untested campaign's problem offers a Send test button beside
 * it.
 */
export function Problems({ failure, onSendTest, testing }: { failure: Failure; onSendTest?: () => void; testing?: boolean }) {
  const problems = problemsOf(failure);
  if (problems.length === 0) return <FailureNotice failure={failure} />;
  return (
    <div className="notice notice-error" role="alert">
      <p>{failure.message}</p>
      <ul className="problems-list">
        {problems.map((p, i) => (
          <li key={i}>
            {p.unverified ? (
              <UnverifiedFrom from={p.unverified.from} shared={p.unverified.shared} />
            ) : (
              <>
                {p.message}
                {p.hint && <span className="hint"> {p.hint}</span>}
                {p.code === "over_contact_limit" && (
                  <>
                    {" "}
                    <UpgradeButton reason="You have more contacts than the free plan sends to, so this campaign can't launch yet." />
                  </>
                )}
                {p.code === "untested" && onSendTest && (
                  <>
                    {" "}
                    <button type="button" className="button" onClick={onSendTest} disabled={testing}>
                      {testing ? "Sending…" : "Send test"}
                    </button>
                  </>
                )}
              </>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

function issueWhere(i: CheckIssue): string {
  if (i.line) return `Line ${i.line}: `;
  if (i.url) return `${i.url}: `;
  return "";
}

function IssueList({ issues, kind }: { issues: CheckIssue[]; kind: "error" | "warning" }) {
  if (issues.length === 0) return null;
  return (
    <ul className={`issues issues-${kind}`} aria-label={kind === "error" ? "Errors" : "Warnings"}>
      {issues.map((i, n) => (
        <li key={n}>
          {issueWhere(i)}
          {i.message}
        </li>
      ))}
    </ul>
  );
}

/** Runs the email check (DES-12): errors stop a launch, warnings don't. */
export function CheckStep({ emailId }: { emailId: string | null }) {
  const api = useApi();
  const [result, setResult] = useState<Check>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  // The editor's "Save and exit" comes back here.
  const from: EditorFrom = { from: useLocation().pathname };

  async function check() {
    if (!emailId) return;
    setBusy(true);
    setFailure(undefined);
    const res = await attempt(() => api.POST("/v1/emails/{email_id}/check", { params: { path: { email_id: emailId } } }));
    setBusy(false);
    if (!res.ok) return setFailure(res.failure);
    setResult(res.data);
  }

  return (
    <li className="step">
      <h3>Check the email</h3>
      <p className="muted">Looks for a missing subject or unsubscribe link, broken links, images without alt text and more.</p>
      <div className="row">
        <button type="button" className="button" onClick={() => void check()} disabled={busy || !emailId}>
          {busy ? "Checking…" : "Check email"}
        </button>
        {emailId && result && !result.ok && (
          <Link to={`/emails/${emailId}`} state={from}>
            Fix it in the editor
          </Link>
        )}
      </div>
      <FailureNotice failure={failure} />
      {result && (
        <div className="check-result" role="region" aria-label="Email check">
          {result.errors.length === 0 && result.warnings.length === 0 ? (
            <p className="good">No problems found.</p>
          ) : (
            <p>
              {result.errors.length > 0
                ? `${plural(result.errors.length, "error")} to fix before you can launch.`
                : "It can be sent. These are worth a look:"}
            </p>
          )}
          <IssueList issues={result.errors} kind="error" />
          <IssueList issues={result.warnings} kind="warning" />
        </div>
      )}
    </li>
  );
}

/**
 * Where a campaign's test stands (CAM-2, CAM-3): done when the last test was
 * made from the campaign and its email as they are now, as the launch checks
 * (TestedAsIs). emailVersion is undefined while the email hasn't loaded;
 * only the campaign's version is compared then.
 */
function testState(campaign: Campaign, emailVersion?: number): "none" | "done" | "campaign_changed" | "email_changed" {
  const t = campaign.last_test;
  if (!t) return "none";
  if (t.version !== campaign.version) return "campaign_changed";
  if (emailVersion !== undefined && t.email_version !== emailVersion) return "email_changed";
  return "done";
}

/**
 * Sends a test to the account owner, or to up to 5 addresses (CAM-2): on
 * the account's verified domains, or in test mode its confirmed test
 * addresses (MG-80). The test itself is required: launch refuses
 * `untested` until one went out of the campaign as it is now (MG-157).
 */
export function TestStep({ campaign, onSent }: { campaign: Campaign; onSent: (c: Campaign) => void }) {
  const api = useApi();
  const { state: session } = useSession();
  const helpId = useId();
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const [sent, setSent] = useState<string>();
  const [shared, setShared] = useState<{ from: Address; replyTo: Address[]; defaultFrom?: string }>();
  const emailId = campaign.email_id;
  const loadEmail = useCallback(
    () =>
      emailId
        ? attempt(() => api.GET("/v1/emails/{email_id}", { params: { path: { email_id: emailId } } }))
        : Promise.resolve({ ok: true as const, data: undefined }),
    [api, emailId],
  );
  const { state: email } = useLoad(loadEmail);
  const emailVersion = email.status === "ok" && typeof email.data.version === "number" ? email.data.version : undefined;
  const t = campaign.last_test;
  const state = testState(campaign, emailVersion);
  const owner = session.status === "signed-in" ? session.session.user.email : undefined;
  const testMode = session.status === "signed-in" && session.session.account.sending_mode === "test";

  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setFailure(undefined);
    setSent(undefined);
    setShared(undefined);
    const list = to.split(/[\s,;]+/).filter(Boolean);
    const res = await attempt(() =>
      api.POST("/v1/campaigns/{campaign_id}/test", {
        params: { path: { campaign_id: campaign.id } },
        body: list.length ? { to: list } : {},
      }),
    );
    setBusy(false);
    if (!res.ok) return setFailure(res.failure);
    if (!res.data) return;
    setSent(`Sent to ${res.data.to.join(", ")}. ${res.data.sent_today} of ${res.data.daily_limit} test emails used today.`);
    if (res.data.shared_domain)
      setShared({
        from: res.data.from,
        replyTo: res.data.reply_to,
        defaultFrom: res.data.default_from && res.data.sender ? res.data.sender : undefined,
      });
    onSent(res.data.campaign);
  }

  return (
    <li className="step">
      <h3>Send a test</h3>
      <p className="muted">
        Launching needs a test of the campaign as it is now, so you see what your contacts will get. Tests are free.
      </p>
      {state === "done" && t ? (
        // Done only once the email's version is known, or couldn't be read.
        email.status === "loading" ? (
          <p>Last test {formatDate(t.at)}.</p>
        ) : (
          <p className="good">Done: tested as it is now, on {formatDate(t.at)}.</p>
        )
      ) : t ? (
        <p>
          Last test {formatDate(t.at)}.{" "}
          {state === "email_changed" ? "Its email changed since" : "The campaign changed since"}, so send another before
          you launch.
        </p>
      ) : (
        <p>No test sent yet. You need one before you can launch.</p>
      )}
      <form className="row-form" onSubmit={send}>
        <label className="field grow">
          <span>Send it to</span>
          <input
            value={to}
            onChange={(e) => setTo(e.target.value)}
            placeholder="You, if left empty"
            autoComplete="off"
            aria-describedby={helpId}
          />
        </label>
        <button type="submit" className="button" disabled={busy}>
          {busy ? "Sending…" : "Send test"}
        </button>
      </form>
      <p id={helpId} className="muted small">
        Left empty, it goes to you{owner ? `, ${owner}` : ""}. Or enter up to 5 addresses
        {testMode ? " from your confirmed test addresses" : " on your own verified domains"}, separated by commas.
      </p>
      {sent && (
        <p className="notice notice-good" role="status">
          {sent}
        </p>
      )}
      {sent && shared && <SharedDomainNudge from={shared.from} replyTo={shared.replyTo} defaultFrom={shared.defaultFrom} />}
      {failure && <Problems failure={failure} />}
    </li>
  );
}

/**
 * Launch (CAM-3, CAM-4): asks the API for the summary first, shows it, and
 * launches only when the person presses confirm, sending the summary's code
 * back, the same flow the CLI and agents use.
 */
export function LaunchStep({
  campaign,
  onLaunched,
  onTested,
}: {
  campaign: Campaign;
  onLaunched: (c: Campaign) => void;
  /** Called with the campaign after the Send test button beside an untested campaign's notice sends one. */
  onTested?: (c: Campaign) => void;
}) {
  const api = useApi();
  const [confirming, setConfirming] = useState<Confirmation>();
  const [busy, setBusy] = useState(false);
  const [testing, setTesting] = useState(false);
  const [tested, setTested] = useState<string>();
  const [failure, setFailure] = useState<Failure>();

  /** Sends a test to the account owner, as the untested notice's button does. */
  async function sendTest() {
    setTesting(true);
    setTested(undefined);
    const res = await attempt(() =>
      api.POST("/v1/campaigns/{campaign_id}/test", { params: { path: { campaign_id: campaign.id } }, body: {} }),
    );
    setTesting(false);
    if (!res.ok) return setFailure(res.failure);
    if (!res.data) return;
    setFailure(undefined);
    setTested(`Test sent to ${res.data.to.join(", ")}. Check it looks right, then launch.`);
    onTested?.(res.data.campaign);
  }

  async function launch(code?: string) {
    setBusy(true);
    setFailure(undefined);
    const res = await attempt(() =>
      api.POST("/v1/campaigns/{campaign_id}/launch", {
        params: { path: { campaign_id: campaign.id } },
        body: code ? { confirm: code } : {},
      }),
    );
    setBusy(false);
    if (res.ok) {
      setConfirming(undefined);
      if (res.data) onLaunched(res.data.campaign);
      return;
    }
    const c = confirmationOf(res.failure);
    if (c) return setConfirming(c);
    setConfirming(undefined);
    setFailure(res.failure);
  }

  return (
    <li className="step">
      <h3>Launch</h3>
      {!confirming && (
        <>
          <p className="muted">You'll see who it goes to and what it costs before anything is sent.</p>
          <div>
            <button type="button" className="button primary" onClick={() => void launch()} disabled={busy}>
              {busy ? "Getting the summary…" : "Review and launch"}
            </button>
          </div>
        </>
      )}
      {confirming && (
        <LaunchSummary
          confirmation={confirming}
          busy={busy}
          onConfirm={() => void launch(confirming.code)}
          onCancel={() => setConfirming(undefined)}
        />
      )}
      {tested && (
        <p className="notice notice-good" role="status">
          {tested}
        </p>
      )}
      {failure && <Problems failure={failure} onSendTest={() => void sendTest()} testing={testing} />}
    </li>
  );
}

function LaunchSummary({
  confirmation: { summary: s, expires_at },
  busy,
  onConfirm,
  onCancel,
}: {
  confirmation: Confirmation;
  busy: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const short = s.credits > s.balance;
  const action = s.send_at ? `Schedule for ${formatDate(s.send_at)}` : `Send to ${plural(s.recipient_count, "contact")} now`;
  return (
    <div className="panel launch-summary" role="region" aria-label="Launch summary">
      <h4>Ready to launch?</h4>
      <dl className="facts">
        <dt>Subject</dt>
        <dd>{s.subject}</dd>
        <dt>From</dt>
        <dd>{address(s.from)}</dd>
        {s.reply_to.length > 0 && (
          <>
            <dt>Replies go to</dt>
            <dd>{s.reply_to.map(address).join(", ")}</dd>
          </>
        )}
        <dt>Recipients</dt>
        <dd>{plural(s.recipient_count, "contact")}</dd>
        <dt>Sends</dt>
        <dd>{s.send_at ? formatDate(s.send_at) : "As soon as you confirm"}</dd>
        <dt>Cost</dt>
        <dd>
          {plural(s.credits, "credit")}, of the {s.balance.toLocaleString()} you have
        </dd>
      </dl>
      {s.shared_domain && (
        <SharedDomainNudge from={s.from} replyTo={s.reply_to} defaultFrom={s.default_from && s.sender ? s.sender : undefined} />
      )}
      {s.warnings.length > 0 && (
        <>
          <p>The email check has warnings. They don't stop the launch:</p>
          <IssueList issues={s.warnings} kind="warning" />
        </>
      )}
      {short && <p className="field-error">You don't have enough credits for this. Buy more before you launch.</p>}
      <p className="muted small">This summary is good until {formatDate(expires_at)}. Changing the campaign or its email needs a new one.</p>
      <div className="row">
        <button type="button" className="button primary" onClick={onConfirm} disabled={busy}>
          {busy ? "Launching…" : action}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={busy}>
          Not yet
        </button>
      </div>
    </div>
  );
}
