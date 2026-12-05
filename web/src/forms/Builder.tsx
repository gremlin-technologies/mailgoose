// The form builder (MG-152): a signup form's blocks edited the way an email
// is, in the shared editor shell (web/src/builder/). The palette lists the
// fields and content blocks; the canvas draws the form at its width, with its
// labels and words typed in place; blocks are added by a drag or a click
// (before the button), moved by a drag or Move up and Move down, and deleted
// from their frame. A selected block's properties, and the form's settings
// when nothing is selected, are in the panel on the right (MG-153). Nothing
// is saved as you go: Save sends the whole layout and the form's settings
// with its version (docs/form-builder.md, "Saving").
import {
  ArrowLeft,
  EyeOff,
  Heading as HeadingIcon,
  Image as ImageIcon,
  ListChecks,
  Mail,
  Minus,
  Monitor,
  Smartphone,
  SquareCheck,
  TextCursorInput,
  Type,
  UnfoldVertical,
  User,
  UserRound,
  type LucideIcon,
} from "lucide-react";
import { useCallback, useEffect, useState, type MouseEvent } from "react";
import { Link, useNavigate, useParams } from "react-router";

import { useApi } from "../api/context";
import { attempt, type Failure } from "../api/result";
import { DropZone } from "../builder/drag";
import { BlockFrame } from "../builder/frame";
import { Palette, type PaletteItem, type PaletteSection } from "../builder/palette";
import { EditorShell } from "../builder/shell";
import { isNoop, zoneDown, zoneUp, type Drag, type Zone } from "../builder/tree";
import { Badge, LoadFailed, Loading, PageHeader, useLoad } from "../components";
import { ConfirmDialog } from "../dialog";
import { useContactFields } from "../pages/Fields";
import { useTags, type Tag } from "../pages/Tags";
import {
  addsRequired,
  blockLabel,
  blockProblem,
  copyOf,
  insert,
  isContent,
  isField,
  layoutBody,
  marksRequired,
  maxBlocks,
  move,
  needsDetails,
  offeredTags,
  sameBlock,
  shape,
  starterBlock,
  usedKeys,
  type ContactField,
  type Form,
  type FormBlock,
  type FormBlockType,
  type PaletteNew,
} from "./blocks";
import { FormBlockView } from "./canvas";
import { Details } from "./details";
import { BlockProperties } from "./properties";
import { bodyOf, FormSettings, valuesOf, type Values } from "./settings";

type FormDrag = Drag<PaletteNew, FormBlockType>;
type Embed = { html: string };

/** The warning before a save that adds a required field to a saved form (docs/form-builder.md). */
export const requiredWarning = "Code already on your site doesn't have this field, so it will stop taking signups until you replace it.";

/** Opens a form's builder: the form, the account's tags and its contact fields. */
export function FormBuilderPage() {
  const api = useApi();
  const { id = "" } = useParams();
  const load = useCallback(() => attempt(() => api.GET("/v1/forms/{form_id}", { params: { path: { form_id: id } } })), [api, id]);
  const { state, reload } = useLoad<Form>(load);
  const tags = useTags();
  const fields = useContactFields();

  const failed = [state, tags.state, fields.state].find((s) => s.status === "failed");
  if (failed && failed.status === "failed") {
    return (
      <section className="page">
        <p className="crumb">
          <Link to="/forms">Signup forms</Link>
        </p>
        <PageHeader title="Signup form" />
        <LoadFailed
          failure={failed.failure}
          retry={() => {
            reload();
            tags.reload();
            fields.reload();
          }}
        />
      </section>
    );
  }
  if (state.status !== "ok" || tags.state.status !== "ok" || fields.state.status !== "ok") return <Loading />;
  return <Builder form={state.data} tags={tags.state.data} fields={fields.state.data} />;
}

const top = (after: string | null): Zone => ({ parent: null, column: null, after });

/** Blocks whose words are typed on the canvas are dragged by their tab, so the mouse can select words. */
const typedOn = (t: FormBlockType) => isField(t) || t === "heading" || t === "text" || t === "button";

