// The form builder's properties panel for the selected block (MG-153): its
// label, placeholder and whether it's required; how a contact field is shown
// and a dropdown's options; which tags tag choices offer and what each is
// called; what a hidden value sets; and for the content blocks and the
// button, the email designer's properties through the shared inputs. Words
// typed on the canvas (labels, consent, headings, text, the button's words)
// can be typed here too, and both show the same value. Like everything in
// the builder, a change is saved with Save.
import { ArrowDown, ArrowUp, X } from "lucide-react";
import { useState, type MouseEvent } from "react";
import { Link } from "react-router";

import { AlignField, ColorField, NumberField, type Align } from "../builder/fields";
import { ImagePicker } from "../builder/image";
import { TagPicker, type Tag } from "../pages/Tags";
import { blockProblem, defaultLabels, defaultQuestion, maxChoices, maxOptions, missingAlt, type ContactField, type FormBlock } from "./blocks";

type SetPatch = (patch: Record<string, unknown>) => void;
type Leave = (e: MouseEvent<HTMLAnchorElement>, to: string) => void;

/** The longest label, question, placeholder and option (docs/form-builder.md, "Limits"). */
const maxLine = 100;

export function BlockProperties({
  block,
  name,
  fields,
  tags,
  offered,
  usedKeys,
  set,
  addTag,
  leave,
}: {
  block: FormBlock;
  /** The block's name, as its tab shows it. */
  name: string;
  fields: ContactField[];
  tags: Tag[];
  /** Tags the form offers already, in any tag choices block. */
  offered: Set<string>;
  /** Fields the form shows or sets already. */
  usedKeys: Set<string>;
  set: SetPatch;
  /** A tag made from the panel, added to the builder's list. */
  addTag: (t: Tag) => void;
  leave: Leave;
}) {
  const problem = blockProblem(block);
  return (
    <form className="stack form-properties" aria-label={`${name} settings`} onSubmit={(e) => e.preventDefault()}>
      <h2>{name}</h2>
      {problem && (
        <p className="notice notice-error">{problem}</p>
      )}
      <Fieldset block={block} fields={fields} tags={tags} offered={offered} usedKeys={usedKeys} set={set} addTag={addTag} leave={leave} />
    </form>
  );
}

/** A one-line text input. */
function Line({
  label,
  value,
  placeholder,
  max = maxLine,
  hint,
  onChange,
}: {
  label: string;
  value: string;
  placeholder?: string;
  max?: number;
  hint?: string;
  onChange: (v: string) => void;
}) {
  return (
    <label className="field">
      <span>{label}</span>
      <input value={value} placeholder={placeholder} maxLength={max} onChange={(e) => onChange(e.target.value)} />
      {hint && <small className="muted">{hint}</small>}
    </label>
  );
}

function Required({ checked, about, onChange }: { checked: boolean; about?: string; onChange: (v: boolean) => void }) {
  return (
    <label className="check">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <span>
        Required
        {about && <small className="muted"> {about}</small>}
      </span>
    </label>
  );
}

/** Move up, Move down and Remove for one item of a list, named after it. */
function ItemTools({ name, first, last, only, move, remove }: { name: string; first: boolean; last: boolean; only: boolean; move: (by: -1 | 1) => void; remove: () => void }) {
  return (
    <div className="row item-tools">
      <button type="button" className="button small" aria-label={`Move ${name} up`} title="Move up" disabled={first} onClick={() => move(-1)}>
        <ArrowUp size={16} aria-hidden="true" />
      </button>
      <button type="button" className="button small" aria-label={`Move ${name} down`} title="Move down" disabled={last} onClick={() => move(1)}>
        <ArrowDown size={16} aria-hidden="true" />
      </button>
      <button type="button" className="button small" aria-label={`Remove ${name}`} title="Remove" disabled={only} onClick={remove}>
        <X size={16} aria-hidden="true" />
      </button>
    </div>
  );
}

/** list with item i moved by one place. */
function shift<T>(list: T[], i: number, by: -1 | 1): T[] {
  const next = [...list];
  [next[i], next[i + by]] = [next[i + by], next[i]];
  return next;
}

const buttonAligns = [
  ["full", "Full width"],
  ["left", "Left"],
  ["center", "Center"],
  ["right", "Right"],
] as const;

