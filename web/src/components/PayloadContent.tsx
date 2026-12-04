import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import Toast from "@douyinfe/semi-ui/lib/es/toast";
import IconCopy from "@douyinfe/semi-icons/lib/es/icons/IconCopy";
import IconTick from "@douyinfe/semi-icons/lib/es/icons/IconTick";
import { usePreferences } from "../i18n";
import { copyToClipboard } from "../utils/clipboard";

export type NormalizedToolCall = {
  id?: string;
  name: string;
  args: unknown;
};

export type NormalizedMessage = {
  role: string;
  name?: string;
  content: string;
  thinking?: string;
  toolCalls: NormalizedToolCall[];
  toolCallId?: string;
};

export type PayloadFormatMode = "messages" | "json" | "raw";

const MAX_HIGHLIGHT_CHARS = 180_000;

function tryParseJSON(value: unknown): unknown {
  if (typeof value !== "string") return value;
  const trimmed = value.trim();
  if (!trimmed || (trimmed[0] !== "{" && trimmed[0] !== "[")) return value;
  try {
    return JSON.parse(trimmed) as unknown;
  } catch {
    return value;
  }
}

function normalizeRole(raw: unknown): string {
  if (typeof raw !== "string") return "";
  const lower = raw.trim().toLowerCase();
  switch (lower) {
    case "human":
    case "humanmessage":
    case "user":
      return "user";
    case "ai":
    case "aimessage":
    case "aimessagechunk":
    case "assistant":
    case "model":
      return "assistant";
    case "system":
    case "systemmessage":
      return "system";
    case "tool":
    case "toolmessage":
    case "function":
    case "functionmessage":
      return "tool";
    default:
      return lower;
  }
}

function splitInlineThinkTags(text: string): { text: string; thinking: string[] } {
  const thinking: string[] = [];
  let remaining = text.replace(/<think>([\s\S]*?)<\/think>/gi, (_match, inner: string) => {
    const cleaned = inner.trim();
    if (cleaned) thinking.push(cleaned);
    return "";
  });
  // Handle truncated/unclosed <think> block gracefully.
  remaining = remaining.replace(/<think>([\s\S]*)$/i, (_match, inner: string) => {
    const cleaned = inner.trim();
    if (cleaned) thinking.push(cleaned);
    return "";
  });
  return { text: remaining.trim(), thinking };
}

function extractContentParts(content: unknown): { text: string; thinking: string[] } {
  if (typeof content === "string") {
    return splitInlineThinkTags(content);
  }
  if (content === null || content === undefined) return { text: "", thinking: [] };
  if (Array.isArray(content)) {
    const parts: string[] = [];
    const thinking: string[] = [];
    for (const part of content) {
      if (typeof part === "string") {
        const split = splitInlineThinkTags(part);
        if (split.text) parts.push(split.text);
        thinking.push(...split.thinking);
      } else if (part && typeof part === "object") {
        const record = part as Record<string, unknown>;
        if (record.type === "thinking" && typeof record.thinking === "string") {
          const cleaned = record.thinking.trim();
          if (cleaned) thinking.push(cleaned);
        } else if (record.type === "reasoning") {
          const rawReasoning =
            (typeof record.reasoning === "string" && record.reasoning) ||
            (typeof record.text === "string" && record.text) ||
            "";
          if (rawReasoning.trim()) thinking.push(rawReasoning.trim());
        } else if (typeof record.text === "string") {
          const split = splitInlineThinkTags(record.text);
          if (split.text) parts.push(split.text);
          thinking.push(...split.thinking);
        } else if (typeof record.content === "string") {
          const split = splitInlineThinkTags(record.content);
          if (split.text) parts.push(split.text);
          thinking.push(...split.thinking);
        } else if (record.type === "image_url") {
          parts.push("[image]");
        } else {
          parts.push(JSON.stringify(record));
        }
      }
    }
    return { text: parts.join("\n").trim(), thinking };
  }
  if (typeof content === "object") {
    return { text: JSON.stringify(content, null, 2), thinking: [] };
  }
  return { text: String(content), thinking: [] };
}

function extractReasoningField(record: Record<string, unknown>): string {
  const candidates: unknown[] = [record.reasoning_content, record.reasoning, record.thinking];
  if (record.additional_kwargs && typeof record.additional_kwargs === "object") {
    const extra = record.additional_kwargs as Record<string, unknown>;
    candidates.push(extra.reasoning_content, extra.reasoning, extra.thinking);
  }
  for (const candidate of candidates) {
    if (typeof candidate === "string" && candidate.trim()) {
      return candidate.trim();
    }
  }
  return "";
}