function Builder({ form: first, tags: loadedTags, fields }: { form: Form; tags: Tag[]; fields: ContactField[] }) {
  const api = useApi();
  const navigate = useNavigate();
  // The account's tags, with any made from the tag choices panel.
  const [tags, setTags] = useState(loadedTags);
  // The form as last saved or loaded, and this page's own copy of it.
  const [saved, setSaved] = useState(first);
  const [blocks, setBlocks] = useState<FormBlock[]>(first.blocks);
  const [values, setValues] = useState<Values>(() => valuesOf(first));
  const [selected, setSelected] = useState<string>();
  // A block just added: its starter words are selected, ready to type over.
  const [fresh, setFresh] = useState<string>();
  const [drag, setDrag] = useState<FormDrag>();
  const [over, setOver] = useState<string>();
  const [pending, setPending] = useState<{ item: PaletteNew; zone?: Zone }>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const [conflict, setConflict] = useState(false);
  // The required-field warning was shown, so the next Save goes ahead.
  const [warned, setWarned] = useState(false);
  const [note, setNote] = useState<"saved" | "reloaded">();
  const [leaving, setLeaving] = useState<string>();

  const back = `/forms/${saved.id}`;
  const settings = bodyOf(values, saved.success_message);
  const dirty =
    JSON.stringify(blocks) !== JSON.stringify(saved.blocks) ||
    JSON.stringify(settings) !== JSON.stringify(bodyOf(valuesOf(saved), saved.success_message));
  const warn = !saved.draft && addsRequired(saved.blocks, blocks);
  // Nothing left to warn about (the field was taken off again): a later one warns afresh.
  if (warned && !warn) setWarned(false);

  // Closing or reloading the tab with unsaved changes asks first.
  useEffect(() => {
    if (!dirty) return;
    const ask = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", ask);
    return () => window.removeEventListener("beforeunload", ask);
  }, [dirty]);

  /** A click on a link out of the builder: with unsaved changes, it asks first. */
  function leave(e: MouseEvent<HTMLAnchorElement>, to: string) {
    if (!dirty) return;
    e.preventDefault();
    setLeaving(to);
  }

  function edit(change: (list: FormBlock[]) => FormBlock[]) {
    setNote(undefined);
    setBlocks(change);
  }

  const setBlock = (id: string, patch: Record<string, unknown>) =>
    edit((list) => list.map((b) => (b.id === id ? ({ ...b, ...patch } as FormBlock) : b)));

  function select(id?: string) {
    if (id === selected) return;
    if (id !== fresh) setFresh(undefined);
    setSelected(id);
  }

  /** Puts a new block on the form at zone (or before the button) and selects it. */
  function place(block: FormBlock, zone?: Zone) {
    setPending(undefined);
    edit((list) => insert(list, block, zone));
    setSelected(block.id);
    setFresh(block.type === "heading" || block.type === "text" || block.type === "consent" ? block.id : undefined);
  }

  function addNew(item: PaletteNew, zone?: Zone) {
    if (item.type === "email") return;
    if (blocks.length >= maxBlocks) {
      setFailure({ code: "invalid_form", message: `A form holds at most ${maxBlocks} blocks.`, hint: "Delete one to add another.", status: 0 });
      return;
    }
    setFailure(undefined);
    if (needsDetails(item)) {
      setPending({ item, zone });
      return;
    }
    place(starterBlock(item.type as Parameters<typeof starterBlock>[0]), zone);
  }

  function endDrag() {
    setDrag(undefined);
    setOver(undefined);
  }

  const accepts = (d: FormDrag, z: Zone) => d.kind === "new" || !isNoop(blocks, d.id, z, shape);

  function drop(zone: Zone) {
    const d = drag;
    endDrag();
    if (!d || busy || !accepts(d, zone)) return;
    if (d.kind === "new") addNew({ type: d.type, key: d.key }, zone);
    else edit((list) => move(list, d.id, zone));
  }

  /** Shows the form as the server has it now, dropping this page's changes. */
  function show(next: Form) {
    setSaved(next);
    setBlocks(next.blocks);
    setValues(valuesOf(next));
    setWarned(false);
    setFresh(undefined);
  }

  async function save() {
    // What the server would refuse, said in the panel's words, with its block selected.
    const wrong = blocks.find((b) => blockProblem(b));
    if (wrong) {
      setFailure({ code: "invalid_form", message: `${blockLabel(wrong, fields)}: ${blockProblem(wrong)}`, hint: "", status: 0 });
      select(wrong.id);
      return;
    }
    if (warn && !warned) {
      setWarned(true);
      return;
    }
    setBusy(true);
    setFailure(undefined);
    setNote(undefined);
    const res = await attempt(() =>
      api.PATCH("/v1/forms/{form_id}", {
        params: { path: { form_id: saved.id } },
        body: { version: saved.version, ...settings, blocks: layoutBody(blocks, saved.blocks) },
      }),
    );
    setBusy(false);
    if (!res.ok) {
      if (res.failure.code === "form_changed") setConflict(true);
      else setFailure(res.failure);
      return;
    }
    if (!res.data) return;
    setSelected(sameBlock(blocks, res.data.blocks, selected));
    show(res.data);
    setNote("saved");
  }

  async function reloadForm() {
    setBusy(true);
    setFailure(undefined);
    const res = await attempt(() => api.GET("/v1/forms/{form_id}", { params: { path: { form_id: saved.id } } }));
    setBusy(false);
    if (!res.ok) return setFailure(res.failure);
    if (!res.data) return;
    show(res.data);
    setSelected(undefined);
    setPending(undefined);
    setConflict(false);
    setNote("reloaded");
  }

  const used = usedKeys(blocks);
  const has = (t: FormBlockType) => blocks.some((b) => b.type === t);
  const onForm = "already on the form";
  const item = (key: string, n: PaletteNew, label: string, icon: LucideIcon, taken = false): PaletteItem<PaletteNew> => ({
    key,
    item: n,
    label,
    icon,
    disabled: taken,
    note: taken ? onForm : undefined,
  });
  const sections: PaletteSection<PaletteNew>[] = [
    {
      title: "Fields",
      about: "Drag one onto the form, or click to add it before the button.",
      items: [
        item("email", { type: "email" }, "Email", Mail, true),
        item("first_name", { type: "first_name" }, "First name", User, has("first_name")),
        item("last_name", { type: "last_name" }, "Last name", UserRound, has("last_name")),
        ...fields.map((f) => item(`field:${f.key}`, { type: "field", key: f.key }, f.name, TextCursorInput, used.has(f.key))),
        item("tag_choices", { type: "tag_choices" }, "Tag choices", ListChecks),
        item("consent", { type: "consent" }, "Consent", SquareCheck, has("consent")),
        item("hidden", { type: "hidden" }, "Hidden value", EyeOff),
      ],
      footer: (
        <p className="muted small">
          <Link to="/fields" onClick={(e) => leave(e, "/fields")}>
            Make a new field
          </Link>{" "}
          on the Fields page.
        </p>
      ),
    },
    {
      title: "Content",
      about: "Words and pictures around the fields.",
      items: [
        item("heading", { type: "heading" }, "Heading", HeadingIcon),
        item("text", { type: "text" }, "Text", Type),
        item("image", { type: "image" }, "Image", ImageIcon),
        item("divider", { type: "divider" }, "Divider", Minus),
        item("spacer", { type: "spacer" }, "Spacer", UnfoldVertical),
      ],
    },
  ];

  const marks = marksRequired(blocks);
  const current = selected ? blocks.find((b) => b.id === selected) : undefined;
  const zoneProps = { drag, accepts, over, setOver, onDrop: drop };

  return (
    <>
      <EditorShell
        className="form-builder"
        back={back}
        backLabel="Back to the form"
        onBack={(e) => leave(e, back)}
        title={values.name.trim() || saved.name}
        bar={
          <>
            {saved.draft && <Badge tone="warn">Draft</Badge>}
            <span className="save-state" role="status">
              {dirty ? "Unsaved changes" : note === "saved" ? "Saved" : ""}
            </span>
            <button type="button" className="button primary small" onClick={() => void save()} disabled={busy || (!dirty && !saved.draft)} aria-busy={busy}>
              {busy ? "Saving…" : warn && warned ? "Save anyway" : saved.draft ? "Save and take signups" : "Save"}
            </button>
          </>
        }
        failure={failure}
        notice={
          conflict ? (
            <div className="notice notice-error" role="alert">
              <p>This form was changed somewhere else since you opened it, so your changes weren't saved.</p>
              <p className="hint">Reload it to see it as it is now, then make your changes again. Reloading drops the changes on this page.</p>
              <div>
                <button type="button" className="button small" onClick={() => void reloadForm()} disabled={busy}>
                  Reload the form
                </button>
              </div>
            </div>
          ) : warn && warned ? (
            <div className="notice notice-warn" role="alert">
              <p>{requiredWarning}</p>
              <p className="hint">Press Save anyway to save it, then copy the new code from the form's page.</p>
            </div>
          ) : note === "reloaded" ? (
            <div className="notice notice-good" role="status">
              <p>The form has been reloaded as it is now.</p>
            </div>
          ) : undefined
        }
        palette={<Palette label="Blocks" sections={sections} busy={busy} setDrag={setDrag} endDrag={endDrag} add={(n) => addNew(n)} />}
        properties={
          current ? (
            <>
              <button type="button" className="inspector-back" onClick={() => select(undefined)}>
                <ArrowLeft size={15} aria-hidden="true" />
                Form settings
              </button>
              <BlockProperties
                key={current.id}
                block={current}
                name={blockLabel(current, fields)}
                fields={fields}
                tags={tags}
                offered={offeredTags(blocks)}
                usedKeys={used}
                set={(patch) => setBlock(current.id, patch)}
                addTag={(t) => setTags((list) => (list.some((x) => x.id === t.id) ? list : [...list, t]))}
                leave={leave}
              />
            </>
          ) : (
            <FormSettings
              values={values}
              tags={tags}
              set={(patch) => {
                setNote(undefined);
                setValues((v) => ({ ...v, ...patch }));
              }}
              leave={leave}
            />
          )
        }
        dragging={!!drag}
        setOver={setOver}
        onDrop={drop}
        deselect={() => select(undefined)}
      >
        {pending && (
          <div className="details-wrap" onClick={(e) => e.stopPropagation()}>
            <Details
              key={`${pending.item.type}:${pending.item.key ?? ""}`}
              item={pending.item}
              fields={fields}
              tags={tags}
              usedKeys={used}
              offered={offeredTags(blocks)}
              cancel={() => setPending(undefined)}
              add={(b) => place(b, pending.zone)}
              leave={leave}
            />
          </div>
        )}
        <div
          className={`canvas fb-canvas${drag ? " dragging" : ""}`}
          style={{ maxWidth: `calc(${values.width}px + 2.5rem)` }}
          aria-busy={busy}
          aria-label="Form content"
          role="list"
        >
          <DropZone zone={top(null)} {...zoneProps} />
          {blocks.map((b) => {
            const up = zoneUp(blocks, b.id, shape);
            const down = zoneDown(blocks, b.id, shape);
            const label = blockLabel(b, fields);
            return (
              <div key={b.id} role="listitem">
                <BlockFrame
                  id={b.id}
                  type={b.type}
                  label={label}
                  busy={busy}
                  selected={selected === b.id}
                  moving={drag?.kind === "move" && drag.id === b.id}
                  select={() => select(b.id)}
                  setDrag={setDrag}
                  endDrag={endDrag}
                  locked={b.type === "button" ? { title: "Button, locked: it stays last" } : undefined}
                  dragByTab={typedOn(b.type)}
                  hide={{ duplicate: !isContent(b.type), delete: b.type === "email" }}
                  up={up && (() => edit((list) => move(list, b.id, up)))}
                  down={down && (() => edit((list) => move(list, b.id, down)))}
                  duplicate={isContent(b.type) ? () => place(copyOf(b), top(b.id)) : undefined}
                  remove={
                    b.type === "email"
                      ? undefined
                      : async () => {
                          edit((list) => list.filter((x) => x.id !== b.id));
                          if (selected === b.id) setSelected(undefined);
                          return true;
                        }
                  }
                >
                  <FormBlockView
                    block={b}
                    name={label}
                    fields={fields}
                    tags={tags}
                    marks={marks}
                    active={selected === b.id}
                    fresh={fresh === b.id}
                    select={() => select(b.id)}
                    set={(patch) => setBlock(b.id, patch)}
                  />
                </BlockFrame>
                {b.type !== "button" && <DropZone zone={top(b.id)} {...zoneProps} />}
              </div>
            );
          })}
        </div>
        <SavedPreview formId={saved.id} version={saved.version} />
      </EditorShell>
      {leaving && (
        <ConfirmDialog
          title="Leave without saving?"
          action="Leave without saving"
          busyAction="Leaving…"
          danger
          onClose={() => setLeaving(undefined)}
          onConfirm={async () => {
            void navigate(leaving);
            return undefined;
          }}
        >
          <p>Your changes to this form aren't saved yet. If you leave now, they're lost.</p>
        </ConfirmDialog>
      )}
    </>
  );
}

