import type { DashboardMetrics } from "../types";
import { usePreferences } from "../i18n";

function formatLatencyParts(ms: number): { value: string; unit: string } {
  if (!Number.isFinite(ms) || ms <= 0) return { value: "0", unit: "ms" };
  if (ms < 1) return { value: "<1", unit: "ms" };
  if (ms < 1_000) return { value: ms.toFixed(ms < 10 ? 1 : 0), unit: "ms" };
  if (ms < 60_000) return { value: (ms / 1_000).toFixed(2), unit: "s" };
  const minutes = Math.floor(ms / 60_000);
  const seconds = (ms % 60_000) / 1_000;
  return { value: `${minutes}m ${seconds.toFixed(1)}`, unit: "s" };
}

function formatLatencyLabel(ms: number): string {
  const { value, unit } = formatLatencyParts(ms);
  return `${value}${unit}`;
}

export function MetricsOverview({
  metrics,
  compact = false,
}: {
  metrics: DashboardMetrics;
  compact?: boolean;
}) {
  const { t } = usePreferences();
  const p95 = formatLatencyParts(metrics.p95_latency_ms);
  const breakdown = metrics.usage_breakdown ?? [];
  const totalSpans = breakdown.reduce((sum, item) => sum + item.span_count, 0);
  const latencyRows = [
    { label: t("avgLatency"), value: metrics.avg_latency_ms },
    { label: "P50", value: metrics.p50_latency_ms },
    { label: "P95", value: metrics.p95_latency_ms },
    { label: "P99", value: metrics.p99_latency_ms },
  ];
  const maxLatency = Math.max(...latencyRows.map((row) => row.value), 1);

  return (
    <div className="overview-content">
      <section className={`overview-grid ${compact ? "compact" : ""}`}>
        <article className="metric-card metric-card-primary">
          <span className="metric-label">{t("requests")}</span>
          <strong>{metrics.request_count.toLocaleString()}</strong>
          <small>{t("tracesObserved")}</small>
        </article>
        <article className="metric-card">
          <span className="metric-label">{t("errorRate")}</span>
          <strong>
            {(metrics.error_rate * 100).toFixed(1)}
            <em>%</em>
          </strong>
          <small>
            {metrics.error_count.toLocaleString()} {t("failedTraces")}
          </small>
          <span className={`metric-status ${metrics.error_count ? "warning" : "good"}`}>
            {metrics.error_count ? t("needsAttention") : t("healthy")}
          </span>
        </article>
        <article className="metric-card">
          <span className="metric-label">{t("p95Latency")}</span>
          <strong>
            {p95.value}
            <em>{p95.unit}</em>
          </strong>
          <small>{t("endToEnd")}</small>
          <span className="metric-status neutral">{t("tailPerformance")}</span>
        </article>
        <article className="metric-card">
          <span className="metric-label">{t("tokenVolume")}</span>
          <strong>{(metrics.input_tokens + metrics.output_tokens).toLocaleString()}</strong>
          <small>
            {metrics.input_tokens.toLocaleString()} in · {metrics.output_tokens.toLocaleString()}{" "}
            out
          </small>
          <span className="metric-status neutral">{t("acrossTraces")}</span>
        </article>
      </section>

      {!compact && (
        <section className="overview-insights-grid">
          <article className="insight-card">
            <div className="insight-card-header">
              <div>
                <h3>{t("usageByKind")}</h3>
                <p>{t("usageByKindHint")}</p>
              </div>
              <span className="insight-badge">
                {totalSpans.toLocaleString()} {t("spans")}
              </span>
            </div>
            {breakdown.length === 0 ? (
              <p className="insight-empty">{t("noUsageData")}</p>
            ) : (
              <div className="insight-bars">
                {breakdown.map((item) => {
                  const ratio = totalSpans > 0 ? (item.span_count / totalSpans) * 100 : 0;
                  const tokens = item.input_tokens + item.output_tokens;
                  return (
                    <div className="insight-bar-row" key={item.key}>
                      <div className="insight-bar-meta">
                        <span className="insight-kind-label">
                          <span
                            className={`insight-kind-dot ${item.key.toLowerCase()}`}
                            aria-hidden="true"
                          />
                          {item.key}
                        </span>
                        <span className="insight-bar-numbers">
                          <b>{item.span_count.toLocaleString()}</b> {t("spans")}
                          {tokens > 0 ? ` · ${tokens.toLocaleString()} ${t("tokens")}` : ""}
                          <span className="insight-bar-pct">{ratio.toFixed(0)}%</span>
                        </span>
                      </div>
                      <div className="insight-bar-track">
                        <div
                          className={`insight-bar-fill ${item.key.toLowerCase()}`}
                          style={{ width: `${Math.max(ratio, 2)}%` }}
                        />
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </article>

          <article className="insight-card">
            <div className="insight-card-header">
              <div>
                <h3>{t("latencyDistribution")}</h3>
                <p>{t("latencyDistributionHint")}</p>
              </div>
              {metrics.latency_sampled && <span className="insight-badge">{t("sampled")}</span>}
            </div>
            {metrics.request_count === 0 ? (
              <p className="insight-empty">{t("noUsageData")}</p>
            ) : (
              <div className="insight-bars">
                {latencyRows.map((row) => {
                  const width = maxLatency > 0 ? (row.value / maxLatency) * 100 : 0;
                  return (
                    <div className="insight-bar-row" key={row.label}>
                      <div className="insight-bar-meta">
                        <span className="insight-kind-label">{row.label}</span>
                        <span className="insight-bar-numbers">
                          <b>{formatLatencyLabel(row.value)}</b>
                        </span>
                      </div>
                      <div className="insight-bar-track">
                        <div
                          className="insight-bar-fill latency"
                          style={{ width: `${Math.max(width, row.value > 0 ? 3 : 0)}%` }}
                        />
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </article>
        </section>
      )}
    </div>
  );
}
