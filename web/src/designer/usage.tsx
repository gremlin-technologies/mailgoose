// Under an email's settings (MG-147): the automations that send it, each a
// link to its builder, and deleting the email, which an automation in use
// stops (the API's email_in_use, worded here for the web app).
import { useState } from "react";
import { Link, useNavigate } from "react-router";

import { useApi } from "../api/context";
import { attempt } from "../api/result";
import type { components } from "../api/schema";
import { ConfirmDialog } from "../dialog";

type Email = components["schemas"]["Email"];

export function EmailUsage({ email }: { email: Email }) {
  const api = useApi();
  const navigate = useNavigate();
  const [confirming, setConfirming] = useState(false);
  const used = email.automations;

  return (
    <section className="email-usage" aria-label="Where it's used">
      <h2>Used in</h2>
      {used.length === 0 ? (
        <p className="muted small">No automation sends it. Campaigns that sent it keep their own copy.</p>
      ) : (
        <>
          <ul className="small">
            {used.map((a) => (
              <li key={a.id}>
                <Link to={`/automations/${a.id}`}>{a.name}</Link>
              </li>
            ))}
          </ul>
          <p className="muted small">
            {used.length === 1 ? "That automation sends it" : "Those automations send it"}, so it can't be deleted. Give{" "}
            {used.length === 1 ? "its send steps" : "their send steps"} another email first.
          </p>
        </>
      )}
      {used.length === 0 && (
        <div>
          <button type="button" className="button small danger" onClick={() => setConfirming(true)}>
            Delete email
          </button>
        </div>
      )}
      {confirming && (
        <ConfirmDialog
          title={`Delete ${email.name}?`}
          action="Delete email"
          busyAction="Deleting…"
          danger
          onClose={() => setConfirming(false)}
          onConfirm={async () => {
            const res = await attempt(() => api.DELETE("/v1/emails/{email_id}", { params: { path: { email_id: email.id } } }));
            if (!res.ok) return res.failure;
            navigate("/emails");
            return undefined;
          }}
        >
          <p>This can't be undone. Campaigns that sent it keep what they sent; a draft campaign that uses it needs another email.</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