function extractToolCalls(record: Record<string, unknown>): NormalizedToolCall[] {
  const calls: NormalizedToolCall[] = [];
  const rawCalls =
    (Array.isArray(record.tool_calls) ? record.tool_calls : null) ??
    (record.additional_kwargs &&
    typeof record.additional_kwargs === "object" &&
    Array.isArray((record.additional_kwargs as Record<string, unknown>).tool_calls)
      ? ((record.additional_kwargs as Record<string, unknown>).tool_calls as unknown[])
      : null);

  if (rawCalls) {
    for (const item of rawCalls) {
      if (!item || typeof item !== "object") continue;
      const entry = item as Record<string, unknown>;
      const fn =
        entry.function && typeof entry.function === "object"
          ? (entry.function as Record<string, unknown>)
          : null;
      const name =
        (typeof entry.name === "string" && entry.name) ||
        (fn && typeof fn.name === "string" ? fn.name : "") ||
        "tool";
      const rawArgs = entry.args ?? entry.arguments ?? fn?.arguments ?? {};
      const args = typeof rawArgs === "string" ? tryParseJSON(rawArgs) : rawArgs;
      calls.push({
        id: typeof entry.id === "string" ? entry.id : undefined,
        name,
        args,
      });
    }
  }

  if (record.function_call && typeof record.function_call === "object") {
    const fn = record.function_call as Record<string, unknown>;
    const rawArgs = fn.arguments ?? {};
    calls.push({
      name: typeof fn.name === "string" ? fn.name : "function",
      args: typeof rawArgs === "string" ? tryParseJSON(rawArgs) : rawArgs,
    });
  }

  return calls;
}

function normalizeMessage(item: unknown): NormalizedMessage | null {
  if (!item || typeof item !== "object" || Array.isArray(item)) return null;
  const raw = item as Record<string, unknown>;

  // LangChain serialized message: { type: "human"|"ai"|"tool"|"system", data: { content, ... } }
  // or LC constructor format: { lc: 1, type: "constructor", id: [..., "HumanMessage"], kwargs: { ... } }
  let body: Record<string, unknown> = raw;
  let role = normalizeRole(raw.role ?? raw.type);

  if (raw.data && typeof raw.data === "object" && !Array.isArray(raw.data)) {
    body = raw.data as Record<string, unknown>;
    role = normalizeRole(body.role ?? body.type ?? raw.type ?? raw.role);
  } else if (raw.kwargs && typeof raw.kwargs === "object" && !Array.isArray(raw.kwargs)) {
    body = raw.kwargs as Record<string, unknown>;
    const lcClass = Array.isArray(raw.id) ? raw.id[raw.id.length - 1] : undefined;
    role = normalizeRole(body.role ?? body.type ?? lcClass ?? raw.type);
  }

  if (!role) return null;
  const knownRoles = new Set(["system", "user", "assistant", "tool", "developer"]);
  const hasMessageShape =
    "content" in body ||
    "tool_calls" in body ||
    "function_call" in body ||
    "reasoning_content" in body ||
    "reasoning" in body ||
    "thinking" in body ||
    "additional_kwargs" in body;
  if (!hasMessageShape) return null;
  if (!knownRoles.has(role) && !("role" in body || "role" in raw)) return null;

  const extracted = extractContentParts(body.content);
  const fieldReasoning = extractReasoningField(body);
  const thinkingParts = fieldReasoning
    ? [fieldReasoning, ...extracted.thinking]
    : extracted.thinking;
  const thinking = thinkingParts.length > 0 ? thinkingParts.join("\n\n") : undefined;
  const toolCalls = extractToolCalls(body);
  const name = typeof body.name === "string" && body.name.trim() ? body.name.trim() : undefined;
  const toolCallId =
    typeof body.tool_call_id === "string" && body.tool_call_id.trim()
      ? body.tool_call_id.trim()
      : undefined;

  return { role, name, content: extracted.text, thinking, toolCalls, toolCallId };
}

function extractMessageList(items: unknown[]): NormalizedMessage[] | null {
  if (items.length === 0) return null;
  // Handle nested LangChain batch array: [[msg1, msg2]]
  const flat = items.length === 1 && Array.isArray(items[0]) ? (items[0] as unknown[]) : items;
  if (flat.length === 0) return null;

  const messages: NormalizedMessage[] = [];
  for (const item of flat) {
    const normalized = normalizeMessage(item);
    if (!normalized) return null;
    messages.push(normalized);
  }
  return messages.length > 0 ? messages : null;
}

