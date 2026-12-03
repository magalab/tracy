import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { getDashboardMetrics, getSpan, getTrace, listTraces } from "../api/client";
import type { DashboardMetrics, Page, Span, TraceDetails } from "../types";

export type MetricsRange = "1h" | "24h" | "7d";

function metricsWindow(range: MetricsRange) {
  const end = new Date();
  const hours = range === "1h" ? 1 : range === "7d" ? 24 * 7 : 24;
  const start = new Date(end.getTime() - hours * 60 * 60 * 1000);
  return { startTime: start.toISOString(), endTime: end.toISOString() };
}

export function useTraceExplorer(
  token: string,
  workspaceID: string,
  logIDFilter: string,
  statusFilter: string,
  kindFilter: string,
  startTime: string,
  endTime: string,
  metricsRange: MetricsRange = "24h",
) {
  const [page, setPage] = useState<Page>({ items: [] });
  const [metrics, setMetrics] = useState<DashboardMetrics | null>(null);
  const [selected, setSelected] = useState<Span[]>([]);
  const [spanDetailsByID, setSpanDetailsByID] = useState<Record<string, Span>>({});
  const [spanDetailLoadingID, setSpanDetailLoadingID] = useState("");
  const [selectedDetails, setSelectedDetails] = useState<Pick<
    TraceDetails,
    "start_time" | "end_time" | "span_count"
  > | null>(null);
  const [selectedID, setSelectedID] = useState("");
  const [selectedNextCursor, setSelectedNextCursor] = useState<string | undefined>();
  const [traceLoading, setTraceLoading] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [cursor, setCursor] = useState<string | undefined>();
  const pageRequestID = useRef(0);
  const metricsRequestID = useRef(0);
  const traceRequestID = useRef(0);
  const spanDetailRequestID = useRef(0);
  const activeTraceIDRef = useRef("");
  const loadedSpanIDsRef = useRef(new Set<string>());
  const failedSpanIDsRef = useRef(new Set<string>());

  const loadPage = useCallback(
    async (nextCursor?: string) => {
      if (!token) return;
      const requestID = ++pageRequestID.current;
      setLoading(true);
      setError("");
      try {
        const next = await listTraces(token, workspaceID, {
          cursor: nextCursor,
          logID: logIDFilter.trim() || undefined,
          status: statusFilter,
          kind: kindFilter,
          startTime,
          endTime,
        });
        if (requestID !== pageRequestID.current) return;
        setPage({ ...next, items: next.items ?? [] });
        setCursor(next.next_cursor);
      } catch (err) {
        if (requestID !== pageRequestID.current) return;
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        if (requestID === pageRequestID.current) setLoading(false);
      }
    },
    [endTime, kindFilter, logIDFilter, startTime, statusFilter, token, workspaceID],
  );

  const loadMetrics = useCallback(async () => {
    if (!token) return;
    const requestID = ++metricsRequestID.current;
    try {
      const next = await getDashboardMetrics(token, workspaceID, metricsWindow(metricsRange));
      if (requestID === metricsRequestID.current) setMetrics(next);
    } catch (err) {
      if (requestID === metricsRequestID.current) {
        setError(err instanceof Error ? err.message : String(err));
      }
    }
  }, [metricsRange, token, workspaceID]);

  useEffect(() => {
    activeTraceIDRef.current = "";
    loadedSpanIDsRef.current.clear();
    failedSpanIDsRef.current.clear();
    spanDetailRequestID.current += 1;
    setSelected([]);
    setSpanDetailsByID({});
    setSpanDetailLoadingID("");
    setSelectedDetails(null);
    setSelectedID("");
    if (token && workspaceID) {
      void loadPage();
    }
  }, [loadPage, token, workspaceID]);

  useEffect(() => {
    if (token && workspaceID) {
      void loadMetrics();
    }
  }, [loadMetrics, token, workspaceID]);

  const openTrace = useCallback(
    async (id: string) => {
      const requestID = ++traceRequestID.current;
      activeTraceIDRef.current = id;
      loadedSpanIDsRef.current.clear();
      failedSpanIDsRef.current.clear();
      spanDetailRequestID.current += 1;
      setSelectedID(id);
      setSelected([]);
      setSpanDetailsByID({});
      setSpanDetailLoadingID("");
      setSelectedDetails(null);
      setSelectedNextCursor(undefined);
      setTraceLoading(true);
      setError("");
      try {
        const result = await getTrace(id, token, workspaceID, {
          limit: 100,
          withoutDetail: true,
        });
        if (requestID === traceRequestID.current) {
          setSelected(result.spans);
          setSelectedDetails({
            start_time: result.start_time,
            end_time: result.end_time,
            span_count: result.span_count,
          });
          setSelectedNextCursor(result.next_cursor);
        }
      } catch (err) {
        if (requestID === traceRequestID.current) {
          activeTraceIDRef.current = "";
          setSelectedID("");
          setSelectedDetails(null);
          setError(err instanceof Error ? err.message : String(err));
        }
      } finally {
        if (requestID === traceRequestID.current) setTraceLoading(false);
      }
    },
    [token, workspaceID],
  );

  const loadMoreTrace = useCallback(async () => {
    if (!selectedID || !selectedNextCursor || traceLoading) return;
    const requestID = ++traceRequestID.current;
    setTraceLoading(true);
    try {
      const result = await getTrace(selectedID, token, workspaceID, {
        cursor: selectedNextCursor,
        limit: 100,
        withoutDetail: true,
      });
      if (requestID === traceRequestID.current) {
        setSelected((items) => [...items, ...result.spans]);
        setSelectedNextCursor(result.next_cursor);
      }
    } catch (err) {
      if (requestID === traceRequestID.current)
        setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (requestID === traceRequestID.current) setTraceLoading(false);
    }
  }, [selectedID, selectedNextCursor, token, traceLoading, workspaceID]);

  const loadSpanDetail = useCallback(
    async (spanID: string, force = false) => {
      if (!selectedID || !spanID || !token) return;
      if (loadedSpanIDsRef.current.has(spanID)) return;
      if (!force && failedSpanIDsRef.current.has(spanID)) return;
      const traceID = selectedID;
      const requestID = ++spanDetailRequestID.current;
      failedSpanIDsRef.current.delete(spanID);
      loadedSpanIDsRef.current.add(spanID);
      setSpanDetailLoadingID(spanID);
      try {
        const detail = await getSpan(traceID, spanID, token, workspaceID);
        if (activeTraceIDRef.current === traceID) {
          setSpanDetailsByID((current) => ({ ...current, [spanID]: detail }));
        }
      } catch (err) {
        if (activeTraceIDRef.current === traceID) {
          loadedSpanIDsRef.current.delete(spanID);
          failedSpanIDsRef.current.add(spanID);
          setError(err instanceof Error ? err.message : String(err));
        }
      } finally {
        if (spanDetailRequestID.current === requestID) {
          setSpanDetailLoadingID("");
        }
      }
    },
    [selectedID, token, workspaceID],
  );

  const clearSelection = useCallback(() => {
    traceRequestID.current += 1;
    spanDetailRequestID.current += 1;
    activeTraceIDRef.current = "";
    loadedSpanIDsRef.current.clear();
    failedSpanIDsRef.current.clear();
    setSelectedID("");
    setSelected([]);
    setSpanDetailsByID({});
    setSpanDetailLoadingID("");
    setSelectedDetails(null);
    setSelectedNextCursor(undefined);
  }, []);

  return useMemo(
    () => ({
      page,
      metrics,
      selected,
      spanDetailsByID,
      spanDetailLoadingID,
      selectedDetails,
      selectedID,
      selectedNextCursor,
      traceLoading,
      loading,
      error,
      cursor,
      loadPage,
      loadMetrics,
      openTrace,
      loadMoreTrace,
      loadSpanDetail,
      clearSelection,
    }),
    [
      clearSelection,
      cursor,
      error,
      loadMetrics,
      loadMoreTrace,
      loadPage,
      loadSpanDetail,
      loading,
      metrics,
      openTrace,
      page,
      selected,
      selectedDetails,
      selectedID,
      selectedNextCursor,
      spanDetailLoadingID,
      spanDetailsByID,
      traceLoading,
    ],
  );
}
