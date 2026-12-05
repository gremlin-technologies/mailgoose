// What a few blocks need before they're added to a form (MG-152), asked in a
// small panel at the top of the canvas, as the email designer asks for an
// image's picture: how a contact field is shown (a text box, or a dropdown
// and its options), which tags tag choices offer, which field a hidden value
// sets and to what, and an image's picture. Everything else about a block is
// typed on the canvas or set in its properties.
import { useState, type FormEvent, type MouseEvent } from "react";
import { Link } from "react-router";

import { ImagePicker } from "../builder/image";
import { defaultQuestion, maxChoices, maxOptions, newId, type ContactField, type FormBlock, type PaletteNew, type TagRef } from "./blocks";

type Leave = (e: MouseEvent<HTMLAnchorElement>, to: string) => void;

/** A dropdown's options from a box of lines: trimmed, blank lines and repeats dropped. */
export function optionsOf(text: string): string[] {
  const out: string[] = [];
  for (const line of text.split(/\r?\n/)) {
    const o = line.trim();
    if (o && !out.includes(o)) out.push(o);
  }
  return out;
}

export function Details({
  item,
  fields,
  tags,
  usedKeys,
  offered,
  cancel,
  add,
  leave,
}: {
  item: PaletteNew;
  fields: ContactField[];
  tags: TagRef[];
  /** Fields the form shows or sets already. */
  usedKeys: Set<string>;
  /** Tags the form offers already. */
  offered: Set<string>;
  cancel: () => void;
  add: (block: FormBlock) => void;
  leave: Leave;
}) {
  switch (item.type) {
    case "field": {
      const field = fields.find((f) => f.key === item.key);
      return field ? <AddField field={field} cancel={cancel} add={add} /> : null;
    }
    case "tag_choices":
      return <AddTagChoices tags={tags.filter((t) => !offered.has(t.id))} cancel={cancel} add={add} leave={leave} />;
    case "hidden":
      return <AddHidden fields={fields.filter((f) => !usedKeys.has(f.key))} cancel={cancel} add={add} leave={leave} />;
    case "image":
      return <AddImage cancel={cancel} add={add} />;
    default:
      return null;
  }
}

function Actions({ cancel, ok = true }: { cancel: () => void; ok?: boolean }) {
  return (
    <div className="row">
      <button type="submit" className="button primary" disabled={!ok}>
        Add to form
      </button>
      <button type="button" className="button" onClick={cancel}>
        Cancel
      </button>
    </div>
  );
}

function AddField({ field, cancel, add }: { field: ContactField; cancel: () => void; add: (b: FormBlock) => void }) {
  const [input, setInput] = useState<"text" | "dropdown">("text");
  const [options, setOptions] = useState("");
  const [error, setError] = useState("");

  function submit(e: FormEvent) {
    e.preventDefault();
    const list = input === "dropdown" ? optionsOf(options) : [];
    if (input === "dropdown") {
      if (list.length === 0) return setError("Give the dropdown at least one option, one a line.");
      if (list.length > maxOptions) return setError(`A dropdown has at most ${maxOptions} options.`);
      if (list.some((o) => o.length > 100)) return setError("Each option is at most 100 characters.");
    }
    add({ id: newId(), type: "field", key: field.key, input, label: field.name, placeholder: "", required: false, options: list });
  }

  const title = `Add ${field.name}`;
  return (
    <form className="panel stack details" onSubmit={submit} aria-label={title}>
      <h2>{title}</h2>
      <fieldset className="choices">
        <legend>Show it as</legend>
        <label className="choice">
          <input type="radio" name="input" checked={input === "text"} onChange={() => setInput("text")} />
          A text box
        </label>
        <label className="choice">
          <input type="radio" name="input" checked={input === "dropdown"} onChange={() => setInput("dropdown")} />
          A dropdown list
        </label>
      </fieldset>
      {input === "dropdown" && (
        <label className="field">
          <span>Options, one a line</span>
          <textarea
            rows={4}
            value={options}
            aria-invalid={error ? true : undefined}
            onChange={(e) => {
              setOptions(e.target.value);
              setError("");
            }}
          />
          <small className="muted">The option picked is stored in the contact's {field.name}.</small>
        </label>
      )}
      {error && (
        <p className="field-error" role="alert">
          {error}
        </p>
      )}
      <Actions cancel={cancel} />
    </form>
  );
}

