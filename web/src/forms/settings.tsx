// A form's settings, shown in the builder's properties panel when no block is
// selected (docs/form-builder.md, "Form settings"): its name, the tags
// everyone gets, what happens after signing up, the confirmation email and
// the form's width (MG-153), and its own page's title (MG-155). They're the options page's settings from
// before the builder (MG-49); what that page also had, the fields and the
// button's words, are blocks now, set on the canvas and in each block's
// properties. Like the blocks, they're saved with the builder's Save.
import { Link } from "react-router";
import type { MouseEvent } from "react";

import { NumberField } from "../builder/fields";
import type { Form, TagRef } from "./blocks";

const maxTags = 20;
/** The least and the most a form's width can be, in pixels (docs/form-builder.md). */
export const minWidth = 280;
export const maxWidth = 720;
/** The most a form's page title holds (docs/form-builder.md, "Hosted page"). */
export const maxPageTitle = 100;

export type Values = {
  name: string;
  tagIds: string[];
  after: "message" | "redirect";
  successMessage: string;
  redirectUrl: string;
  doubleOptIn: boolean;
  confirmSubject: string;
  confirmText: string;
  width: number;
  pageTitle: string;
};

export function valuesOf(f: Form): Values {
  return {
    name: f.name,
    tagIds: f.tags.map((t) => t.id),
    after: f.redirect_url ? "redirect" : "message",
    successMessage: f.success_message,
    redirectUrl: f.redirect_url ?? "",
    doubleOptIn: f.double_opt_in,
    confirmSubject: f.confirm_subject,
    confirmText: f.confirm_text,
    width: f.width,
    pageTitle: f.page_title,
  };
}

/**
 * The settings as a save sends them: every one, so the form is saved as
 * shown. The message box is hidden while the form goes to a page, but the
 * API still needs a message, so an empty one there keeps the saved message.
 */
export function bodyOf(v: Values, savedMessage = "") {
  const message = v.successMessage.trim();
  return {
    name: v.name.trim(),
    tag_ids: v.tagIds,
    success_message: v.after === "redirect" && !message ? savedMessage : message,
    redirect_url: v.after === "redirect" ? v.redirectUrl.trim() : "",
    double_opt_in: v.doubleOptIn,
    confirm_subject: v.confirmSubject.trim(),
    confirm_text: v.confirmText.trim(),
    width: v.width,
    page_title: v.pageTitle.trim(),
  };
}

export function FormSettings({
  values: v,
  tags,
  set,
  leave,
}: {
  values: Values;
  tags: TagRef[];
  set: (patch: Partial<Values>) => void;
  /** A click on a link out of the builder, which asks first when there are unsaved changes. */
  leave: (e: MouseEvent<HTMLAnchorElement>, to: string) => void;
}) {
  return (
    <div className="stack form-settings" role="group" aria-label="Form settings">
      <h2>Form settings</h2>
      <label className="field">
        <span>Form name</span>
        <input value={v.name} onChange={(e) => set({ name: e.target.value })} maxLength={200} />
        <small className="muted">Only you see it.</small>
      </label>

      <fieldset className="choices">
        <legend>Tags for everyone who signs up</legend>
        {tags.length === 0 ? (
          <p className="muted small">
            No tags yet.{" "}
            <Link to="/tags" onClick={(e) => leave(e, "/tags")}>
              Make a tag
            </Link>{" "}
            to group the people who sign up here.
          </p>
        ) : (
          <div className="tag-choices flush" role="group" aria-label="Tags">
            {tags.map((t) => (
              <label key={t.id} className="choice">
                <input
                  type="checkbox"
                  checked={v.tagIds.includes(t.id)}
                  disabled={!v.tagIds.includes(t.id) && v.tagIds.length >= maxTags}
                  onChange={(e) => set({ tagIds: e.target.checked ? [...v.tagIds, t.id] : v.tagIds.filter((i) => i !== t.id) })}
                />
                {t.name}
              </label>
            ))}
          </div>
        )}
      </fieldset>

      <fieldset className="choices">
        <legend>After someone signs up</legend>
        <label className="choice">
          <input type="radio" name="after" checked={v.after === "message"} onChange={() => set({ after: "message" })} />
          Show a message
        </label>
        <label className="choice">
          <input type="radio" name="after" checked={v.after === "redirect"} onChange={() => set({ after: "redirect" })} />
          Go to a page on my site
        </label>
        {v.after === "message" ? (
          <label className="field">
            <span>Message</span>
            <textarea rows={3} value={v.successMessage} onChange={(e) => set({ successMessage: e.target.value })} maxLength={500} />
          </label>
        ) : (
          <label className="field">
            <span>Page address</span>
            <input
              type="url"
              value={v.redirectUrl}
              onChange={(e) => set({ redirectUrl: e.target.value })}
              placeholder="https://example.com/thanks"
              maxLength={2000}
            />
          </label>
        )}
      </fieldset>

      <fieldset className="choices">
        <legend>Confirmation</legend>
        <label className="check">
          <input type="checkbox" checked={v.doubleOptIn} onChange={(e) => set({ doubleOptIn: e.target.checked })} />
          <span>
            Ask people to confirm by email
            <small className="muted"> Recommended. Only people who click the link are subscribed, which keeps typos and bots off your list.</small>
          </span>
        </label>
        {v.doubleOptIn && (
          <>
            <label className="field">
              <span>Confirmation email subject</span>
              <input value={v.confirmSubject} onChange={(e) => set({ confirmSubject: e.target.value })} maxLength={200} />
            </label>
            <label className="field">
              <span>Confirmation email text</span>
              <textarea rows={4} value={v.confirmText} onChange={(e) => set({ confirmText: e.target.value })} maxLength={2000} />
              <small className="muted">The confirm link goes under it.</small>
            </label>
          </>
        )}
      </fieldset>

      <NumberField
        label="Form width (pixels)"
        value={v.width}
        min={minWidth}
        max={maxWidth}
        hint={`The most room it takes on your site, ${minWidth} to ${maxWidth}. On a phone it fits the screen.`}
        onChange={(w) => w !== null && set({ width: w })}
      />

      <label className="field">
        <span>Page title</span>
        <input value={v.pageTitle} onChange={(e) => set({ pageTitle: e.target.value })} maxLength={maxPageTitle} placeholder="Your account's name" />
        <small className="muted">The title of the form's own page, the one under Share a link. Left empty, it's your account's name.</small>
      </label>
    </div>
  );
}
