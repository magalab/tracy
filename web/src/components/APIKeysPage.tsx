import IconClose from "@douyinfe/semi-icons/lib/es/icons/IconClose";
import IconCopy from "@douyinfe/semi-icons/lib/es/icons/IconCopy";
import IconDeleteStroked from "@douyinfe/semi-icons/lib/es/icons/IconDeleteStroked";
import IconPlus from "@douyinfe/semi-icons/lib/es/icons/IconPlus";
import IconTick from "@douyinfe/semi-icons/lib/es/icons/IconTick";
import Button from "@douyinfe/semi-ui/lib/es/button";
import Input from "@douyinfe/semi-ui/lib/es/input";
import Modal from "@douyinfe/semi-ui/lib/es/modal";
import Select from "@douyinfe/semi-ui/lib/es/select";
import Toast from "@douyinfe/semi-ui/lib/es/toast";
import { useCallback, useEffect, useState } from "react";
import { usePreferences } from "../i18n";
import { createWorkspaceKey, listWorkspaceKeys, revokeWorkspaceKey } from "../api/client";
import type { APIKey } from "../types";
import { copyToClipboard } from "../utils/clipboard";

type APIKeysPageProps = { token: string; workspaceID: string };
type QuickStartTab = "otel" | "cozeloop" | "curl";