function AddTagChoices({ tags, cancel, add, leave }: { tags: TagRef[]; cancel: () => void; add: (b: FormBlock) => void; leave: Leave }) {
  const [question, setQuestion] = useState(defaultQuestion);
  const [picked, setPicked] = useState<string[]>([]);

  function submit(e: FormEvent) {
    e.preventDefault();
    if (picked.length === 0) return;
    add({
      id: newId(),
      type: "tag_choices",
      question: question.trim(),
      choices: picked.map((id) => ({ tag_id: id, label: tags.find((t) => t.id === id)?.name.slice(0, 100) ?? "" })),
      required: false,
    });
  }

  return (
    <form className="panel stack details" onSubmit={submit} aria-label="Add tag choices">
      <h2>Add tag choices</h2>
      <p className="muted small">People tick the ones they want, and get those tags.</p>
      <label className="field">
        <span>Question</span>
        <input value={question} onChange={(e) => setQuestion(e.target.value)} maxLength={100} placeholder={defaultQuestion} />
      </label>
      {tags.length === 0 ? (
        <p className="muted small">
          No tags left to offer.{" "}
          <Link to="/tags" onClick={(e) => leave(e, "/tags")}>
            Make a tag
          </Link>{" "}
          first.
        </p>
      ) : (
        <fieldset className="choices">
          <legend>Tags to offer (up to {maxChoices})</legend>
          <div className="tag-choices flush">
            {tags.map((t) => (
              <label key={t.id} className="choice">
                <input
                  type="checkbox"
                  checked={picked.includes(t.id)}
                  disabled={!picked.includes(t.id) && picked.length >= maxChoices}
                  onChange={(e) => setPicked(e.target.checked ? [...picked, t.id] : picked.filter((i) => i !== t.id))}
                />
                {t.name}
              </label>
            ))}
          </div>
        </fieldset>
      )}
      <Actions cancel={cancel} ok={picked.length > 0} />
    </form>
  );
}

function AddHidden({ fields, cancel, add, leave }: { fields: ContactField[]; cancel: () => void; add: (b: FormBlock) => void; leave: Leave }) {
  const [key, setKey] = useState(fields[0]?.key ?? "");
  const [value, setValue] = useState("");

  function submit(e: FormEvent) {
    e.preventDefault();
    const v = value.trim();
    if (!key || !v) return;
    add({ id: newId(), type: "hidden", key, value: v });
  }

  return (
    <form className="panel stack details" onSubmit={submit} aria-label="Add a hidden value">
      <h2>Add a hidden value</h2>
      <p className="muted small">Sets a contact field on everyone who signs up here. It isn't shown on the form.</p>
      {fields.length === 0 ? (
        <p className="muted small">
          No fields left to set.{" "}
          <Link to="/fields" onClick={(e) => leave(e, "/fields")}>
            Make a field
          </Link>{" "}
          first.
        </p>
      ) : (
        <>
          <label className="field">
            <span>Field</span>
            <select value={key} onChange={(e) => setKey(e.target.value)}>
              {fields.map((f) => (
                <option key={f.key} value={f.key}>
                  {f.name}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span>Value</span>
            <input value={value} onChange={(e) => setValue(e.target.value)} maxLength={500} placeholder="footer" />
          </label>
        </>
      )}
      <Actions cancel={cancel} ok={!!key && value.trim() !== ""} />
    </form>
  );
}

function AddImage({ cancel, add }: { cancel: () => void; add: (b: FormBlock) => void }) {
  const [src, setSrc] = useState("");
  const [alt, setAlt] = useState("");

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!src) return;
    add({ id: newId(), type: "image", src, alt: alt.trim(), width: null, align: "center" });
  }

  return (
    <form className="panel stack details" onSubmit={submit} aria-label="Add an image">
      <h2>Add an image</h2>
      <ImagePicker src={src} choose={setSrc} />
      <label className="field">
        <span>Alt text, for people who can't see it</span>
        <input value={alt} onChange={(e) => setAlt(e.target.value)} maxLength={500} />
      </label>
      <Actions cancel={cancel} ok={!!src} />
    </form>
  );
}