export function extractStructuredMessages(value?: string): NormalizedMessage[] | null {
  if (!value) return null;
  const parsed = tryParseJSON(value);
  if (!parsed || typeof parsed !== "object") return null;

  if (Array.isArray(parsed)) {
    return extractMessageList(parsed);
  }

  const record = parsed as Record<string, unknown>;

  if (Array.isArray(record.messages)) {
    const list = extractMessageList(record.messages);
    if (list) return list;
  }

  if (Array.isArray(record.choices)) {
    const fromChoices: NormalizedMessage[] = [];
    for (const choice of record.choices) {
      if (!choice || typeof choice !== "object") continue;
      const c = choice as Record<string, unknown>;
      const msg = normalizeMessage(c.message ?? c.delta);
      if (msg) fromChoices.push(msg);
    }
    if (fromChoices.length > 0) return fromChoices;
  }

  if (Array.isArray(record.generations)) {
    const fromGens: NormalizedMessage[] = [];
    for (const group of record.generations) {
      const entries = Array.isArray(group) ? group : [group];
      for (const entry of entries) {
        if (!entry || typeof entry !== "object") continue;
        const g = entry as Record<string, unknown>;
        const msg = normalizeMessage(g.message);
        if (msg) {
          fromGens.push(msg);
        } else if (typeof g.text === "string" && g.text) {
          const split = splitInlineThinkTags(g.text);
          fromGens.push({
            role: "assistant",
            content: split.text,
            thinking: split.thinking.length > 0 ? split.thinking.join("\n\n") : undefined,
            toolCalls: [],
          });
        }
      }
    }
    if (fromGens.length > 0) return fromGens;
  }

  // Single message object
  const single = normalizeMessage(record);
  if (single) return [single];

  return null;
}

const JSON_TOKEN_REGEX =
  /("(?:\\u[a-fA-F0-9]{4}|\\[^u]|[^\\"])*"(?:\s*:)?|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)/g;

export function JsonHighlighted({ text, className }: { text: string; className?: string }) {
  const nodes = useMemo<ReactNode>(() => {
    if (!text || text.length > MAX_HIGHLIGHT_CHARS) return text;
    const trimmed = text.trim();
    if (!trimmed || (trimmed[0] !== "{" && trimmed[0] !== "[")) return text;

    const result: ReactNode[] = [];
    let lastIndex = 0;
    let keyIndex = 0;

    for (const match of text.matchAll(JSON_TOKEN_REGEX)) {
      const idx = match.index ?? 0;
      if (idx > lastIndex) {
        result.push(text.slice(lastIndex, idx));
      }
      const token = match[0];
      let tokenClass = "json-number";
      if (token.startsWith('"')) {
        if (token.endsWith(":")) {
          const colonIndex = token.lastIndexOf(":");
          const keyPart = token.slice(0, colonIndex);
          result.push(
            <span className="json-key" key={keyIndex++}>
              {keyPart}
            </span>,
          );
          result.push(token.slice(colonIndex));
          lastIndex = idx + token.length;
          continue;
        }
        tokenClass = "json-string";
      } else if (token === "true" || token === "false") {
        tokenClass = "json-boolean";
      } else if (token === "null") {
        tokenClass = "json-null";
      }
      result.push(
        <span className={tokenClass} key={keyIndex++}>
          {token}
        </span>,
      );
      lastIndex = idx + token.length;
    }

    if (lastIndex < text.length) {
      result.push(text.slice(lastIndex));
    }
    return result;
  }, [text]);

  return <pre className={className}>{nodes}</pre>;
}

function ToolCallItem({ call }: { call: NormalizedToolCall }) {
  const formattedArgs = useMemo(() => {
    if (typeof call.args === "string") return call.args;
    return JSON.stringify(call.args ?? {}, null, 2);
  }, [call.args]);

  return (
    <div className="msg-tool-call">
      <div className="msg-tool-call-header">
        <span className="msg-tool-call-icon" aria-hidden="true">
          ↗
        </span>
        <span className="msg-tool-call-name">{call.name}</span>
        {call.id && <span className="msg-tool-call-id">{call.id}</span>}
      </div>
      {formattedArgs && formattedArgs !== "{}" && (
        <JsonHighlighted className="msg-tool-call-args" text={formattedArgs} />
      )}
    </div>
  );
}

