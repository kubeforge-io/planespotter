import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";

interface View {
  x: number;
  y: number;
  k: number;
}

export interface Mark {
  x: number;
  y: number;
  w: number;
  h: number;
  cls: string;
}

const MIN = 0.1, MAX = 2;
// Below this the names cannot be read, so they are left out and the colours speak.
const FAR = 0.4;
const MAP_W = 168, MAP_H = 200;
const mid = (n: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, n));

// Viewport is a window onto a drawing larger than the screen. The wheel
// moves it, as it moves any page; dragging moves it; Ctrl or Cmd with the
// wheel, or a pinch on a trackpad, zooms about the pointer. When it cannot
// move any further the wheel is left alone, so the page scrolls on instead
// of the pointer being trapped in the drawing.
export function Viewport(props: {
  width: number;
  height: number;
  children: ReactNode;
  // focus centres the window on a point of the drawing each time seq changes.
  focus?: { x: number; y: number; seq: number };
  marks?: Mark[];
  tools?: ReactNode;
  label: string;
}) {
  const { width, height } = props;
  const el = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 800, h: 480 });
  const [view, setView] = useState<View>({ x: 0, y: 0, k: 1 });
  const live = useRef({ view, size, width, height });
  live.current = { view, size, width, height };

  const clamp = useCallback((v: View): View => {
    const { size, width, height } = live.current;
    const k = mid(v.k, MIN, MAX);
    const fx = size.w - width * k, fy = size.h - height * k;
    return { k, x: mid(v.x, Math.min(0, fx), Math.max(0, fx)), y: mid(v.y, Math.min(0, fy), Math.max(0, fy)) };
  }, []);
  const zoomAt = useCallback((px: number, py: number, k: number) => {
    const v = live.current.view;
    const nk = mid(k, MIN, MAX);
    setView(clamp({ k: nk, x: px - ((px - v.x) * nk) / v.k, y: py - ((py - v.y) * nk) / v.k }));
  }, [clamp]);
  const centre = useCallback((x: number, y: number, k = live.current.view.k) => {
    const { size } = live.current;
    setView(clamp({ k, x: size.w / 2 - x * k, y: size.h / 2 - y * k }));
  }, [clamp]);
  const fit = () => {
    const k = mid(Math.min(size.w / width, size.h / height), MIN, 1);
    setView(clamp({ k, x: (size.w - width * k) / 2, y: (size.h - height * k) / 2 }));
  };

  useEffect(() => {
    const node = el.current!;
    const ro = new ResizeObserver(() => setSize({ w: node.clientWidth, h: node.clientHeight }));
    ro.observe(node);
    // React's wheel listener is passive and cannot stop the page scrolling.
    const wheel = (e: WheelEvent) => {
      const r = node.getBoundingClientRect();
      if (e.ctrlKey || e.metaKey) {
        e.preventDefault();
        zoomAt(e.clientX - r.left, e.clientY - r.top, live.current.view.k * Math.exp(-e.deltaY * 0.01));
        return;
      }
      // Not all of the window is on screen yet: let the page bring it in first.
      if ((e.deltaY > 0 && r.bottom > innerHeight + 1) || (e.deltaY < 0 && r.top < 0)) return;
      const unit = e.deltaMode === 1 ? 32 : 1;
      const dx = (e.shiftKey && !e.deltaX ? e.deltaY : e.deltaX) * unit, dy = (e.shiftKey && !e.deltaX ? 0 : e.deltaY) * unit;
      const v = live.current.view, n = clamp({ ...v, x: v.x - dx, y: v.y - dy });
      if (n.x === v.x && n.y === v.y) return; // at the edge: the page takes it
      e.preventDefault();
      setView(n);
    };
    node.addEventListener("wheel", wheel, { passive: false });
    return () => {
      ro.disconnect();
      node.removeEventListener("wheel", wheel);
    };
  }, [clamp, zoomAt]);

  // The drawing or the window changed size: keep what is shown inside it.
  useEffect(() => setView((v) => clamp(v)), [width, height, size.w, size.h, clamp]);
  useEffect(() => {
    if (!props.focus) return;
    const k = live.current.view.k;
    centre(props.focus.x, props.focus.y, k < 0.6 ? 1 : k);
    el.current!.scrollIntoView({ block: "nearest", behavior: "smooth" });
  }, [props.focus?.seq]);

  const drag = useRef<{ x: number; y: number; vx: number; vy: number; moved: boolean } | null>(null);
  const [dragging, setDragging] = useState(false);

  const big = width * view.k > size.w + 1 || height * view.k > size.h + 1;
  const s = Math.min(MAP_W / width, MAP_H / height);
  const cx = size.w / 2, cy = size.h / 2;

  return (
    <div
      ref={el}
      className={`viewport ${dragging ? "dragging" : ""} ${view.k < FAR ? "far" : ""}`}
      style={{ height: `min(${Math.max(height, 280)}px, calc(100vh - 170px))` }}
      tabIndex={0}
      role="application"
      aria-label={`${props.label}. Drag or use the arrow keys to move, plus and minus to zoom, 0 to fit.`}
      onPointerDown={(e) => {
        if (e.button !== 0 || (e.target as Element).closest(".vp-tools, .vp-map")) return;
        drag.current = { x: e.clientX, y: e.clientY, vx: view.x, vy: view.y, moved: false };
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (!d) return;
        const dx = e.clientX - d.x, dy = e.clientY - d.y;
        if (!d.moved && Math.hypot(dx, dy) < 4) return;
        if (!d.moved) {
          d.moved = true;
          setDragging(true);
          el.current!.setPointerCapture(e.pointerId);
        }
        setView(clamp({ k: view.k, x: d.vx + dx, y: d.vy + dy }));
      }}
      onPointerUp={() => {
        // A drag that ends on a node must not also select it.
        if (drag.current?.moved) setTimeout(() => (drag.current = null), 0);
        else drag.current = null;
        setDragging(false);
      }}
      onPointerCancel={() => {
        drag.current = null;
        setDragging(false);
      }}
      onClickCapture={(e) => {
        if (drag.current?.moved) e.stopPropagation();
      }}
      onKeyDown={(e) => {
        if (e.target !== el.current) return;
        const step = e.shiftKey ? 240 : 80;
        const move: Record<string, [number, number]> = { ArrowLeft: [step, 0], ArrowRight: [-step, 0], ArrowUp: [0, step], ArrowDown: [0, -step] };
        if (move[e.key]) setView(clamp({ ...view, x: view.x + move[e.key][0], y: view.y + move[e.key][1] }));
        else if (e.key === "+" || e.key === "=") zoomAt(cx, cy, view.k * 1.25);
        else if (e.key === "-") zoomAt(cx, cy, view.k / 1.25);
        else if (e.key === "0") fit();
        else if (e.key === "1") zoomAt(cx, cy, 1);
        else return;
        e.preventDefault();
      }}
    >
      <svg width="100%" height="100%" role="img" aria-label={props.label}>
        <g transform={`translate(${view.x},${view.y}) scale(${view.k})`}>{props.children}</g>
      </svg>
      <div className="vp-tools">
        {props.tools}
        <span className="seg">
          <button onClick={() => zoomAt(cx, cy, view.k / 1.25)} disabled={view.k <= MIN} title="Zoom out ( - )" aria-label="Zoom out">−</button>
          <button onClick={() => zoomAt(cx, cy, 1)} title="Actual size ( 1 )" className="pct">{Math.round(view.k * 100)}%</button>
          <button onClick={() => zoomAt(cx, cy, view.k * 1.25)} disabled={view.k >= MAX} title="Zoom in ( + )" aria-label="Zoom in">+</button>
        </span>
        <button onClick={fit} title="Fit everything in view ( 0 )">Fit</button>
      </div>
      {big && props.marks && (
        <svg
          className="vp-map"
          width={width * s}
          height={height * s}
          aria-hidden="true"
          onPointerDown={(e) => {
            const r = e.currentTarget.getBoundingClientRect();
            centre((e.clientX - r.left) / s, (e.clientY - r.top) / s);
          }}
          onPointerMove={(e) => {
            if (e.buttons !== 1) return;
            const r = e.currentTarget.getBoundingClientRect();
            centre((e.clientX - r.left) / s, (e.clientY - r.top) / s);
          }}
        >
          {props.marks.map((m, i) => (
            <rect key={i} className={m.cls} x={m.x * s} y={m.y * s} width={Math.max(1.5, m.w * s)} height={Math.max(1, m.h * s)} />
          ))}
          <rect className="window" x={(-view.x / view.k) * s} y={(-view.y / view.k) * s} width={Math.min(width, size.w / view.k) * s} height={Math.min(height, size.h / view.k) * s} />
        </svg>
      )}
      {big && <span className="vp-hint">Drag or scroll to move · Ctrl+scroll or pinch to zoom</span>}
    </div>
  );
}
