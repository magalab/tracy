import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";
import type { Span } from "../types";
import { usePreferences } from "../i18n";
import { copyToClipboard } from "../utils/clipboard";
import {
  JsonHighlighted,
  PayloadContent,
  extractStructuredMessages,
  type PayloadFormatMode,
} from "./PayloadContent";
import Button from "@douyinfe/semi-ui/lib/es/button";
import TabPane from "@douyinfe/semi-ui/lib/es/tabs/TabPane";
import Tabs from "@douyinfe/semi-ui/lib/es/tabs";
import Toast from "@douyinfe/semi-ui/lib/es/toast";
import Tooltip from "@douyinfe/semi-ui/lib/es/tooltip";
import IconClose from "@douyinfe/semi-icons/lib/es/icons/IconClose";
import IconCopy from "@douyinfe/semi-icons/lib/es/icons/IconCopy";
import IconExpand from "@douyinfe/semi-icons/lib/es/icons/IconExpand";
import IconTick from "@douyinfe/semi-icons/lib/es/icons/IconTick";
import "../styles/trace-detail-core.css";
import "../styles/trace-detail-waterfall.css";
import "../styles/payload-content.css";

type TraceDetailProps = {
  selectedID: string;
  selected: Span[];
  spanDetailsByID: Record<string, Span>;
  spanDetailLoadingID: string;
  details: {
    start_time: string;
    end_time: string;
    span_count: number;
  } | null;
  hasMore: boolean;
  loadingMore: boolean;
  onInspectSpan: (spanID: string, force?: boolean) => void;
  onLoadMore: () => void;
  onBack: () => void;
};

type SpanTreeStructure = {
  roots: Span[];
  children: Map<string, Span[]>;
  collapsibleIDs: string[];
};

const KEY_SPAN_KINDS = new Set(["llm", "tool", "agent", "retriever"]);

function isKeySpan(span: Span): boolean {
  return KEY_SPAN_KINDS.has(span.kind.toLowerCase()) || span.status === "error";
}

function buildSpanTree(spans: Span[], keySpansOnly: boolean): SpanTreeStructure {
  const byID = new Map(spans.map((span) => [span.span_id, span]));
  const visible = keySpansOnly ? spans.filter(isKeySpan) : spans;
  const visibleIDs = new Set(visible.map((span) => span.span_id));
  const children = new Map<string, Span[]>();
  const roots: Span[] = [];

  for (const span of visible) {
    let parentID = span.parent_span_id;
    const seen = new Set<string>([span.span_id]);
    while (parentID && !visibleIDs.has(parentID) && !seen.has(parentID)) {
      seen.add(parentID);
      parentID = byID.get(parentID)?.parent_span_id;
    }
    if (!parentID || !visibleIDs.has(parentID)) {
      roots.push(span);
      continue;
    }
    const siblings = children.get(parentID) ?? [];
    siblings.push(span);
    children.set(parentID, siblings);
  }

  const collapsibleIDs: string[] = [];
  for (const [id, kids] of children.entries()) {
    if (kids.length > 0) collapsibleIDs.push(id);
  }

  return { roots, children, collapsibleIDs };
}

function formatDuration(nanoseconds: number) {
  const ms = nanoseconds / 1_000_000;
  if (ms < 1) return `${Math.round(nanoseconds / 1_000)}μs`;
  if (ms < 1_000) return `${ms.toFixed(2)}ms`;
  if (ms < 60_000) return `${(ms / 1_000).toFixed(2)}s`;
  return `${Math.floor(ms / 60_000)}m ${((ms % 60_000) / 1_000).toFixed(1)}s`;
}

function formatOffset(milliseconds: number) {
  if (milliseconds < 1) return `${Math.round(milliseconds * 1000)}μs`;
  if (milliseconds < 1_000) return `${Math.round(milliseconds)}ms`;
  return `${(milliseconds / 1_000).toFixed(2)}s`;
}

