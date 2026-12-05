// The designer's properties panel: the selected block's fields, or the
// email's own settings when no block is selected. Every edit is reported with
// set(), and the designer saves it a moment later (autosave).
import type { components } from "../api/schema";
import { AlignField, ColorField, NumberField, type Align } from "../builder/fields";
import { ImagePicker } from "../builder/image";
import type { Block } from "./blocks";
import { blockLabels } from "./blocks";
import { TagField } from "./fields";
import { LayoutField } from "./layout";
import { SocialProperties } from "./social";

export type Settings = components["schemas"]["EmailSettings"];
export type { Fields } from "./autosave";
import type { Fields } from "./autosave";

/** An email's name and settings. An HTML email sets its own colors and width in its markup. */
export function EmailProperties({
  name,
  settings,
  set,
  html = false,
}: {
  name: string;
  settings: Settings;
  set: (f: Fields) => void;
  html?: boolean;
}) {
  return (
    <form className="stack" aria-label="Email settings" onSubmit={(e) => e.preventDefault()}>
      <h2>Email settings</h2>
      {!html && <p className="muted small">Click anything on the email to change it.</p>}
      <label className="field">
        <span>Name (only you see it)</span>
        <input value={name} maxLength={200} onChange={(e) => set({ name: e.target.value })} />
      </label>
      <TagField label="Subject" value={settings.subject} maxLength={200} unsubscribe={false} onChange={(v) => set({ subject: v })} />
      <TagField
        label="Preview text, shown after the subject in inboxes"
        value={settings.preview_text}
        maxLength={200}
        unsubscribe={false}
        onChange={(v) => set({ preview_text: v })}
      />
      <label className="field">
        <span>From name</span>
        <input value={settings.from_name} maxLength={100} onChange={(e) => set({ from_name: e.target.value })} />
      </label>
      <label className="field">
        <span>From address (at one of your verified domains)</span>
        <input
          type="email"
          value={settings.from_email ?? ""}
          onChange={(e) => set({ from_email: e.target.value.trim() || null })}
          placeholder="hello@yourdomain.com"
        />
      </label>
      <label className="field">
        <span>Reply-to address (optional)</span>
        <input type="email" value={settings.reply_to ?? ""} onChange={(e) => set({ reply_to: e.target.value.trim() || null })} />
      </label>
      {!html && (
        <>
          <ColorField label="Background color" value={settings.background_color} onChange={(v) => set({ background_color: v })} />
          <NumberField
            label="Content width on desktop (pixels)"
            value={settings.content_width}
            min={480}
            max={800}
            onChange={(v) => v !== null && set({ content_width: v })}
          />
        </>
      )}
    </form>
  );
}

export function BlockProperties({ block, set }: { block: Block; set: (f: Fields) => void }) {
  const title = `${blockLabels[block.type]} block`;
  return (
    <form className="stack" aria-label={`${title} settings`} onSubmit={(e) => e.preventDefault()}>
      <h2>{title}</h2>
      <Fieldset block={block} set={set} />
    </form>
  );
}

function Fieldset({ block, set }: { block: Block; set: (f: Fields) => void }) {
  switch (block.type) {
    case "heading":
      return (
        <>
          <TagField label="Heading" value={block.text} maxLength={500} onChange={(v) => set({ text: v })} />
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
          <p className="muted small">Type on the email itself. The buttons above the block make words bold or italic, add links and lists, and insert merge tags.</p>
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
            <input value={block.alt} maxLength={500} onChange={(e) => set({ alt: e.target.value })} />
          </label>
          <label className="field">
            <span>Link when clicked (optional)</span>
            <input value={block.href ?? ""} maxLength={2000} placeholder="https://" onChange={(e) => set({ href: e.target.value.trim() || null })} />
          </label>
          <NumberField
            label="Width (pixels)"
            value={block.width}
            min={1}
            max={800}
            nullable
            hint="Leave empty for the full width."
            onChange={(v) => set({ width: v })}
          />
          <AlignField value={block.align as Align} onChange={(v) => set({ align: v })} />
        </>
      );
    case "button":
      return (
        <>
          <TagField label="Button text" value={block.text} maxLength={100} unsubscribe={false} onChange={(v) => set({ text: v })} />
          <TagField label="Link" value={block.href} maxLength={2000} placeholder="https://" onChange={(v) => set({ href: v.trim() })} />
          <ColorField label="Button color" value={block.background_color} onChange={(v) => set({ background_color: v })} />
          <ColorField label="Text color" value={block.text_color} onChange={(v) => set({ text_color: v })} />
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
    case "social":
      return <SocialProperties block={block} set={set} />;
    case "footer":
      return (
        <>
          <TagField
            label="A line above the address (optional)"
            value={block.text}
            maxLength={1000}
            multiline
            onChange={(v) => set({ text: v })}
          />
          <p className="muted small">Your postal address and the unsubscribe link are added below it when the email is sent. The footer stays last.</p>
        </>
      );
    case "columns":
      return (
        <>
          <LayoutField value={block.layout} onChange={(layout) => set({ layout })} />
          <p className="muted small">
            Columns hold other blocks; select one inside to change it. To go to fewer columns, empty the ones on the right first. On phones the
            columns stack.
          </p>
        </>
      );
    default:
      return null;
  }
}