function Fieldset({
  block,
  fields,
  tags,
  offered,
  usedKeys,
  set,
  addTag,
  leave,
}: {
  block: FormBlock;
  fields: ContactField[];
  tags: Tag[];
  offered: Set<string>;
  usedKeys: Set<string>;
  set: SetPatch;
  addTag: (t: Tag) => void;
  leave: Leave;
}) {
  switch (block.type) {
    case "email":
      return (
        <>
          <Line label="Label" value={block.label} placeholder={defaultLabels.email} onChange={(label) => set({ label })} />
          <Line label="Placeholder (optional)" value={block.placeholder} hint="Shown in the empty box. It never takes the label's place." onChange={(placeholder) => set({ placeholder })} />
          <p className="muted small">Every form asks for an email address, so it's always required and can't be deleted.</p>
        </>
      );
    case "first_name":
    case "last_name":
      return (
        <>
          <Line label="Label" value={block.label} placeholder={defaultLabels[block.type]} onChange={(label) => set({ label })} />
          <Line label="Placeholder (optional)" value={block.placeholder} hint="Shown in the empty box. It never takes the label's place." onChange={(placeholder) => set({ placeholder })} />
          <Required checked={block.required} onChange={(required) => set({ required })} />
        </>
      );
    case "field":
      return <FieldProperties block={block} field={fields.find((f) => f.key === block.key)} set={set} />;
    case "tag_choices":
      return <TagChoicesProperties block={block} tags={tags} offered={offered} set={set} addTag={addTag} />;
    case "consent":
      return (
        <p className="muted small">
          Type its words on the form. Select words to make them bold or italic, or to link them, for example to your privacy policy. Consent is
          always required: people must tick it to sign up.
        </p>
      );
    case "hidden": {
      const choices = fields.filter((f) => f.key === block.key || !usedKeys.has(f.key));
      return (
        <>
          <p className="muted small">It sets the field on everyone who signs up here, and isn't shown on the form.</p>
          <label className="field">
            <span>Contact field</span>
            <select value={block.key} onChange={(e) => set({ key: e.target.value })}>
              {!fields.some((f) => f.key === block.key) && <option value={block.key}>{block.key}</option>}
              {choices.map((f) => (
                <option key={f.key} value={f.key}>
                  {f.name}
                </option>
              ))}
            </select>
          </label>
          <Line label="Value" value={block.value} max={500} placeholder="footer" onChange={(value) => set({ value })} />
          <p className="muted small">
            <Link to="/fields" onClick={(e) => leave(e, "/fields")}>
              Make a new field
            </Link>{" "}
            on the Fields page.
          </p>
        </>
      );
    }
    case "heading":
      return (
        <>
          <Line label="Heading" value={block.text} max={500} onChange={(text) => set({ text })} />
          <label className="field">
            <span>Size</span>
            <select value={block.level} onChange={(e) => set({ level: Number(e.target.value) })}>
              <option value={1}>Large</option>
              <option value={2}>Medium</option>
              <option value={3}>Small</option>
            </select>
          </label>
          <AlignField value={block.align as Align} onChange={(v) => set({ align: v })} />
        </>
      );
    case "text":
      return (
        <>
          <p className="muted small">Type on the form itself. The buttons above the block make words bold or italic, and add links and lists.</p>
          <AlignField value={block.align as Align} onChange={(v) => set({ align: v })} />
        </>
      );
    case "image":
      return (
        <>
          <ImagePicker src={block.src} choose={(src) => set({ src })} />
          <label className="field">
            <span>Image address</span>
            <input type="url" value={block.src} maxLength={2000} onChange={(e) => set({ src: e.target.value.trim() })} />
          </label>
          <label className="field">
            <span>Alt text, for people who can't see it</span>
            <input value={block.alt} maxLength={500} aria-describedby={block.alt.trim() ? undefined : `alt-${block.id}`} onChange={(e) => set({ alt: e.target.value })} />
          </label>
          {!block.alt.trim() && (
            <p className="notice notice-warn" id={`alt-${block.id}`}>
              {missingAlt}
            </p>
          )}
          <NumberField
            label="Width (pixels)"
            value={block.width}
            min={1}
            max={800}
            nullable
            hint="Leave empty for the form's full width."
            onChange={(v) => set({ width: v })}
          />
          <AlignField value={block.align as Align} onChange={(v) => set({ align: v })} />
        </>
      );
    case "divider":
      return (
        <>
          <ColorField label="Line color" value={block.color} onChange={(v) => set({ color: v })} />
          <NumberField label="Thickness (pixels)" value={block.thickness} min={1} max={10} onChange={(v) => v !== null && set({ thickness: v })} />
        </>
      );
    case "spacer":
      return <NumberField label="Height (pixels)" value={block.height} min={4} max={200} onChange={(v) => v !== null && set({ height: v })} />;
    case "button":
      return (
        <>
          <Line label="Button text" value={block.text} max={50} placeholder="Subscribe" onChange={(text) => set({ text })} />
          <fieldset className="field align-field">
            <legend>Alignment</legend>
            <div className="row">
              {buttonAligns.map(([a, label]) => (
                <label key={a} className="choice">
                  <input type="radio" name="button-align" checked={block.align === a} onChange={() => set({ align: a })} />
                  {label}
                </label>
              ))}
            </div>
          </fieldset>
          <ColorField label="Button color" value={block.background_color} onChange={(v) => set({ background_color: v })} />
          <ColorField label="Text color" value={block.text_color} onChange={(v) => set({ text_color: v })} />
          <p className="muted small">It sends the form, so it stays the last block.</p>
        </>
      );
  }
}

type FieldBlock = Extract<FormBlock, { type: "field" }>;