function MessageCard({ message }: { message: NormalizedMessage }) {
  const { t } = usePreferences();
  const isLongToolOutput = message.role === "tool" && message.content.length > 600;
  const [expanded, setExpanded] = useState(!isLongToolOutput);
  const [thinkingOpen, setThinkingOpen] = useState(
    Boolean(message.thinking && !message.content && message.toolCalls.length === 0),
  );
  const [copied, setCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  const displayContent = useMemo(() => {
    if (!message.content) return "";
    const parsed = tryParseJSON(message.content);
    if (parsed !== message.content && typeof parsed === "object") {
      return JSON.stringify(parsed, null, 2);
    }
    return message.content;
  }, [message.content]);

  const copyText = useMemo(() => {
    const toolsText =
      message.toolCalls.length > 0 ? JSON.stringify(message.toolCalls, null, 2) : "";
    if (displayContent && toolsText) return `${displayContent}\n\n${toolsText}`;
    return displayContent || toolsText || message.thinking || "";
  }, [displayContent, message.thinking, message.toolCalls]);

  async function handleCopy() {
    if (!copyText) return;
    try {
      if (!(await copyToClipboard(copyText))) {
        Toast.error({ content: t("copyFailed"), showClose: false });
        return;
      }
      setCopied(true);
      Toast.success({ content: t("copied"), showClose: false });
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
      copyTimerRef.current = window.setTimeout(() => setCopied(false), 1600);
    } catch {
      Toast.error({ content: t("copyFailed"), showClose: false });
    }
  }

  const isJsonContent = useMemo(() => {
    const trimmed = displayContent.trim();
    return (
      (trimmed.startsWith("{") && trimmed.endsWith("}")) ||
      (trimmed.startsWith("[") && trimmed.endsWith("]"))
    );
  }, [displayContent]);

  return (
    <div className={`msg-card role-${message.role}`}>
      <div className="msg-card-header">
        <span className={`msg-role-badge role-${message.role}`}>{message.role}</span>
        {message.name && <span className="msg-sender-name">{message.name}</span>}
        {message.toolCallId && !message.name && (
          <span className="msg-sender-name">{message.toolCallId}</span>
        )}
        <div className="msg-card-actions">
          {isLongToolOutput && (
            <button
              className="msg-collapse-btn"
              onClick={() => setExpanded((current) => !current)}
              type="button"
            >
              {expanded ? t("collapse") : t("expand")}
            </button>
          )}
          {copyText && (
            <button
              aria-label={t("copy")}
              className={`msg-copy-btn ${copied ? "copied" : ""}`}
              onClick={() => void handleCopy()}
              title={copied ? t("copied") : t("copy")}
              type="button"
            >
              {copied ? <IconTick size="small" /> : <IconCopy size="small" />}
            </button>
          )}
        </div>
      </div>
      {message.thinking && (
        <div className={`msg-thinking ${thinkingOpen ? "is-open" : ""}`}>
          <button
            aria-expanded={thinkingOpen}
            className="msg-thinking-toggle"
            onClick={() => setThinkingOpen((current) => !current)}
            type="button"
          >
            <span className="msg-thinking-chevron" aria-hidden="true">
              {thinkingOpen ? "▾" : "▸"}
            </span>
            <span className="msg-thinking-label">{t("thinking")}</span>
            <span className="msg-thinking-meta">
              {message.thinking.length.toLocaleString()} {t("chars")}
            </span>
          </button>
          {thinkingOpen && <div className="msg-thinking-body">{message.thinking}</div>}
        </div>
      )}
      {displayContent &&
        (expanded ? (
          isJsonContent ? (
            <JsonHighlighted className="msg-json-body" text={displayContent} />
          ) : (
            <div className="msg-text-body">{displayContent}</div>
          )
        ) : (
          <div className="msg-text-body msg-text-preview">{displayContent.slice(0, 260)}…</div>
        ))}
      {message.toolCalls.length > 0 && (
        <div className="msg-tool-calls">
          {message.toolCalls.map((call, index) => (
            <ToolCallItem call={call} key={call.id ?? `${call.name}-${index}`} />
          ))}
        </div>
      )}
    </div>
  );
}

export function PayloadContent({
  rawValue,
  formattedText,
  mode,
  loading,
  loadingText,
  expanded,
  scopeKey,
}: {
  rawValue?: string;
  formattedText: string;
  mode: PayloadFormatMode;
  loading?: boolean;
  loadingText: string;
  expanded?: boolean;
  scopeKey?: string;
}) {
  const messages = useMemo(
    () => (mode === "messages" && !loading ? extractStructuredMessages(rawValue) : null),
    [loading, mode, rawValue],
  );

  if (loading) {
    return (
      <pre className={expanded ? "payload-expanded-pre" : "detail-json-placeholder"}>
        {loadingText}
      </pre>
    );
  }

  if (mode === "messages" && messages && messages.length > 0) {
    return (
      <div className={`msg-list ${expanded ? "is-expanded" : ""}`}>
        {messages.map((message, index) => (
          <MessageCard
            key={`${scopeKey ?? ""}-${message.role}-${message.toolCallId ?? index}`}
            message={message}
          />
        ))}
      </div>
    );
  }

  if (mode === "raw") {
    return (
      <pre className={expanded ? "payload-expanded-pre" : "detail-json-placeholder"}>
        {rawValue || "—"}
      </pre>
    );
  }

  return (
    <JsonHighlighted
      className={expanded ? "payload-expanded-pre" : "detail-json-placeholder"}
      text={formattedText}
    />
  );
}
