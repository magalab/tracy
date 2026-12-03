package api

import (
	"compress/gzip"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/magalab/tracy/compat/otlp"
	"github.com/magalab/tracy/internal/ingest"
	"github.com/magalab/tracy/internal/storage/meta"
	domain "github.com/magalab/tracy/internal/trace"
)

const (
	maxOTLPRequestBytes      = 8 << 20
	maxOTLPDecompressedBytes = 16 << 20
)

func (s *Server) otlpIngest(w http.ResponseWriter, r *http.Request) {
	key, err := s.authenticate(r)
	if err != nil {
		errorJSON(w, http.StatusUnauthorized, "invalid_api_key", "invalid API key")
		return
	}
	workspaceID, ok := s.workspaceForOTLPRequest(w, r, key)
	if !ok {
		return
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		errorJSON(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/x-protobuf or application/json")
		return
	}
	if mediaType != "application/x-protobuf" && mediaType != "application/json" {
		errorJSON(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/x-protobuf or application/json")
		return
	}

	body, ok := readOTLPBody(w, r)
	if !ok {
		return
	}

	var spans []domain.Span
	receivedAt := time.Now().UTC()
	if mediaType == "application/x-protobuf" {
		spans, err = otlp.MapProtobuf(body, workspaceID, receivedAt)
	} else {
		spans, err = otlp.MapJSON(body, workspaceID, receivedAt)
	}
	if err != nil {
		if errors.Is(err, otlp.ErrInvalidPayload) {
			errorJSON(w, http.StatusBadRequest, "invalid_otlp_payload", err.Error())
			return
		}
		errorJSON(w, http.StatusBadRequest, "invalid_span", err.Error())
		return
	}
	for _, span := range spans {
		if err := span.Validate(); err != nil {
			writeValidationError(w, err)
			return
		}
	}
	if len(spans) > 0 {
		if err := s.writer.Enqueue(spans); err != nil {
			if errors.Is(err, ingest.ErrFull) {
				errorJSON(w, http.StatusTooManyRequests, "ingest_queue_full", "ingest queue is full")
				return
			}
			errorJSON(w, http.StatusServiceUnavailable, "ingest_unavailable", err.Error())
			return
		}
	}

	if mediaType == "application/x-protobuf" {
		respBody, err := otlp.EncodeProtobufResponse()
		if err != nil {
			errorJSON(w, http.StatusInternalServerError, "encode_error", "could not encode OTLP response")
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respBody)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(otlp.EncodeJSONResponse())
}

func (s *Server) workspaceForOTLPRequest(w http.ResponseWriter, r *http.Request, key meta.APIKey) (string, bool) {
	tracyWorkspace := strings.TrimSpace(r.Header.Get("X-Tracy-Workspace-ID"))
	cozeWorkspace := strings.TrimSpace(r.Header.Get("cozeloop-workspace-id"))
	if tracyWorkspace != "" && cozeWorkspace != "" && tracyWorkspace != cozeWorkspace {
		errorJSON(w, http.StatusBadRequest, "workspace_conflict", "X-Tracy-Workspace-ID and cozeloop-workspace-id must match when both are provided")
		return "", false
	}
	headerWorkspace := tracyWorkspace
	if headerWorkspace == "" {
		headerWorkspace = cozeWorkspace
	}
	if key.UserID == "" {
		if headerWorkspace != "" && headerWorkspace != key.WorkspaceID {
			errorJSON(w, http.StatusForbidden, "workspace_forbidden", "workspace header does not match credential workspace")
			return "", false
		}
		return key.WorkspaceID, true
	}
	if headerWorkspace == "" {
		errorJSON(w, http.StatusBadRequest, "workspace_required", "X-Tracy-Workspace-ID or cozeloop-workspace-id is required for user sessions")
		return "", false
	}
	if err := s.meta.UserCanAccessWorkspace(r.Context(), key.UserID, headerWorkspace); err != nil {
		if errors.Is(err, meta.ErrNotFound) {
			errorJSON(w, http.StatusForbidden, "workspace_forbidden", "user cannot access this workspace")
			return "", false
		}
		errorJSON(w, http.StatusInternalServerError, "storage_error", "could not verify workspace access")
		return "", false
	}
	return headerWorkspace, true
}

func readOTLPBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	encoding := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	limited := http.MaxBytesReader(w, r.Body, maxOTLPRequestBytes)

	switch encoding {
	case "", "identity":
		body, err := io.ReadAll(limited)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				errorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "OTLP payload exceeds configured limits")
				return nil, false
			}
			errorJSON(w, http.StatusBadRequest, "invalid_body", "could not read request body")
			return nil, false
		}
		return body, true
	case "gzip":
		gz, err := gzip.NewReader(limited)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				errorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "OTLP payload exceeds configured limits")
				return nil, false
			}
			errorJSON(w, http.StatusBadRequest, "invalid_gzip", "invalid gzip body")
			return nil, false
		}
		defer gz.Close()
		body, err := io.ReadAll(io.LimitReader(gz, maxOTLPDecompressedBytes+1))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				errorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "OTLP payload exceeds configured limits")
				return nil, false
			}
			errorJSON(w, http.StatusBadRequest, "invalid_gzip", "could not decompress gzip body")
			return nil, false
		}
		if len(body) > maxOTLPDecompressedBytes {
			errorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "decompressed OTLP payload exceeds configured limits")
			return nil, false
		}
		return body, true
	default:
		errorJSON(w, http.StatusUnsupportedMediaType, "unsupported_encoding", "Content-Encoding must be identity or gzip")
		return nil, false
	}
}
