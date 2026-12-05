// The automation flowchart (MG-145, docs/automations.md "The builder"): the
// draft drawn top to bottom as React DOM cards in nested flexbox columns (a
// path is a column; an if/else puts its Yes and No paths side by side), with
// small inline SVG connectors between them. No canvas and no graph library.
// It's read-only here; clicking a card selects it, for MG-146's settings
// panel, and the selection is the caller's (selected, onSelect).
import { Mail, Minus, Plus, Split, TagIcon, TagX, Timer, Zap, type LucideIcon } from "lucide-react";
import {
  Fragment,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";

import type { Trigger } from "./automation";
import {
  clampZoom,
  fitZoom,
  flowMoves,
  stepPlace,
  stepWords,
  triggerWords,
  zoomStep,
  type CardWords,
  type Definition,
  type FlowItem,
  type FlowRefs,
  type Moves,
  type Part,
  type Problem,
  type Step,
} from "./flow";

type Props = {
  definition: Definition;
  refs: FlowRefs;
  problems: Problem[];
  /** The selected card, or null for none. */
  selected: FlowItem | null;
  onSelect: (item: FlowItem | null) => void;
};

/** What every card needs from the chart: selection, problems, the words' lookups and focus moves. */
type Chart = {
  refs: FlowRefs;
  problems: Problem[];
  steps: Step[];
  selected: FlowItem | null;
  onSelect: (item: FlowItem | null) => void;
  moves: Map<FlowItem, Moves>;
  register: (item: FlowItem, el: HTMLButtonElement | null) => void;
  focus: (item: FlowItem | undefined) => boolean;
};

const icons: Record<Step["type"], LucideIcon> = {
  send_email: Mail,
  wait: Timer,
  add_tag: TagIcon,
  remove_tag: TagX,
  branch: Split,
};

/** The automation's draft as a flowchart, with zoom controls, in a pannable viewport. */
export function Flowchart({ definition, refs, problems, selected, onSelect }: Props) {
  const moves = useMemo(() => flowMoves(definition), [definition]);
  const cards = useRef(new Map<FlowItem, HTMLButtonElement>());
  const register = useCallback((item: FlowItem, el: HTMLButtonElement | null) => {
    if (el) cards.current.set(item, el);
    else cards.current.delete(item);
  }, []);
  const focus = useCallback((item: FlowItem | undefined) => {
    const el = item === undefined ? undefined : cards.current.get(item);
    if (!el) return false;
    el.focus();
    el.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    return true;
  }, []);
  const chart: Chart = { refs, problems, steps: definition.steps, selected, onSelect, moves, register, focus };

  return (
    <Viewport>
      <TriggerCard trigger={definition.trigger} chart={chart} />
      <Path steps={definition.steps} side="main" chart={chart} />
      {definition.steps.length === 0 && (
        <p className="flow-hint muted small">{definition.trigger ? "Next, add an email." : "Start with a trigger, then add an email."}</p>
      )}
    </Viewport>
  );
}

/**
 * The chart's frame: a dotted area the chart sits centred in, zoomed with
 * −, +, Fit or Ctrl/⌘ and the wheel (a CSS scale), panned by the page's own
 * scrolling and by dragging empty space. A chart wider than the frame
 * scrolls sideways inside it, never the page.
 */
function Viewport({ children }: { children: ReactNode }) {
  const frame = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const [scale, setScale] = useState(1);
  const [size, setSize] = useState<{ w: number; h: number } | null>(null);
  const [dragging, setDragging] = useState(false);
  const drag = useRef<{ x: number; y: number } | null>(null);

  // The chart's own size, unscaled, so the box around it can take the
  // scaled size and the frame scrolls over exactly the drawn chart.
  useLayoutEffect(() => {
    const el = inner.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const measure = () => setSize({ w: el.offsetWidth, h: el.offsetHeight });
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Ctrl/⌘ and the wheel (and a trackpad's pinch, which sends the same)
  // zoom the chart rather than the page; a plain wheel scrolls as ever.
  useEffect(() => {
    const el = frame.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      if (!e.ctrlKey && !e.metaKey) return;
      e.preventDefault();
      setScale((s) => clampZoom(Math.round(s * Math.exp(-e.deltaY * 0.002) * 100) / 100));
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
  }, []);

  function fit() {
    const el = frame.current;
    if (!el || !size) return setScale(1);
    const style = getComputedStyle(el);
    const padX = parseFloat(style.paddingLeft) + parseFloat(style.paddingRight) || 0;
    const padY = parseFloat(style.paddingTop) + parseFloat(style.paddingBottom) || 0;
    const top = Math.max(0, el.getBoundingClientRect().top);
    setScale(fitZoom(size, { w: el.clientWidth - padX, h: window.innerHeight - top - padY }));
  }

  // Dragging empty space with the mouse pans: sideways inside the frame,
  // up and down by scrolling the page. Touch scrolls natively already.
  function down(e: ReactPointerEvent<HTMLDivElement>) {
    if (e.pointerType !== "mouse" || e.button !== 0) return;
    if ((e.target as Element).closest("button, a, input, select, textarea")) return;
    drag.current = { x: e.clientX, y: e.clientY };
    e.currentTarget.setPointerCapture?.(e.pointerId);
    setDragging(true);
  }
  function move(e: ReactPointerEvent<HTMLDivElement>) {
    const from = drag.current;
    if (!from) return;
    e.currentTarget.scrollLeft -= e.clientX - from.x;
    window.scrollBy(0, from.y - e.clientY);
    drag.current = { x: e.clientX, y: e.clientY };
  }
  function up(e: ReactPointerEvent<HTMLDivElement>) {
    if (!drag.current) return;
    drag.current = null;
    e.currentTarget.releasePointerCapture?.(e.pointerId);
    setDragging(false);
  }

  const percent = `${Math.round(scale * 100)}%`;
  return (
    <section className="flow" aria-label="Flowchart">
      <div className="flow-tools" role="group" aria-label="Zoom">
        <button type="button" className="button small" aria-label="Zoom out" onClick={() => setScale((s) => zoomStep(s, -1))}>
          <Minus size={16} strokeWidth={1.75} aria-hidden="true" />
        </button>
        <span className="flow-zoom small" aria-live="polite">
          <span className="visually-hidden">Zoom </span>
          {percent}
        </span>
        <button type="button" className="button small" aria-label="Zoom in" onClick={() => setScale((s) => zoomStep(s, 1))}>
          <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
        </button>
        <button type="button" className="button small" onClick={fit}>
          Fit
        </button>
      </div>
      <div
        ref={frame}
        className={dragging ? "flow-frame dragging" : "flow-frame"}
        data-testid="flow-frame"
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerCancel={up}
      >
        <div className="flow-sizer" style={size ? { width: size.w * scale, height: size.h * scale } : undefined}>
          <div
            ref={inner}
            className="flow-chart"
            data-testid="flow-chart"
            style={{ transform: `scale(${scale})`, ...(size ? { position: "absolute", top: 0, left: 0 } : {}) }}
          >
            {children}
          </div>
        </div>
      </div>
    </section>
  );
}

/** A connector between two cards: a short vertical line, hidden from screen readers. */
function Line({ short }: { short?: boolean }) {
  const h = short ? 16 : 24;
  return (
    <svg className="flow-line" width="2" height={h} viewBox={`0 0 2 ${h}`} aria-hidden="true" focusable="false">
      <line x1="1" y1="0" x2="1" y2={h} />
    </svg>
  );
}

/** The top of an if/else's path: half of the line across, then down to the path. */
function SplitLine({ side }: { side: "yes" | "no" }) {
  return (
    <svg className="flow-split" viewBox="0 0 100 16" preserveAspectRatio="none" aria-hidden="true" focusable="false">
      <path d={side === "yes" ? "M100 1 H50 V16" : "M0 1 H50 V16"} vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

function Words({ parts }: { parts: Part[] }) {
  return <>{parts.map((p, i) => (typeof p === "string" ? <Fragment key={i}>{p}</Fragment> : <strong key={i}>{p.strong}</strong>))}</>;
}

/** Arrow keys move focus along the chart; Escape clears the selection. */
function onCardKey(item: FlowItem, chart: Chart) {
  return (e: KeyboardEvent<HTMLButtonElement>) => {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    const m = chart.moves.get(item) ?? {};
    const to = { ArrowUp: m.up, ArrowDown: m.down, ArrowLeft: m.left, ArrowRight: m.right }[e.key];
    if (e.key === "Escape" && chart.selected !== null) {
      e.preventDefault();
      chart.onSelect(null);
      return;
    }
    if (to !== undefined && chart.focus(to)) e.preventDefault();
  };
}

/**
 * One card's button. Its name is its place and its words ("Step 3, Send
 * email Welcome"), read from its own text, so what's seen is what's heard.
 */
function Card({
  item,
  place,
  words,
  icon: Icon,
  pill,
  chart,
  className = "",
}: {
  item: FlowItem;
  place: string;
  words: CardWords;
  icon: LucideIcon;
  pill?: boolean;
  chart: Chart;
  className?: string;
}) {
  const problem = chart.problems.some((p) => (item === "trigger" ? p.step_id === null : p.step_id === item));
  const selected = chart.selected === item;
  const classes = [pill ? "flow-pill" : "flow-card", className, selected ? "selected" : "", words.note ? "unset" : ""]
    .filter(Boolean)
    .join(" ");
  const { register } = chart;
  const ref = useCallback((el: HTMLButtonElement | null) => register(item, el), [register, item]);
  return (
    <button
      ref={ref}
      type="button"
      className={classes}
      aria-pressed={selected}
      data-item={item}
      onClick={() => chart.onSelect(item)}
      onKeyDown={onCardKey(item, chart)}
    >
      {/* Each part's own spaces are trimmed when the name is worked out, so they sit between parts. */}
      <span className="visually-hidden">{place},</span>{" "}
      <span className="flow-icon" aria-hidden="true">
        <Icon size={pill ? 14 : 18} strokeWidth={1.75} />
      </span>
      <span className="flow-words">
        {item !== "trigger" && (
          <>
            <span className={pill ? "visually-hidden" : "flow-kind"}>{words.kind}</span>
            {words.note && <span className="visually-hidden">,</span>}{" "}
          </>
        )}
        <span className="flow-sentence">
          <Words parts={words.sentence} />
        </span>
      </span>
      {problem && (
        <>
          <span className="flow-dot" aria-hidden="true" />
          <span className="visually-hidden">, needs a fix</span>
        </>
      )}
    </button>
  );
}

function TriggerCard({ trigger, chart }: { trigger: Trigger | null; chart: Chart }) {
  return (
    <Card
      item="trigger"
      place="Trigger"
      words={triggerWords(trigger, chart.refs)}
      icon={Zap}
      chart={chart}
      className={trigger ? "trigger" : "trigger empty"}
    />
  );
}

/**
 * One path: its steps as an ordered list, each under a connector, then the
 * End pill, unless it ends in an if/else, whose own paths end on their own.
 */
function Path({ steps, side, chart }: { steps: Step[]; side: "main" | "yes" | "no"; chart: Chart }) {
  const last = steps[steps.length - 1];
  return (
    <>
      {steps.length > 0 && (
        <ol className="flow-path">
          {steps.map((s, i) => (
            <li key={s.id} className="flow-item">
              <Line />
              <StepCard step={s} place={stepPlace(side, i)} chart={chart} />
            </li>
          ))}
        </ol>
      )}
      {last?.type !== "branch" && (
        <>
          <Line />
          <span className="flow-end">End</span>
        </>
      )}
    </>
  );
}

function StepCard({ step, place, chart }: { step: Step; place: string; chart: Chart }) {
  const words = stepWords(step, chart.refs, chart.problems, chart.steps);
  const card = <Card item={step.id} place={place} words={words} icon={icons[step.type]} pill={step.type === "wait"} chart={chart} />;
  if (step.type !== "branch") return card;
  return (
    <>
      {card}
      <Line short />
      <div className="flow-branch">
        <div className="flow-arm" role="group" aria-label="Yes path">
          <SplitLine side="yes" />
          <div className="flow-arm-body">
            <span className="flow-arm-label" aria-hidden="true">
              Yes
            </span>
            <Path steps={step.yes} side="yes" chart={chart} />
          </div>
        </div>
        <div className="flow-arm" role="group" aria-label="No path">
          <SplitLine side="no" />
          <div className="flow-arm-body">
            <span className="flow-arm-label" aria-hidden="true">
              No
            </span>
            <Path steps={step.no} side="no" chart={chart} />
          </div>
        </div>
      </div>
    </>
  );
}