export function APIKeysPage({ token, workspaceID }: APIKeysPageProps) {
  const { t } = usePreferences();
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [name, setName] = useState("");
  const [expiration, setExpiration] = useState("never");
  const [newToken, setNewToken] = useState("");
  const [copied, setCopied] = useState(false);
  const [quickStartTab, setQuickStartTab] = useState<QuickStartTab>("otel");
  const [copiedSnippet, setCopiedSnippet] = useState(false);
  const [sampleStartTime] = useState(() => new Date().toISOString());
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setKeys((await listWorkspaceKeys(token, workspaceID)).items);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [token, workspaceID]);

  useEffect(() => {
    void load();
  }, [load]);

  async function create() {
    if (!name.trim()) return;
    const expirationDays = expiration === "never" ? 0 : Number(expiration);
    const expirationDate = expirationDays
      ? new Date(Date.now() + expirationDays * 24 * 60 * 60 * 1000).toISOString()
      : undefined;
    setSaving(true);
    try {
      const data = await createWorkspaceKey(token, workspaceID, name.trim(), expirationDate);
      setKeys((items) => [...items, data.api_key]);
      setNewToken(data.api_key.token);
      setCopied(false);
      setName("");
      setExpiration("never");
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  async function revoke(key: APIKey) {
    Modal.confirm({
      title: t("revokeKey"),
      content: t("revokeKeyConfirm"),
      centered: true,
      width: 480,
      okText: t("revoke"),
      cancelText: t("cancel"),
      okType: "danger",
      onOk: async () => {
        try {
          await revokeWorkspaceKey(token, workspaceID, key.id);
          setKeys((items) =>
            items.map((item) => (item.id === key.id ? { ...item, revoked: true } : item)),
          );
        } catch (err) {
          setError(err instanceof Error ? err.message : String(err));
        }
      },
    });
  }

  async function copyValue(value: string, onSuccess: () => void) {
    try {
      if (!(await copyToClipboard(value))) {
        setError(t("copyFailed"));
        Toast.error({ content: t("copyFailed"), showClose: false });
        return;
      }
      onSuccess();
      Toast.success({ content: t("copied"), showClose: false });
    } catch {
      setError(t("copyFailed"));
      Toast.error({ content: t("copyFailed"), showClose: false });
    }
  }

  const origin =
    typeof window !== "undefined" && window.location.origin
      ? window.location.origin
      : "http://localhost:8080";
  const displayToken = newToken || "<WORKSPACE_API_KEY>";
  const snippets: Record<QuickStartTab, string> = {
    otel: [
      `export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT="${origin}/v1/traces"`,
      `export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"`,
      `export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer ${displayToken}"`,
    ].join("\n"),
    cozeloop: [
      `export COZELOOP_API_BASE_URL="${origin}"`,
      `export COZELOOP_WORKSPACE_ID="${workspaceID}"`,
      `export COZELOOP_API_TOKEN="${displayToken}"`,
    ].join("\n"),
    curl: [
      `curl -i ${origin}/api/v1/ingest \\`,
      `  -H 'Authorization: Bearer ${displayToken}' \\`,
      `  -H 'Content-Type: application/json' \\`,
      `  -d '{"spans":[{"trace_id":"trace-1","span_id":"span-1","log_id":"req-1","name":"chat","kind":"llm","start_time":"${sampleStartTime}","duration":1200000,"status":"ok","input":"hello","output":"world"}]}'`,
    ].join("\n"),
  };

  return (
    <section className="keys-page">
      <div className="keys-page-heading">
        <div>
          <span className="eyebrow">{t("workspaceSettings")}</span>
          <h2>{t("apiKeys")}</h2>
          <p>{t("apiKeysHint")}</p>
        </div>
      </div>

      <div className="key-create-card">
        <div>
          <strong>{t("createAPIKey")}</strong>
          <p>{t("keyPlaintextHint")}</p>
        </div>
        <div className="key-create-form">
          <Input
            className="key-create-input"
            value={name}
            onChange={setName}
            onKeyDown={(event) => {
              if (event.key === "Enter") void create();
            }}
            placeholder={t("keyName")}
          />
          <Select
            className="key-create-select"
            value={expiration}
            onChange={(value) => setExpiration(String(value ?? "never"))}
            aria-label={t("expiresAt")}
          >
            <Select.Option value="never">{t("neverExpires")}</Select.Option>
            <Select.Option value="30">{t("expires30Days")}</Select.Option>
            <Select.Option value="90">{t("expires90Days")}</Select.Option>
            <Select.Option value="365">{t("expires1Year")}</Select.Option>
          </Select>
          <Button
            className="key-create-submit"
            icon={<IconPlus />}
            loading={saving}
            disabled={saving || !name.trim()}
            onClick={() => void create()}
            theme="solid"
          >
            {saving ? t("creating") : t("createKeyAction")}
          </Button>
        </div>
      </div>

      {newToken && (
        <div className="new-token-card">
          <strong>{t("keyCreated")}</strong>
          <p>{t("keyCreatedHint")}</p>
          <div className="new-token-row">
            <code>{newToken}</code>
            <button
              type="button"
              className={`icon-button ${copied ? "success" : ""}`}
              onClick={() =>
                void copyValue(newToken, () => {
                  setCopied(true);
                  window.setTimeout(() => setCopied(false), 1800);
                })
              }
              aria-label={copied ? t("copied") : t("copy")}
              title={copied ? t("copied") : t("copy")}
            >
              {copied ? <IconTick /> : <IconCopy />}
            </button>
            <button
              className="icon-button subtle"
              type="button"
              onClick={() => {
                setNewToken("");
                setCopied(false);
              }}
              aria-label={t("close")}
              title={t("close")}
            >
              <IconClose />
            </button>
          </div>
        </div>
      )}

      {error && <p className="keys-error">{error}</p>}

      <div className="keys-table-wrap">
        {loading ? (
          <p className="table-state">{t("loading")}</p>
        ) : keys.length === 0 ? (
          <p className="table-state">{t("noKeys")}</p>
        ) : (
          <table className="keys-table">
            <thead>
              <tr>
                <th className="col-key-name">{t("keyName")}</th>
                <th className="col-key-status">{t("status")}</th>
                <th className="col-key-expires">{t("expiresAt")}</th>
                <th className="col-key-used">{t("lastUsed")}</th>
                <th className="col-key-actions" aria-label={t("revoke")} />
              </tr>
            </thead>
            <tbody>
              {keys.map((key) => (
                <tr key={key.id}>
                  <td>
                    <strong>{key.name}</strong>
                    <small>{key.id}</small>
                  </td>
                  <td>
                    <span className={`status-badge ${key.revoked ? "error" : "ok"}`}>
                      {key.revoked ? t("revoked") : t("active")}
                    </span>
                  </td>
                  <td className="tabular-cell">
                    {key.expires_at ? new Date(key.expires_at).toLocaleDateString() : "—"}
                  </td>
                  <td className="tabular-cell">
                    {key.last_used_at ? new Date(key.last_used_at).toLocaleString() : "—"}
                  </td>
                  <td className="col-key-actions">
                    {!key.revoked && (
                      <button
                        className="icon-button compact danger"
                        type="button"
                        aria-label={`${t("revoke")} ${key.name}`}
                        title={`${t("revoke")} ${key.name}`}
                        onClick={() => void revoke(key)}
                      >
                        <IconDeleteStroked />
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>

      <div className="quickstart-card">
        <div className="quickstart-header">
          <div>
            <strong>{t("quickStart")}</strong>
            <p>{t("quickStartHint")}</p>
          </div>
          <div className="quickstart-controls">
            <div className="range-switcher" role="tablist" aria-label={t("quickStart")}>
              {(
                [
                  ["otel", "OpenTelemetry"],
                  ["cozeloop", "CozeLoop"],
                  ["curl", "cURL"],
                ] as const
              ).map(([tabKey, label]) => (
                <button
                  key={tabKey}
                  type="button"
                  role="tab"
                  aria-selected={quickStartTab === tabKey}
                  className={quickStartTab === tabKey ? "active" : ""}
                  onClick={() => {
                    setQuickStartTab(tabKey);
                    setCopiedSnippet(false);
                  }}
                >
                  {label}
                </button>
              ))}
            </div>
            <button
              type="button"
              className={`quickstart-copy ${copiedSnippet ? "copied" : ""}`}
              onClick={() =>
                void copyValue(snippets[quickStartTab], () => {
                  setCopiedSnippet(true);
                  window.setTimeout(() => setCopiedSnippet(false), 1800);
                })
              }
            >
              {copiedSnippet ? <IconTick /> : <IconCopy />}
              <span>{copiedSnippet ? t("copied") : t("copy")}</span>
            </button>
          </div>
        </div>
        <pre className="quickstart-code">{snippets[quickStartTab]}</pre>
      </div>
    </section>
  );
}
