// Properties panel inputs shared by the email designer and the form builder
// (MG-151): a whole number, a color and an alignment.
import { useState } from "react";

/**
 * A whole number between min and max. It reports only numbers in range (or
 * null when nullable and empty), so a half-typed value is never saved.
 */
export function NumberField({
  label,
  value,
  min,
  max,
  nullable = false,
  hint,
  onChange,
}: {
  label: string;
  value: number | null;
  min: number;
  max: number;
  nullable?: boolean;
  hint?: string;
  onChange: (v: number | null) => void;
}) {
  const [text, setText] = useState(value === null ? "" : String(value));
  const [seen, setSeen] = useState(value);
  if (seen !== value) {
    // The value changed from outside (a reload); show it.
    setSeen(value);
    setText(value === null ? "" : String(value));
  }
  const n = Number(text);
  const ok = (text.trim() === "" && nullable) || (/^\d+$/.test(text.trim()) && n >= min && n <= max);
  return (
    <label className="field">
      <span>{label}</span>
      <input
        inputMode="numeric"
        value={text}
        aria-invalid={!ok}
        onChange={(e) => {
          const t = e.target.value;
          setText(t);
          const v = Number(t);
          if (t.trim() === "" && nullable) {
            setSeen(null);
            onChange(null);
          } else if (/^\d+$/.test(t.trim()) && v >= min && v <= max) {
            setSeen(v);
            onChange(v);
          }
        }}
      />
      {ok ? hint && <small className="muted">{hint}</small> : <small className="field-error">A whole number from {min} to {max}{nullable ? ", or empty" : ""}.</small>}
    </label>
  );
}

export function ColorField({ label, value, onChange }: { label: string; value: string; onChange: (v: string) => void }) {
  return (
    <label className="field color-field">
      <span>{label}</span>
      <input type="color" value={value} onChange={(e) => onChange(e.target.value)} />
    </label>
  );
}

const aligns = ["left", "center", "right"] as const;
export type Align = (typeof aligns)[number];

export function AlignField({ value, onChange }: { value: Align; onChange: (v: Align) => void }) {
  return (
    <fieldset className="field align-field">
      <legend>Alignment</legend>
      <div className="row">
        {aligns.map((a) => (
          <label key={a} className="choice">
            <input type="radio" name="align" checked={value === a} onChange={() => onChange(a)} />
            {a[0].toUpperCase() + a.slice(1)}
          </label>
        ))}
      </div>
    </fieldset>
  );
}