function Waterfall({
  spans,
  details,
  selectedSpanID,
  onSelect,
}: {
  spans: Span[];
  details: TraceDetailProps["details"];
  selectedSpanID: string;
  onSelect: (id: string) => void;
}) {
  const starts = spans.map((span) => new Date(span.start_time).getTime());
  const ends = spans.map((span) => new Date(span.start_time).getTime() + span.duration / 1_000_000);
  const traceStart = details
    ? new Date(details.start_time).getTime()
    : starts.length
      ? Math.min(...starts)
      : 0;
  const traceEnd = details
    ? new Date(details.end_time).getTime()
    : ends.length
      ? Math.max(...ends)
      : 1;
  const traceDuration = Math.max(traceEnd - traceStart, 1);
  const spanByID = new Map(spans.map((span) => [span.span_id, span]));
  const depthCache = new Map<string, number>();

  function depth(span: Span, trail = new Set<string>()): number {
    if (!span.parent_span_id || !spanByID.has(span.parent_span_id) || trail.has(span.span_id))
      return 0;
    const cached = depthCache.get(span.span_id);
    if (cached !== undefined) return cached;
    const parent = spanByID.get(span.parent_span_id);
    if (!parent) return 0;
    const value = depth(parent, new Set(trail).add(span.span_id)) + 1;
    depthCache.set(span.span_id, value);
    return value;
  }

  const ticks = Array.from({ length: 5 }, (_, index) => {
    const ratio = index / 4;
    return { ratio, label: formatOffset(traceDuration * ratio) };
  });

  return (
    <div className="waterfall-scroll">
      <div className="waterfall">
        <div className="waterfall-header">
          <span className="waterfall-label">{spans.length} spans</span>
          <div className="waterfall-axis" aria-hidden="true">
            {ticks.map((tick) => (
              <span key={tick.ratio} style={{ left: `${tick.ratio * 100}%` }}>
                {tick.label}
              </span>
            ))}
          </div>
        </div>
        {spans.map((span) => {
          const start = new Date(span.start_time).getTime();
          const left = Math.max(0, ((start - traceStart) / traceDuration) * 100);
          const width = Math.max(0.7, (span.duration / 1_000_000 / traceDuration) * 100);
          const kind = span.kind.toLowerCase() || "custom";
          return (
            <div className="waterfall-row" key={span.span_id}>
              <div className="waterfall-label" style={{ paddingLeft: `${depth(span) * 16 + 8}px` }}>
                <span className={`waterfall-kind ${kind}`} aria-hidden="true" />
                <span className="waterfall-name" title={span.name}>
                  {span.name}
                </span>
                <span className="waterfall-kind-name">{span.kind || "custom"}</span>
              </div>
              <div className="waterfall-track">
                <button
                  aria-label={`${span.name}, ${formatDuration(span.duration)}, ${span.status || "ok"}`}
                  className={`waterfall-bar ${kind} ${span.status === "error" ? "error" : ""} ${selectedSpanID === span.span_id ? "active" : ""}`}
                  style={{ left: `${left}%`, width: `${width}%` }}
                  title={`${span.name} · ${formatDuration(span.duration)}`}
                  onClick={() => onSelect(span.span_id)}
                  type="button"
                />
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function kindGlyph(kind: string) {
  switch (kind.toLowerCase()) {
    case "llm":
      return "◉";
    case "tool":
      return "↗";
    case "agent":
      return "{}";
    case "retriever":
      return "⌕";
    default:
      return "•";
  }
}

function parseJSON(value: unknown) {
  if (typeof value !== "string") return value;
  try {
    return JSON.parse(value) as unknown;
  } catch {
    return value;
  }
}

function formatJSON(value: unknown) {
  return JSON.stringify(parseJSON(value ?? {}), null, 2);
}

function formatPayload(value?: string) {
  if (!value) return "—";
  const parsed = parseJSON(value);
  return typeof parsed === "string" ? parsed : JSON.stringify(parsed, null, 2);
}

function stripSystemRuntime(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(stripSystemRuntime);
  if (!value || typeof value !== "object") return value;
  const result = Object.fromEntries(
    Object.entries(value)
      .filter(([key]) => key !== "system.runtime")
      .map(([key, item]) => [key, stripSystemRuntime(item)]),
  ) as Record<string, unknown>;
  if (result.system && typeof result.system === "object" && !Array.isArray(result.system)) {
    const { runtime: _runtime, ...system } = result.system as Record<string, unknown>;
    result.system = system;
  }
  return result;
}

function findSystemRuntime(value: unknown): unknown {
  if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
  const record = value as Record<string, unknown>;
  if ("system.runtime" in record) return parseJSON(record["system.runtime"]);
  if (record.system && typeof record.system === "object" && !Array.isArray(record.system)) {
    const system = record.system as Record<string, unknown>;
    if ("runtime" in system) return system.runtime;
  }
  if ("runtime" in record) return record.runtime;
  return undefined;
}

function formatCompactTokens(total: number) {
  if (total >= 1_000_000) return `${(total / 1_000_000).toFixed(1)}M`;
  if (total >= 1_000) return `${(total / 1_000).toFixed(1)}k`;
  return String(total);
}

function extractStringAttr(attrs: Record<string, unknown>, ...keys: string[]): string {
  for (const key of keys) {
    const val = attrs[key];
    if (typeof val === "string" && val.trim()) return val.trim();
  }
  return "";
}

function SpanTree({
  tree,
  selectedSpanID,
  collapsedIDs,
  onToggleCollapse,
  onSelect,
}: {
  tree: SpanTreeStructure;
  selectedSpanID: string;
  collapsedIDs: Set<string>;
  onToggleCollapse: (id: string) => void;
  onSelect: (id: string) => void;
}) {
  const { t } = usePreferences();

  function renderSpan(span: Span, depth: number, isLast: boolean): ReactNode {
    const childSpans = tree.children.get(span.span_id) ?? [];
    const hasChildren = childSpans.length > 0;
    const isCollapsed = hasChildren && collapsedIDs.has(span.span_id);
    const kind = span.kind || "custom";
    const totalTokens = (span.input_tokens ?? 0) + (span.output_tokens ?? 0);
    const isDeep = depth >= 6;
    return (
      <div
        className={`span-tree-node ${depth > 0 ? "nested-node" : "root-node"} ${isDeep ? "deep-node" : ""} ${hasChildren ? "has-children" : ""} ${isLast ? "last-node" : ""}`}
        key={span.span_id}
      >
        <div className="span-row">
          {hasChildren ? (
            <button
              aria-label={isCollapsed ? t("expandNode") : t("collapseNode")}
              aria-expanded={!isCollapsed}
              className="span-toggle"
              onClick={() => onToggleCollapse(span.span_id)}
              type="button"
            >
              {isCollapsed ? "▸" : "▾"}
            </button>
          ) : (
            <span className="span-toggle-spacer" aria-hidden="true" />
          )}
          <button
            aria-label={span.name}
            className={`span-card ${selectedSpanID === span.span_id ? "active" : ""} ${span.status === "error" ? "is-error" : ""}`}
            onClick={() => onSelect(span.span_id)}
            type="button"
            tabIndex={0}
          >
            <div className="span-line">
              <span className={`span-kind-icon ${kind.toLowerCase()}`} aria-hidden="true">
                {kindGlyph(kind)}
              </span>
              <strong title={span.name.length > 20 ? span.name : undefined}>{span.name}</strong>
              <span className="kind">{kind}</span>
              <span className="span-meta-right">
                {totalTokens > 0 && (
                  <span className="span-tokens">{formatCompactTokens(totalTokens)}</span>
                )}
                <span className="duration">{formatDuration(span.duration)}</span>
              </span>
            </div>
          </button>
        </div>
        {!isCollapsed &&
          childSpans.map((child, index) =>
            renderSpan(child, depth + 1, index === childSpans.length - 1),
          )}
      </div>
    );
  }

  return (
    <div className="span-tree">
      {tree.roots.map((span, index) => renderSpan(span, 0, index === tree.roots.length - 1))}
    </div>
  );
}

export function TraceDetail({
  selectedID,
  selected,
  spanDetailsByID,
  spanDetailLoadingID,
  details,
  hasMore,
  loadingMore,
  onInspectSpan,
  onLoadMore,
  onBack,
}: TraceDetailProps) {
  const { t } = usePreferences();
  const [selectedSpanID, setSelectedSpanID] = useState(selected[0]?.span_id ?? "");
  const [view, setView] = useState<"tree" | "waterfall">("tree");
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [expandedPayload, setExpandedPayload] = useState<"input" | "output" | null>(null);
  const [payloadMode, setPayloadMode] = useState<PayloadFormatMode>("messages");
  const [copiedTarget, setCopiedTarget] = useState<string | null>(null);
  const [collapsedIDs, setCollapsedIDs] = useState<Set<string>>(() => new Set());
  const [keySpansOnly, setKeySpansOnly] = useState(false);
  const [treeWidth, setTreeWidth] = useState<number | null>(null);
  const [resizing, setResizing] = useState(false);
  const workbenchRef = useRef<HTMLDivElement | null>(null);
  const cleanupResizeRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    return () => {
      cleanupResizeRef.current?.();
      cleanupResizeRef.current = null;
    };
  }, []);

  useEffect(() => {
    setInspectorOpen(false);
    setSelectedSpanID("");
    setCollapsedIDs(new Set());
    setKeySpansOnly(false);
  }, [selectedID]);

  useEffect(() => {
    if (!expandedPayload) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") setExpandedPayload(null);
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [expandedPayload]);

  const startResize = useCallback((event: ReactPointerEvent<HTMLButtonElement>) => {
    event.preventDefault();
    const container = workbenchRef.current;
    if (!container) return;
    const rect = container.getBoundingClientRect();
    setResizing(true);

    function onMove(moveEvent: PointerEvent) {
      const maxWidth = Math.min(680, Math.max(320, rect.width * 0.56));
      const next = Math.round(Math.min(maxWidth, Math.max(240, moveEvent.clientX - rect.left)));
      setTreeWidth(next);
    }

    function onUp() {
      setResizing(false);
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      cleanupResizeRef.current = null;
    }

    cleanupResizeRef.current?.();
    cleanupResizeRef.current = onUp;
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  }, []);

  const handleResizeKeyDown = useCallback((event: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    const step = event.shiftKey ? 40 : 16;
    const delta = event.key === "ArrowLeft" ? -step : step;
    setTreeWidth((current) => {
      const base = current ?? 360;
      return Math.min(680, Math.max(240, base + delta));
    });
  }, []);

  function toggleCollapse(id: string) {
    setCollapsedIDs((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  useEffect(() => {
    if (!selectedSpanID && selected[0]) setSelectedSpanID(selected[0].span_id);
  }, [selected, selectedSpanID]);

  const hasFilterableMix = useMemo(() => {
    let keyCount = 0;
    for (const span of selected) {
      if (isKeySpan(span)) keyCount++;
    }
    return keyCount > 0 && keyCount < selected.length;
  }, [selected]);

  const fullTree = useMemo(() => buildSpanTree(selected, false), [selected]);
  const displayedTree = useMemo(
    () => (keySpansOnly && hasFilterableMix ? buildSpanTree(selected, true) : fullTree),
    [fullTree, hasFilterableMix, keySpansOnly, selected],
  );

  const allCollapsed =
    displayedTree.collapsibleIDs.length > 0 &&
    displayedTree.collapsibleIDs.every((id) => collapsedIDs.has(id));

  function toggleAllCollapsed() {
    if (allCollapsed) {
      setCollapsedIDs(new Set());
    } else {
      setCollapsedIDs(new Set(displayedTree.collapsibleIDs));
    }
  }

  const baseActiveSpan = selected.find((span) => span.span_id === selectedSpanID) ?? selected[0];
  const activeSpanID = baseActiveSpan?.span_id ?? "";
  const activeSpan = baseActiveSpan
    ? (spanDetailsByID[baseActiveSpan.span_id] ?? baseActiveSpan)
    : undefined;
  const loadingActiveSpanDetail = Boolean(
    activeSpanID && spanDetailLoadingID === activeSpanID && !spanDetailsByID[activeSpanID],
  );

  useEffect(() => {
    if ((view === "tree" || inspectorOpen) && activeSpanID && !spanDetailsByID[activeSpanID]) {
      onInspectSpan(activeSpanID);
    }
  }, [activeSpanID, inspectorOpen, onInspectSpan, spanDetailsByID, view]);

  const subtreeStats = useMemo(() => {
    if (!activeSpan) {
      return {
        descendantCount: 0,
        subtreeInputTokens: 0,
        subtreeOutputTokens: 0,
        kindBreakdown: "",
        subtreeModel: "",
      };
    }
    let descendantCount = 0;
    let subtreeInputTokens = activeSpan.input_tokens ?? 0;
    let subtreeOutputTokens = activeSpan.output_tokens ?? 0;
    const kindCounts = new Map<string, number>();
    let subtreeModel = "";
    const visited = new Set<string>([activeSpan.span_id]);
    const queue = [...(fullTree.children.get(activeSpan.span_id) ?? [])];

    while (queue.length > 0) {
      const node = queue.shift();
      if (!node || visited.has(node.span_id)) continue;
      visited.add(node.span_id);
      descendantCount++;
      const detailed = spanDetailsByID[node.span_id] ?? node;
      subtreeInputTokens += detailed.input_tokens ?? 0;
      subtreeOutputTokens += detailed.output_tokens ?? 0;
      const k = (detailed.kind || "custom").toLowerCase();
      kindCounts.set(k, (kindCounts.get(k) ?? 0) + 1);
      if (!subtreeModel && detailed.attributes) {
        subtreeModel = extractStringAttr(
          detailed.attributes,
          "llm.model_name",
          "gen_ai.request.model",
          "gen_ai.response.model",
          "model",
        );
      }
      const kids = fullTree.children.get(node.span_id);
      if (kids) queue.push(...kids);
    }

    const priorityKinds = ["llm", "tool", "agent", "retriever", "chain"];
    const breakdownParts: string[] = [];
    for (const kind of priorityKinds) {
      const count = kindCounts.get(kind);
      if (count) breakdownParts.push(`${count} ${kind}`);
    }
    for (const [kind, count] of kindCounts.entries()) {
      if (!priorityKinds.includes(kind)) breakdownParts.push(`${count} ${kind}`);
    }

    return {
      descendantCount,
      subtreeInputTokens,
      subtreeOutputTokens,
      kindBreakdown: breakdownParts.slice(0, 3).join(" · "),
      subtreeModel,
    };
  }, [activeSpan, fullTree.children, spanDetailsByID]);

  const hasInputMessages = useMemo(
    () => !loadingActiveSpanDetail && Boolean(extractStructuredMessages(activeSpan?.input)),
    [activeSpan?.input, loadingActiveSpanDetail],
  );
  const hasOutputMessages = useMemo(
    () => !loadingActiveSpanDetail && Boolean(extractStructuredMessages(activeSpan?.output)),
    [activeSpan?.output, loadingActiveSpanDetail],
  );

  if (!selectedID) {
    return (
      <section className="detail-panel">
        <div className="detail-empty">
          <div className="orbit">✦</div>
          <h2>{t("selectTrace")}</h2>
          <p>{t("selectTraceHint")}</p>
        </div>
      </section>
    );
  }

  const traceDuration = details
    ? new Date(details.end_time).getTime() - new Date(details.start_time).getTime()
    : selected.reduce((max, span) => Math.max(max, span.duration / 1_000_000), 0);
  const attributes = activeSpan?.attributes ?? {};
  const { runtime: rootRuntime, metadata: rawMetadata, ...attributeMetadata } = attributes;
  const parsedMetadata = parseJSON(rawMetadata ?? attributeMetadata);
  const nestedMetadata: Record<string, unknown> =
    parsedMetadata && typeof parsedMetadata === "object" && !Array.isArray(parsedMetadata)
      ? (parsedMetadata as Record<string, unknown>)
      : {};
  const { runtime: nestedRuntime, ...metadataWithoutRuntime } = nestedMetadata;
  const metadataText = loadingActiveSpanDetail
    ? t("loadingSpanDetail")
    : formatJSON(
        stripSystemRuntime(rawMetadata === undefined ? attributeMetadata : metadataWithoutRuntime),
      );
  const runtimeText = loadingActiveSpanDetail
    ? t("loadingSpanDetail")
    : formatJSON(rootRuntime ?? nestedRuntime ?? findSystemRuntime(parsedMetadata));

  const effectiveInputMode: PayloadFormatMode =
    payloadMode === "messages" && !hasInputMessages ? "json" : payloadMode;
  const effectiveOutputMode: PayloadFormatMode =
    payloadMode === "messages" && !hasOutputMessages ? "json" : payloadMode;

  const formattedInputText = formatPayload(activeSpan?.input);
  const formattedOutputText = formatPayload(activeSpan?.output);
  const copyInputText =
    effectiveInputMode === "raw" ? activeSpan?.input || "—" : formattedInputText;
  const copyOutputText =
    effectiveOutputMode === "raw" ? activeSpan?.output || "—" : formattedOutputText;

  function selectSpan(id: string) {
    if (selectedSpanID === id && inspectorOpen) {
      setInspectorOpen((open) => !open);
      return;
    }
    setSelectedSpanID(id);
    setInspectorOpen(true);
    onInspectSpan(id, true);
  }

  async function copyValue(target: string, value: string) {
    try {
      if (!(await copyToClipboard(value))) {
        Toast.error({ content: t("copyFailed"), showClose: false });
        return;
      }
      setCopiedTarget(target);
      Toast.success({ content: t("copied"), showClose: false });
      window.setTimeout(() => setCopiedTarget(null), 1600);
    } catch {
      Toast.error({ content: t("copyFailed"), showClose: false });
    }
  }

  function renderPayloadModeSwitch(hasMessages: boolean, effectiveMode: PayloadFormatMode) {
    return (
      <div className="payload-mode-switch">
        {hasMessages && (
          <button
            className={effectiveMode === "messages" ? "active" : ""}
            onClick={() => setPayloadMode("messages")}
            type="button"
          >
            {t("messagesView")}
          </button>
        )}
        <button
          className={effectiveMode === "json" ? "active" : ""}
          onClick={() => setPayloadMode("json")}
          type="button"
        >
          JSON
        </button>
        <button
          className={effectiveMode === "raw" ? "active" : ""}
          onClick={() => setPayloadMode("raw")}
          type="button"
        >
          {t("raw")}
        </button>
      </div>
    );
  }

  function renderFactsPanel() {
    const directInputTokens = activeSpan?.input_tokens ?? 0;
    const directOutputTokens = activeSpan?.output_tokens ?? 0;
    const directTotalTokens = directInputTokens + directOutputTokens;
    const subtreeTotalTokens = subtreeStats.subtreeInputTokens + subtreeStats.subtreeOutputTokens;
    const showSubtreeTokens = directTotalTokens === 0 && subtreeTotalTokens > 0;
    const displayTotalTokens = showSubtreeTokens ? subtreeTotalTokens : directTotalTokens;
    const displayInputTokens = showSubtreeTokens
      ? subtreeStats.subtreeInputTokens
      : directInputTokens;
    const displayOutputTokens = showSubtreeTokens
      ? subtreeStats.subtreeOutputTokens
      : directOutputTokens;

    const directModel = extractStringAttr(
      attributes,
      "llm.model_name",
      "gen_ai.request.model",
      "gen_ai.response.model",
      "model",
    );
    const modelName = directModel || subtreeStats.subtreeModel;
    const serviceName = extractStringAttr(attributes, "service.name");
    const durationShare =
      traceDuration > 0 && activeSpan
        ? Math.min(100, Math.max(0, (activeSpan.duration / 1_000_000 / traceDuration) * 100))
        : null;

    return (
      <div className="detail-facts-panel">
        <h3>{t("facts")}</h3>
        {renderFactBadges()}
        {durationShare !== null && selected.length > 1 && (
          <div className="detail-fact-row">
            <span>{t("traceShare")}</span>
            <b>
              {durationShare < 0.1 && durationShare > 0 ? "<0.1%" : `${durationShare.toFixed(1)}%`}
            </b>
            <div className="detail-fact-bar-track" aria-hidden="true">
              <div
                className="detail-fact-bar-fill"
                style={{ width: `${Math.max(2, durationShare)}%` }}
              />
            </div>
          </div>
        )}
        {displayTotalTokens > 0 && (
          <div className="detail-fact-row">
            <span>{showSubtreeTokens ? t("subtreeTokens") : t("tokens")}</span>
            <b>{displayTotalTokens.toLocaleString()}</b>
            <span className="detail-fact-sub">
              {displayInputTokens.toLocaleString()} in · {displayOutputTokens.toLocaleString()} out
            </span>
          </div>
        )}
        {subtreeStats.descendantCount > 0 && (
          <div className="detail-fact-row">
            <span>{t("childSpans")}</span>
            <b>{subtreeStats.descendantCount}</b>
            {subtreeStats.kindBreakdown && (
              <span className="detail-fact-sub">{subtreeStats.kindBreakdown}</span>
            )}
          </div>
        )}
        {modelName && (
          <div className="detail-fact-row">
            <span>{t("model")}</span>
            <b className="mono" title={modelName}>
              {modelName}
            </b>
          </div>
        )}
        {serviceName && (
          <div className="detail-fact-row">
            <span>{t("service")}</span>
            <b title={serviceName}>{serviceName}</b>
          </div>
        )}
        <div className="detail-fact-divider" />
        <div className="detail-fact-row">
          <span>{t("spanID")}</span>
          <div className="detail-fact-value-row">
            <b className="mono" title={activeSpan?.span_id}>
              {activeSpan?.span_id || "—"}
            </b>
            {activeSpan?.span_id && (
              <button
                aria-label={t("copy")}
                className={`detail-inline-copy ${copiedTarget === "span-id" ? "copied" : ""}`}
                onClick={() => void copyValue("span-id", activeSpan.span_id)}
                title={copiedTarget === "span-id" ? t("copied") : t("copy")}
                type="button"
              >
                {copiedTarget === "span-id" ? <IconTick size="small" /> : <IconCopy size="small" />}
              </button>
            )}
          </div>
        </div>
        {activeSpan?.log_id && (
          <div className="detail-fact-row">
            <span>{t("logID")}</span>
            <div className="detail-fact-value-row">
              <b className="mono" title={activeSpan.log_id}>
                {activeSpan.log_id}
              </b>
              <button
                aria-label={t("copy")}
                className={`detail-inline-copy ${copiedTarget === "log-id" ? "copied" : ""}`}
                onClick={() => void copyValue("log-id", activeSpan.log_id ?? "")}
                title={copiedTarget === "log-id" ? t("copied") : t("copy")}
                type="button"
              >
                {copiedTarget === "log-id" ? <IconTick size="small" /> : <IconCopy size="small" />}
              </button>
            </div>
          </div>
        )}
        <div className="detail-fact-row">
          <span>{t("startTime")}</span>
          <b>{activeSpan ? new Date(activeSpan.start_time).toLocaleString() : "—"}</b>
        </div>
      </div>
    );
  }

  function renderFactBadges() {
    const status = activeSpan?.status?.toLowerCase();
    const statusClass = status === "error" ? "error" : status === "ok" ? "ok" : "unset";
    return (
      <div className="detail-facts-badges">
        <span className={`detail-fact-badge status-${statusClass}`}>
          {statusClass === "error"
            ? t("errors")
            : statusClass === "ok"
              ? t("healthyStatus")
              : t("unsetStatus")}
        </span>
        <span className="detail-fact-badge">{activeSpan?.kind || "custom"}</span>
        <span className="detail-fact-duration">{formatDuration(activeSpan?.duration ?? 0)}</span>
      </div>
    );
  }

  const workbenchStyle = treeWidth
    ? ({ "--tree-col-width": `${treeWidth}px` } as CSSProperties)
    : undefined;

  return (
    <section className="detail-panel">
      <div className="trace-detail-toolbar">
        <Button
          aria-label={t("backToTraces")}
          className="detail-back"
          icon={<IconClose />}
          onClick={onBack}
          theme="borderless"
          type="tertiary"
        />
        <div className="trace-detail-id-group">
          <strong title={selectedID}>{selectedID}</strong>
          <button
            aria-label={t("copy")}
            className={`detail-inline-copy ${copiedTarget === "trace-id" ? "copied" : ""}`}
            onClick={() => void copyValue("trace-id", selectedID)}
            title={copiedTarget === "trace-id" ? t("copied") : t("copy")}
            type="button"
          >
            {copiedTarget === "trace-id" ? <IconTick size="small" /> : <IconCopy size="small" />}
          </button>
        </div>
        <span
          className={`status-badge ${selected.some((span) => span.status === "error") ? "error" : "ok"}`}
        >
          {selected.some((span) => span.status === "error") ? t("errors") : t("healthyStatus")}
        </span>
        <span className="detail-toolbar-fact">{formatDuration(traceDuration * 1_000_000)}</span>
        <span className="detail-toolbar-fact">
          {details?.span_count ?? selected.length} {t("spans")}
        </span>
      </div>
      <div
        className={`detail-workbench ${view}-mode ${inspectorOpen ? "inspector-open" : ""} ${resizing ? "is-resizing" : ""}`}
        ref={workbenchRef}
        style={workbenchStyle}
      >
        <div className="detail-tree-column">
          <div className="detail-tree-header">
            <div className="detail-view-switch">
              <button
                className={view === "tree" ? "active" : ""}
                onClick={() => setView("tree")}
                type="button"
              >
                {t("treeView")}
              </button>
              <button
                className={view === "waterfall" ? "active" : ""}
                onClick={() => setView("waterfall")}
                type="button"
              >
                {t("waterfallView")}
              </button>
            </div>
            {view === "tree" && (
              <div className="detail-tree-tools">
                {hasFilterableMix && (
                  <button
                    aria-pressed={keySpansOnly}
                    className={`detail-tree-tool-btn ${keySpansOnly ? "active" : ""}`}
                    onClick={() => setKeySpansOnly((current) => !current)}
                    type="button"
                  >
                    {t("filterKeySpans")}
                  </button>
                )}
                {displayedTree.collapsibleIDs.length > 0 && (
                  <Tooltip content={allCollapsed ? t("expandAll") : t("collapseAll")}>
                    <button
                      aria-label={allCollapsed ? t("expandAll") : t("collapseAll")}
                      className="detail-tree-tool-btn icon-only"
                      onClick={toggleAllCollapsed}
                      type="button"
                    >
                      {allCollapsed ? "▸" : "▾"}
                    </button>
                  </Tooltip>
                )}
              </div>
            )}
          </div>
          <div className="detail-tree-scroll">
            {view === "tree" ? (
              <SpanTree
                tree={displayedTree}
                selectedSpanID={activeSpan?.span_id ?? ""}
                collapsedIDs={collapsedIDs}
                onToggleCollapse={toggleCollapse}
                onSelect={selectSpan}
              />
            ) : (
              <Waterfall
                spans={selected}
                details={details}
                selectedSpanID={activeSpan?.span_id ?? ""}
                onSelect={selectSpan}
              />
            )}
          </div>
        </div>
        <button
          aria-label={t("resizeTreePanel")}
          className="detail-resize-handle"
          onDoubleClick={() => setTreeWidth(null)}
          onKeyDown={handleResizeKeyDown}
          onPointerDown={startResize}
          title={t("resizeTreePanel")}
          type="button"
        />
        <aside className="detail-inspector" aria-label={t("spanDetails")}>
          <Button
            aria-label={t("close")}
            className="detail-inspector-close"
            icon={<IconClose />}
            onClick={() => setInspectorOpen(false)}
            theme="borderless"
            type="tertiary"
          />
          <div className="detail-content-column">
            {view === "waterfall" && (
              <div className="detail-facts-summary">
                {renderFactBadges()}
                <span className="detail-fact-summary-id" title={activeSpan?.span_id}>
                  {activeSpan?.span_id || "—"}
                </span>
                <span className="detail-fact-summary-time">
                  {t("startTime")}:{" "}
                  {activeSpan ? new Date(activeSpan.start_time).toLocaleString() : "—"}
                </span>
              </div>
            )}
            <Tabs className="detail-tabs" defaultActiveKey="run" type="line">
              <TabPane itemKey="run" tab={t("run")}>
                <div className="detail-tab-content">
                  <div className="detail-section-title">
                    <h3>{t("input")}</h3>
                    <div className="payload-actions">
                      {renderPayloadModeSwitch(hasInputMessages, effectiveInputMode)}
                      <Tooltip content={copiedTarget === "input" ? t("copied") : t("copy")}>
                        <Button
                          aria-label={t("copy")}
                          className={
                            copiedTarget === "input" ? "copy-button copied" : "copy-button"
                          }
                          icon={copiedTarget === "input" ? <IconTick /> : <IconCopy />}
                          onClick={() => void copyValue("input", copyInputText)}
                          theme="borderless"
                          type="tertiary"
                        />
                      </Tooltip>
                      <Tooltip content={t("expand")}>
                        <Button
                          aria-label={t("expand")}
                          icon={<IconExpand />}
                          onClick={() => setExpandedPayload("input")}
                          theme="borderless"
                          type="tertiary"
                        />
                      </Tooltip>
                    </div>
                  </div>
                  <PayloadContent
                    formattedText={formattedInputText}
                    loading={loadingActiveSpanDetail}
                    loadingText={t("loadingSpanDetail")}
                    mode={effectiveInputMode}
                    rawValue={activeSpan?.input}
                    scopeKey={`input-${activeSpanID}`}
                  />
                  <div className="detail-section-title">
                    <h3>{t("output")}</h3>
                    <div className="payload-actions">
                      {renderPayloadModeSwitch(hasOutputMessages, effectiveOutputMode)}
                      <Tooltip content={copiedTarget === "output" ? t("copied") : t("copy")}>
                        <Button
                          aria-label={t("copy")}
                          className={
                            copiedTarget === "output" ? "copy-button copied" : "copy-button"
                          }
                          icon={copiedTarget === "output" ? <IconTick /> : <IconCopy />}
                          onClick={() => void copyValue("output", copyOutputText)}
                          theme="borderless"
                          type="tertiary"
                        />
                      </Tooltip>
                      <Tooltip content={t("expand")}>
                        <Button
                          aria-label={t("expand")}
                          icon={<IconExpand />}
                          onClick={() => setExpandedPayload("output")}
                          theme="borderless"
                          type="tertiary"
                        />
                      </Tooltip>
                    </div>
                  </div>
                  <PayloadContent
                    formattedText={formattedOutputText}
                    loading={loadingActiveSpanDetail}
                    loadingText={t("loadingSpanDetail")}
                    mode={effectiveOutputMode}
                    rawValue={activeSpan?.output}
                    scopeKey={`output-${activeSpanID}`}
                  />
                </div>
              </TabPane>
              <TabPane itemKey="metadata" tab={t("metadata")}>
                <div className="detail-tab-content">
                  <div className="detail-json-card">
                    <div className="detail-section-title">
                      <h3>{t("metadata")}</h3>
                    </div>
                    <JsonHighlighted className="detail-json-placeholder" text={metadataText} />
                  </div>
                  <div className="detail-json-card">
                    <div className="detail-section-title">
                      <h3>{t("runtime")}</h3>
                    </div>
                    <JsonHighlighted className="detail-json-placeholder" text={runtimeText} />
                  </div>
                </div>
              </TabPane>
            </Tabs>
          </div>
          {view === "tree" && renderFactsPanel()}
        </aside>
      </div>
      {(hasMore || loadingMore) && (
        <div className="trace-detail-pagination">
          <span>{t("tracePageHint")}</span>
          <Button
            className="load-more"
            loading={loadingMore}
            onClick={onLoadMore}
            disabled={loadingMore}
          >
            {t("loadMoreSpans")}
          </Button>
        </div>
      )}
      {expandedPayload && (
        <div className="payload-viewer-backdrop">
          <dialog className="payload-viewer" aria-label={t(expandedPayload)} aria-modal="true" open>
            <header>
              <h2>{t(expandedPayload)}</h2>
              <div className="payload-actions">
                {renderPayloadModeSwitch(
                  expandedPayload === "input" ? hasInputMessages : hasOutputMessages,
                  expandedPayload === "input" ? effectiveInputMode : effectiveOutputMode,
                )}
                <Tooltip
                  content={copiedTarget === `expanded-${expandedPayload}` ? t("copied") : t("copy")}
                >
                  <Button
                    aria-label={t("copy")}
                    className={
                      copiedTarget === `expanded-${expandedPayload}`
                        ? "copy-button copied"
                        : "copy-button"
                    }
                    icon={
                      copiedTarget === `expanded-${expandedPayload}` ? <IconTick /> : <IconCopy />
                    }
                    onClick={() =>
                      void copyValue(
                        `expanded-${expandedPayload}`,
                        expandedPayload === "input" ? copyInputText : copyOutputText,
                      )
                    }
                    theme="borderless"
                    type="tertiary"
                  />
                </Tooltip>
                <Button
                  aria-label={t("close")}
                  icon={<IconClose />}
                  onClick={() => setExpandedPayload(null)}
                  theme="borderless"
                  type="tertiary"
                />
              </div>
            </header>
            <PayloadContent
              expanded
              formattedText={expandedPayload === "input" ? formattedInputText : formattedOutputText}
              loading={loadingActiveSpanDetail}
              loadingText={t("loadingSpanDetail")}
              mode={expandedPayload === "input" ? effectiveInputMode : effectiveOutputMode}
              rawValue={expandedPayload === "input" ? activeSpan?.input : activeSpan?.output}
              scopeKey={`expanded-${expandedPayload}-${activeSpanID}`}
            />
          </dialog>
        </div>
      )}
    </section>
  );
}
