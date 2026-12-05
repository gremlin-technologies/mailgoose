import {
  ArrowLeft,
  Columns2,
  Heading as HeadingIcon,
  Image as ImageIcon,
  Lock,
  Minus,
  Monitor,
  PencilRuler,
  RectangleHorizontal,
  Share2,
  Smartphone,
  Type,
  UnfoldVertical,
  type LucideIcon,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { useParams } from "react-router";

import { useApi } from "../api/context";
import { attempt, type Failure, type Result } from "../api/result";
import type { components } from "../api/schema";
import { DropZone } from "../builder/drag";
import { BlockFrame } from "../builder/frame";
import { base64, maxImageBytes } from "../builder/image";
import { InlineText, RichText } from "../builder/inline";
import { Palette, type PaletteSection } from "../builder/palette";
import { EditorShell, ViewSwitch, type View } from "../builder/shell";
import { LoadFailed, Loading, useLoad } from "../components";
import {
  blockLabels,
  canDrop,
  columnLabel,
  columnLayouts,
  copyOf,
  findBlock,
  layoutGrid,
  layoutLabel,
  locate,
  needsDetails,
  paletteTypes,
  placeOf,
  starterBlock,
  zoneDown,
  zoneUp,
  type Block,
  type BlockDocument,
  type BlockType,
  type ColumnLayout,
  type Drag,
  type NewBlock,
  type PaletteType,
  type Zone,
} from "./blocks";
import { Preview, type Width } from "./Preview";
import { EMAIL, saveSettings, saveText, useAutosave } from "./autosave";
import { backLabel, SaveAndExit, useReturnTo } from "./exit";
import { MergeTags } from "./fields";
import { HtmlEditor } from "./HtmlEditor";
import { LayoutGlyph } from "./layout";
import { MergeFieldsProvider } from "./mergefields";
import { BlockProperties, EmailProperties, type Settings } from "./properties";
import { EmailUsage } from "./usage";
import { networkNames, networks, SocialCanvas, type Network } from "./social";

type Email = components["schemas"]["Email"];

type Mode = "design" | Width;

const blockIcons: Record<BlockType, LucideIcon> = {
  heading: HeadingIcon,
  text: Type,
  image: ImageIcon,
  button: RectangleHorizontal,
  divider: Minus,
  spacer: UnfoldVertical,
  columns: Columns2,
  social: Share2,
  footer: Lock,
};

/**
 * The email designer: a block palette, a canvas you drag blocks onto and
 * type on, and a properties panel for the selected block or the email's
 * settings. Edits save themselves a moment after the last one.
 */
export function Designer() {
  const { id = "" } = useParams();
  const api = useApi();
  const load = useCallback(() => attempt(() => api.GET("/v1/emails/{email_id}", { params: { path: { email_id: id } } })), [api, id]);
  const { state, reload, replace } = useLoad<Email>(load);

  if (state.status === "loading") return <Loading />;
  if (state.status === "failed") return <LoadFailed failure={state.failure} retry={reload} />;
  // The account's contact fields are merge tags too (MG-133).
  return (
    <MergeFieldsProvider>
      {state.data.kind === "html" ? (
        <HtmlEditor email={state.data} replace={replace} reload={reload} />
      ) : (
        <BlockDesigner email={state.data} replace={replace} reload={reload} />
      )}
    </MergeFieldsProvider>
  );
}

/** Every block id in a document, columns' contents too. */
function idsOf(doc: BlockDocument): Set<string> {
  const ids = new Set<string>();
  for (const b of doc.blocks) {
    ids.add(b.id);
    if (b.type === "columns") for (const col of b.columns) for (const inner of col.blocks) ids.add(inner.id);
  }
  return ids;
}

/** What the palette adds: a block type, and a columns block's layout. */
type PaletteNew = { type: PaletteType; layout?: ColumnLayout };

/** The palette: the blocks, then the column layouts in a section of their own. */
const paletteSections: PaletteSection<PaletteNew>[] = [
  {
    title: "Blocks",
    about: "Drag one onto the email, or click to add it at the end.",
    items: paletteTypes
      .filter((type) => type !== "columns")
      .map((type) => ({ key: type, item: { type }, icon: blockIcons[type], label: blockLabels[type] })),
  },
  {
    title: "Columns",
    about: "Lay blocks out side by side. Columns stack on phones.",
    className: "palette-layouts",
    itemClassName: "palette-layout",
    items: columnLayouts.map((layout) => ({
      key: layout,
      item: { type: "columns", layout },
      glyph: <LayoutGlyph layout={layout} />,
      shown: layout,
      name: `Add ${layoutLabel(layout)} layout`,
    })),
  },
];

const views: View<Mode>[] = [
  { mode: "design", label: "Design", icon: PencilRuler, short: "Design" },
  { mode: "desktop", label: "Desktop preview", icon: Monitor, short: "Desktop" },
  { mode: "mobile", label: "Mobile preview", icon: Smartphone, short: "Mobile" },
];

function BlockDesigner({ email, replace, reload }: { email: Email; replace: (e: Email) => void; reload: () => void }) {
  const api = useApi();
  const [drag, setDrag] = useState<Drag>();
  const [over, setOver] = useState<string>();
  const [pending, setPending] = useState<{ type: "image" | "button" | "social"; zone?: Zone }>();
  const [selected, setSelected] = useState<string>();
  // A block just added: it is selected, and its words are ready to type over.
  const [fresh, setFresh] = useState<string>();
  const [mode, setMode] = useState<Mode>("design");
  const before = useRef<Set<string>>(undefined);

  const path = { email_id: email.id };
  const doc = email.document as BlockDocument;

  const emailOf = async <T extends { email: Email }>(p: Promise<Result<T | undefined>>): Promise<Result<Email | undefined>> => {
    const res = await p;
    return res.ok ? { ok: true, data: res.data?.email } : res;
  };

  const back = useReturnTo();
  const { failure, setFailure, busy, drafts, save, edit, flush, run, saveNow } = useAutosave({
    email,
    replace,
    reload,
    send: (key, fields, v) =>
      key === EMAIL
        ? saveSettings(api, email.id, fields, v)
        : emailOf(
            attempt(() =>
              api.PATCH("/v1/emails/{email_id}/blocks/{block_id}", {
                params: { path: { ...path, block_id: key } },
                // The spec types fields as any object; each block type takes its own.
                body: { version: v, fields: fields as Record<string, never> },
              }),
            ),
          ),
  });

  // After an add, the one id that wasn't there before is the new block: select it.
  useEffect(() => {
    const had = before.current;
    if (!had) return;
    const added = [...idsOf(doc)].find((id) => !had.has(id));
    if (!added) return;
    before.current = undefined;
    setSelected(added);
    setFresh(added);
  }, [doc]);

  const add = async (block: NewBlock, zone?: Zone) => {
    before.current = idsOf(doc);
    const ok = await run((v) =>
      emailOf(
        attempt(() =>
          api.POST("/v1/emails/{email_id}/blocks", {
            params: { path },
            body: { version: v, block, ...(zone ? placeOf(zone) : {}) },
          }),
        ),
      ),
    );
    if (!ok) before.current = undefined;
    return ok;
  };

  const move = (blockId: string, zone: Zone) =>
    run((v) =>
      emailOf(
        attempt(() =>
          api.POST("/v1/emails/{email_id}/blocks/{block_id}/move", {
            params: { path: { ...path, block_id: blockId } },
            body: { version: v, ...placeOf(zone) },
          }),
        ),
      ),
    );

  const remove = async (blockId: string) => {
    const ok = await run((v) =>
      attempt(() =>
        api.DELETE("/v1/emails/{email_id}/blocks/{block_id}", {
          params: { path: { ...path, block_id: blockId }, query: { version: v } },
        }),
      ),
    );
    if (ok && selected === blockId) setSelected(undefined);
    return ok;
  };

  function select(blockId?: string) {
    if (blockId === selected) return;
    void flush();
    setSelected(blockId);
  }

  /** A block with its unsaved edits. */
  const view = <B extends Block>(b: B): B => (drafts[b.id] ? ({ ...b, ...drafts[b.id] } as B) : b);
  const settings = { ...doc.settings, ...drafts[EMAIL] } as Settings;
  const name = (drafts[EMAIL]?.name as string | undefined) ?? email.name;
  const current = selected ? findBlock(doc, selected) : undefined;

  /** A new block from the palette, at zone or (with none) last before the footer. */
  function addNew(type: PaletteType, zone?: Zone, layout?: ColumnLayout) {
    if (needsDetails(type)) {
      setPending({ type, zone });
      return;
    }
    void add(starterBlock(type, layout), zone);
  }

  function endDrag() {
    setDrag(undefined);
    setOver(undefined);
  }

  function drop(zone: Zone) {
    const d = drag;
    endDrag();
    if (!d || busy || !canDrop(d, zone, doc)) return;
    if (d.kind === "new") addNew(d.type, zone, d.layout);
    else void move(d.id, zone);
  }

  const zoneProps = { drag, accepts: (d: Drag, z: Zone) => canDrop(d, z, doc), over, setOver, onDrop: drop };
  const top = doc.blocks;
  const frame = (b: Block) => {
    const up = zoneUp(doc, b.id);
    const down = zoneDown(doc, b.id);
    // The copy lands right after the block, in its own list.
    const at = locate(doc, b.id);
    const here: Zone = { parent: at?.parent ?? null, column: at?.column ?? null, after: b.id };
    return {
      id: b.id,
      type: b.type,
      label: blockLabels[b.type],
      busy,
      selected: selected === b.id,
      moving: drag?.kind === "move" && drag.id === b.id,
      select: () => select(b.id),
      setDrag,
      endDrag,
      // The footer stays last.
      locked: b.type === "footer" ? { title: "Footer, locked: it stays last" } : undefined,
      // Blocks you type on are dragged by their tab, so the mouse can select words.
      dragByTab: b.type === "heading" || b.type === "text" || b.type === "button",
      up: up && (() => void move(b.id, up)),
      down: down && (() => void move(b.id, down)),
      duplicate: () => void add(copyOf(view(b)), here),
      remove: () => remove(b.id),
      deleteLabel: b.type === "columns" ? "Delete with its contents" : "Delete block",
    };
  };
  const content = (b: Block) => (
    <BlockView
      block={view(b)}
      active={selected === b.id}
      fresh={fresh === b.id}
      select={() => select(b.id)}
      set={(fields) => edit(b.id, fields)}
    />
  );

  return (
    <EditorShell
      back={back}
      backLabel={backLabel(back)}
      title={name || email.name}
      bar={
        <>
          <span className={`save-state save-${save}`} role="status">
            {saveText[save]}
          </span>
          <ViewSwitch
            views={views}
            mode={mode}
            choose={(m) => {
              void flush();
              setMode(m);
            }}
          />
          <SaveAndExit saveNow={saveNow} />
        </>
      }
      failure={failure}
      preview={mode !== "design" ? <Preview emailId={email.id} width={mode} version={email.version} /> : undefined}
      palette={
        <Palette
          label="Blocks"
          sections={paletteSections}
          busy={busy}
          setDrag={setDrag}
          endDrag={endDrag}
          add={(n) => addNew(n.type, undefined, n.layout)}
        />
      }
      properties={
        current ? (
          <>
            <button type="button" className="inspector-back" onClick={() => select(undefined)}>
              <ArrowLeft size={15} aria-hidden="true" />
              Email settings
            </button>
            <BlockProperties block={view(current)} set={(f) => edit(current.id, f)} />
          </>
        ) : (
          <>
            <EmailProperties name={name} settings={settings} set={(f) => edit(EMAIL, f)} />
            <EmailUsage email={email} />
          </>
        )
      }
      canvasStyle={{ background: settings.background_color }}
      dragging={!!drag}
      setOver={setOver}
      onDrop={drop}
      deselect={() => select(undefined)}
    >
      {pending && (
        <div className="details-wrap" onClick={(e) => e.stopPropagation()}>
          <Details
            type={pending.type}
            busy={busy}
            cancel={() => setPending(undefined)}
            add={async (block) => {
              if (await add(block, pending.zone)) setPending(undefined);
            }}
            setFailure={setFailure}
          />
        </div>
      )}
      <div
        className={`canvas${drag ? " dragging" : ""}`}
        style={{ maxWidth: settings.content_width }}
        aria-busy={busy}
        aria-label="Email content"
        role="list"
      >
        <DropZone zone={{ parent: null, column: null, after: null }} {...zoneProps} />
        {top.map((b) => (
          <div key={b.id} role="listitem">
            <BlockFrame {...frame(b)}>
              {b.type === "columns" ? (
                <div className="canvas-columns" style={{ gridTemplateColumns: layoutGrid(view(b).layout, b.columns.length) }}>
                  {b.columns.map((col, c) => (
                    <div
                      key={c}
                      className="canvas-column"
                      // A list needs items; an empty column is a group until it has some.
                      role={col.blocks.length === 0 ? "group" : "list"}
                      aria-label={columnLabel(c, b.columns.length)}
                    >
                      <DropZone zone={{ parent: b.id, column: c, after: null }} fill={col.blocks.length === 0} {...zoneProps} />
                      {(col.blocks as Block[]).map((inner) => (
                        <div key={inner.id} role="listitem">
                          <BlockFrame {...frame(inner)}>{content(inner)}</BlockFrame>
                          <DropZone zone={{ parent: b.id, column: c, after: inner.id }} {...zoneProps} />
                        </div>
                      ))}
                    </div>
                  ))}
                </div>
              ) : (
                content(b)
              )}
            </BlockFrame>
            {b.type !== "footer" && <DropZone zone={{ parent: null, column: null, after: b.id }} {...zoneProps} />}
          </div>
        ))}
      </div>
    </EditorShell>
  );
}

const align = (a: string | undefined) => ({ textAlign: (a ?? "left") as "left" | "center" | "right" });

/**
 * How a block looks in the email, near enough to design with. A heading, a
 * text block and a button's words are typed right here.
 */
function BlockView({
  block,
  active,
  fresh,
  select,
  set,
}: {
  block: Block;
  active: boolean;
  fresh: boolean;
  select: () => void;
  set: (fields: Record<string, unknown>) => void;
}) {
  switch (block.type) {
    case "heading":
      return (
        <InlineText
          as={`h${block.level}` as "h1" | "h2" | "h3"}
          className="canvas-heading"
          style={align(block.align)}
          value={block.text}
          placeholder="Heading"
          // An emptied heading is an empty h1-h3 (the CSS placeholder isn't part of its
          // accessible name), so it gets one until it has words again.
          ariaLabel={block.text.trim() ? undefined : "Empty heading"}
          autoFocus={fresh}
          onFocus={select}
          onChange={(text) => set({ text })}
        />
      );
    case "text":
      return (
        <RichText
          value={block.text}
          active={active}
          style={align(block.align)}
          autoFocus={fresh}
          onFocus={select}
          onChange={(text) => set({ text })}
          Inserter={MergeTags}
        />
      );
    case "image":
      return (
        <div style={align(block.align)}>
          <img className="canvas-image" src={block.src} alt={block.alt} width={block.width ?? undefined} draggable={false} />
        </div>
      );
    case "button":
      return (
        <div style={align(block.align)}>
          <InlineText
            className="canvas-button"
            style={{ background: block.background_color, color: block.text_color }}
            value={block.text}
            label="Button text"
            placeholder="Button"
            onFocus={select}
            onChange={(text) => set({ text })}
          />
        </div>
      );
    case "divider":
      return <hr className="canvas-divider" style={{ borderTop: `${block.thickness}px solid ${block.color}` }} />;
    case "spacer":
      return <div className="canvas-spacer" style={{ height: block.height }} />;
    case "social":
      return <SocialCanvas block={block} />;
    case "footer":
      return (
        <div className="canvas-footer">
          {block.text && <p>{block.text}</p>}
          <p>Your postal address and an unsubscribe link go here when it's sent.</p>
        </div>
      );
    default:
      return null;
  }
}

/** What an image, button or social block needs before it can be added. */
function Details({
  type,
  busy,
  cancel,
  add,
  setFailure,
}: {
  type: "image" | "button" | "social";
  busy: boolean;
  cancel: () => void;
  add: (block: NewBlock) => Promise<void>;
  setFailure: (f?: Failure) => void;
}) {
  const api = useApi();
  const [file, setFile] = useState<File>();
  const [url, setUrl] = useState("");
  const [alt, setAlt] = useState("");
  const [text, setText] = useState("");
  const [network, setNetwork] = useState<Network>("website");
  const [uploading, setUploading] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setFailure(undefined);
    if (type === "button") return add({ type, text: text.trim(), href: url.trim() });
    if (type === "social") return add({ type, links: [{ network, url: url.trim() }] });
    let src = url.trim();
    if (file) {
      if (file.size > maxImageBytes) {
        setFailure({ code: "invalid_image", message: "The image is over 5 MB.", hint: "Resize or compress it, then try again.", status: 0 });
        return;
      }
      setUploading(true);
      const res = await attempt(async () =>
        api.POST("/v1/images", { body: { data: await base64(file), file_name: file.name } }),
      );
      setUploading(false);
      if (!res.ok) return setFailure(res.failure);
      src = res.data?.url ?? "";
    }
    if (!src) {
      setFailure({ code: "invalid_image", message: "Choose an image to upload, or give its web address.", hint: "", status: 0 });
      return;
    }
    return add({ type, src, alt: alt.trim() });
  }

  const title = type === "image" ? "Add an image" : type === "button" ? "Add a button" : "Add social links";
  return (
    <form className="panel stack details" onSubmit={submit} aria-label={title}>
      <h2>{title}</h2>
      {type === "image" && (
        <>
          <label className="field">
            <span>Upload a picture (JPEG, PNG, GIF or WebP, up to 5 MB)</span>
            <input type="file" accept="image/jpeg,image/png,image/gif,image/webp" onChange={(e) => setFile(e.target.files?.[0])} />
          </label>
          <label className="field">
            <span>Or its web address</span>
            <input type="url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://" disabled={!!file} />
          </label>
          <label className="field">
            <span>Alt text, for people who can't see it</span>
            <input value={alt} onChange={(e) => setAlt(e.target.value)} maxLength={500} />
          </label>
        </>
      )}
      {type === "button" && (
        <>
          <label className="field">
            <span>Button text</span>
            <input value={text} onChange={(e) => setText(e.target.value)} maxLength={100} required placeholder="See the menu" />
          </label>
          <label className="field">
            <span>Link</span>
            <input value={url} onChange={(e) => setUrl(e.target.value)} required placeholder="https://" maxLength={2000} />
          </label>
        </>
      )}
      {type === "social" && (
        <>
          <label className="field">
            <span>Network</span>
            <select value={network} onChange={(e) => setNetwork(e.target.value as Network)}>
              {networks.map((n) => (
                <option key={n} value={n}>
                  {networkNames[n]}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span>Profile address</span>
            <input type="url" value={url} onChange={(e) => setUrl(e.target.value)} required placeholder="https://" maxLength={2000} />
          </label>
        </>
      )}
      <div className="row">
        <button type="submit" className="button primary" disabled={busy || uploading}>
          {uploading ? "Uploading…" : "Add block"}
        </button>
        <button type="button" className="button" onClick={cancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}

