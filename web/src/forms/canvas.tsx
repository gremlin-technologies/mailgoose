// How each form block looks on the builder's canvas (MG-152), near enough to
// build with: labels over boxes, tick boxes, the button at the form's width.
// The boxes are drawings, not inputs, so nothing on the canvas can be filled
// in; the words are typed where they sit: labels, the tag choices' question
// and choices, consent, headings, text and the button's words.
import { ChevronDown, EyeOff } from "lucide-react";
import type { CSSProperties } from "react";

import { InlineText, RichText } from "../builder/inline";
import { defaultLabels, defaultQuestion, type ContactField, type FormBlock, type TagRef } from "./blocks";

type SetFields = (patch: Record<string, unknown>) => void;

const align = (a: string | undefined): CSSProperties => ({ textAlign: (a ?? "left") as "left" | "center" | "right" });

/** A field's label typed in place, with "(required)" after it when the form marks required fields. */
function Label({
  value,
  fallback,
  name,
  mark,
  select,
  set,
}: {
  value: string;
  fallback: string;
  name: string;
  mark: boolean;
  select: () => void;
  set: (label: string) => void;
}) {
  return (
    <span className="fb-label">
      <InlineText value={value} placeholder={fallback} label={`${name} label`} onFocus={select} onChange={set} />
      {mark && <span className="fb-required"> (required)</span>}
    </span>
  );
}

export function FormBlockView({
  block,
  name,
  fields,
  tags,
  marks,
  active,
  fresh,
  select,
  set,
}: {
  block: FormBlock;
  /** The block's name, as its tab shows it. */
  name: string;
  fields: ContactField[];
  tags: TagRef[];
  /** Whether required fields say so (the form mixes required and optional ones). */
  marks: boolean;
  active: boolean;
  /** Just added: its starter words are selected, ready to type over. */
  fresh: boolean;
  select: () => void;
  set: SetFields;
}) {
  switch (block.type) {
    case "email":
    case "first_name":
    case "last_name":
      return (
        <div className="fb-field">
          <Label
            value={block.label}
            fallback={defaultLabels[block.type]}
            name={name}
            mark={marks && (block.type === "email" || block.required)}
            select={select}
            set={(label) => set({ label })}
          />
          <div className="fb-input" aria-hidden="true">
            {block.placeholder}
          </div>
        </div>
      );
    case "field":
      return (
        <div className="fb-field">
          <Label
            value={block.label}
            fallback={fields.find((f) => f.key === block.key)?.name ?? block.key}
            name={name}
            mark={marks && block.required}
            select={select}
            set={(label) => set({ label })}
          />
          {block.input === "dropdown" ? (
            <div className="fb-input fb-select" aria-hidden="true">
              <span>Choose…</span>
              <ChevronDown size={16} />
            </div>
          ) : (
            <div className="fb-input" aria-hidden="true">
              {block.placeholder}
            </div>
          )}
          {block.input === "dropdown" && <p className="fb-options">Options: {block.options.join(", ")}</p>}
        </div>
      );
    case "tag_choices":
      return (
        <div className="fb-choices">
          <span className="fb-label">
            <InlineText value={block.question} placeholder={defaultQuestion} label="Question" onFocus={select} onChange={(question) => set({ question })} />
            {marks && block.required && <span className="fb-required"> (required)</span>}
          </span>
          {block.choices.length === 0 && <p className="fb-options">Its tags were deleted, so it isn't shown on the form.</p>}
          {block.choices.map((c, i) => {
            const tag = tags.find((t) => t.id === c.tag_id)?.name ?? "Tag";
            return (
              <div key={c.tag_id} className="fb-choice">
                <span className="fb-box" aria-hidden="true" />
                <InlineText
                  value={c.label}
                  placeholder={tag}
                  label={`${tag} choice`}
                  onFocus={select}
                  onChange={(label) => set({ choices: block.choices.map((x, j) => (j === i ? { ...x, label } : x)) })}
                />
              </div>
            );
          })}
        </div>
      );
    case "consent":
      return (
        <div className="fb-choice fb-consent">
          <span className="fb-box" aria-hidden="true" />
          <div className="fb-consent-text">
            <RichText value={block.text} active={active} autoFocus={fresh} lists={false} onFocus={select} onChange={(text) => set({ text })} />
          </div>
        </div>
      );
    case "hidden": {
      const field = fields.find((f) => f.key === block.key)?.name ?? block.key;
      return (
        <p className="fb-hidden">
          <EyeOff size={15} aria-hidden="true" />
          <span>
            Sets {field} to “{block.value}”. Not shown on the form.
          </span>
        </p>
      );
    }
    case "heading":
      return (
        <InlineText
          as={`h${block.level}` as "h1" | "h2" | "h3"}
          className="canvas-heading"
          style={align(block.align)}
          value={block.text}
          placeholder="Heading"
          ariaLabel={block.text.trim() ? undefined : "Empty heading"}
          autoFocus={fresh}
          onFocus={select}
          onChange={(text) => set({ text })}
        />
      );
    case "text":
      return <RichText value={block.text} active={active} style={align(block.align)} autoFocus={fresh} onFocus={select} onChange={(text) => set({ text })} />;
    case "image":
      return (
        <div style={align(block.align)}>
          <img className="canvas-image" src={block.src} alt={block.alt} width={block.width ?? undefined} draggable={false} />
        </div>
      );
    case "divider":
      return <hr className="canvas-divider" style={{ borderTop: `${block.thickness}px solid ${block.color}` }} />;
    case "spacer":
      return <div className="canvas-spacer" style={{ height: block.height }} />;
    case "button":
      return (
        <div className={`fb-button fb-button-${block.align}`}>
          <InlineText
            className="canvas-button"
            style={{ background: block.background_color, color: block.text_color }}
            value={block.text}
            label="Button text"
            placeholder="Subscribe"
            onFocus={select}
            onChange={(text) => set({ text })}
          />
        </div>
      );
  }
}