function FieldProperties({ block, field, set }: { block: FieldBlock; field?: ContactField; set: SetPatch }) {
  const fieldName = field?.name ?? block.key;
  // A dropdown's options, kept while the field is shown as a text box, so switching back finds them.
  const [kept, setKept] = useState<string[]>(block.options);
  // The option just added, whose box takes the focus.
  const [added, setAdded] = useState<number>();
  const options = block.options;
  const setOptions = (next: string[]) => set({ options: next });

  return (
    <>
      <Line label="Label" value={block.label} placeholder={fieldName} onChange={(label) => set({ label })} />
      <fieldset className="choices">
        <legend>Show it as</legend>
        <label className="choice">
          <input
            type="radio"
            name="input"
            checked={block.input === "text"}
            onChange={() => {
              setKept(options);
              set({ input: "text", options: [] });
            }}
          />
          A text box
        </label>
        <label className="choice">
          <input
            type="radio"
            name="input"
            checked={block.input === "dropdown"}
            onChange={() => set({ input: "dropdown", placeholder: "", options: kept.length > 0 ? kept : [""] })}
          />
          A dropdown list
        </label>
      </fieldset>
      {block.input === "text" ? (
        <Line label="Placeholder (optional)" value={block.placeholder} hint="Shown in the empty box. It never takes the label's place." onChange={(placeholder) => set({ placeholder })} />
      ) : (
        <fieldset className="choices option-list">
          <legend>
            Options (up to {maxOptions})
          </legend>
          <p className="muted small">The option picked is stored in the contact's {fieldName}.</p>
          <ol className="stack plain">
            {options.map((o, i) => (
              <li key={i} className="row item-row">
                <label className="field grow">
                  <span>Option {i + 1}</span>
                  <input
                    value={o}
                    maxLength={maxLine}
                    autoFocus={added === i}
                    aria-invalid={!o.trim() || options.findIndex((x) => x.trim() === o.trim()) !== i ? true : undefined}
                    onChange={(e) => setOptions(options.map((x, j) => (j === i ? e.target.value : x)))}
                  />
                </label>
                <ItemTools
                  name={`option ${i + 1}`}
                  first={i === 0}
                  last={i === options.length - 1}
                  only={options.length === 1}
                  move={(by) => setOptions(shift(options, i, by))}
                  remove={() => setOptions(options.filter((_, j) => j !== i))}
                />
              </li>
            ))}
          </ol>
          {options.length < maxOptions && (
            <div>
              <button
                type="button"
                className="button small"
                onClick={() => {
                  setAdded(options.length);
                  setOptions([...options, ""]);
                }}
              >
                Add an option
              </button>
            </div>
          )}
        </fieldset>
      )}
      <Required checked={block.required} onChange={(required) => set({ required })} />
    </>
  );
}

type TagChoicesBlock = Extract<FormBlock, { type: "tag_choices" }>;

function TagChoicesProperties({
  block,
  tags,
  offered,
  set,
  addTag,
}: {
  block: TagChoicesBlock;
  tags: Tag[];
  offered: Set<string>;
  set: SetPatch;
  addTag: (t: Tag) => void;
}) {
  const choices = block.choices;
  const tagName = (id: string) => tags.find((t) => t.id === id)?.name ?? "Tag";
  const setChoices = (next: TagChoicesBlock["choices"]) => set({ choices: next });
  const add = (t: Tag) => setChoices([...choices, { tag_id: t.id, label: t.name.slice(0, maxLine) }]);
  // Tags no tag choices block on the form offers yet: each tag is offered once.
  const left = tags.filter((t) => !offered.has(t.id));

  return (
    <>
      <Line label="Question" value={block.question} placeholder={defaultQuestion} onChange={(question) => set({ question })} />
      <fieldset className="choices">
        <legend>Choices (up to {maxChoices})</legend>
        <p className="muted small">People tick the ones they want, and get those tags. Unticking never takes a tag away.</p>
        {choices.length > 0 && (
          <ol className="stack plain">
            {choices.map((c, i) => {
              const tag = tagName(c.tag_id);
              return (
                <li key={c.tag_id} className="row item-row">
                  <label className="field grow">
                    <span>Label for {tag}</span>
                    <input
                      value={c.label}
                      placeholder={tag}
                      maxLength={maxLine}
                      onChange={(e) => setChoices(choices.map((x, j) => (j === i ? { ...x, label: e.target.value } : x)))}
                    />
                  </label>
                  <ItemTools
                    name={tag}
                    first={i === 0}
                    last={i === choices.length - 1}
                    only={false}
                    move={(by) => setChoices(shift(choices, i, by))}
                    remove={() => setChoices(choices.filter((_, j) => j !== i))}
                  />
                </li>
              );
            })}
          </ol>
        )}
        {choices.length < maxChoices ? (
          <TagPicker
            label="Offer another tag"
            tags={left}
            value=""
            onChange={(id) => {
              const t = left.find((x) => x.id === id);
              if (t) add(t);
            }}
            onCreated={(t) => {
              addTag(t);
              add(t);
            }}
          />
        ) : (
          <p className="muted small">It offers {maxChoices} tags, the most one block can.</p>
        )}
      </fieldset>
      <Required checked={block.required} about="At least one must be ticked." onChange={(required) => set({ required })} />
    </>
  );
}