const previewWidths = { desktop: 600, mobile: 360 } as const;

/** The saved form's own embed code in a sandboxed frame, at a desktop or a phone's width. */
function SavedPreview({ formId, version }: { formId: string; version: number }) {
  const api = useApi();
  const [width, setWidth] = useState<keyof typeof previewWidths>("desktop");
  const load = useCallback(
    () => attempt(() => api.GET("/v1/forms/{form_id}/embed", { params: { path: { form_id: formId } } })),
    // version: a saved change shows on the next look.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [api, formId, version],
  );
  const { state } = useLoad<Embed>(load);
  return (
    <section className="fb-preview" aria-label="Preview" onClick={(e) => e.stopPropagation()}>
      <div className="fb-preview-head">
        <h2>Preview</h2>
        <div className="segmented row" role="group" aria-label="Preview width">
          {(
            [
              ["desktop", "Desktop", Monitor],
              ["mobile", "Mobile", Smartphone],
            ] as const
          ).map(([w, label, Icon]) => (
            <button key={w} type="button" className="button small" aria-pressed={width === w} onClick={() => setWidth(w)}>
              <Icon size={15} aria-hidden="true" />
              {label}
            </button>
          ))}
        </div>
      </div>
      <p className="muted small">The saved form as your site shows it, {previewWidths[width]} pixels wide. Save to see your changes here.</p>
      {state.status === "ok" ? (
        <iframe title="Form preview" sandbox="" srcDoc={state.data.html} className="form-preview" style={{ width: previewWidths[width] }} />
      ) : state.status === "failed" ? (
        <p className="muted small">The preview couldn't be loaded.</p>
      ) : (
        <p className="muted small">Loading the preview…</p>
      )}
    </section>
  );
}
