package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/coollabsio/jean/internal/core"
)

// The HTTP-only routes run the same commands WebSocket clients invoke, so
// they work as soon as the owning module registers the command.

// maxPastedFileSize is chat::MAX_FILE_SIZE, the body limit of /api/pasted-files.
const maxPastedFileSize = 50 * 1024 * 1024

// commitJobRequiredFields are StartCommitJobRequest's non-Option fields.
var commitJobRequiredFields = []string{"jobId", "worktreePath", "push"}

// handleStartCommitJob mirrors start_commit_job_handler: 202 with the job,
// 409 with the error text. The body is StartCommitJobRequest (camelCase);
// start_commit_job takes the same keys.
func (s *Server) handleStartCommitJob(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	// The job outlives the request: iOS may suspend the page right after.
	data, err := core.Dispatch(context.WithoutCancel(r.Context()), s.rt, "start_commit_job", body)
	if err != nil {
		writeText(w, http.StatusConflict, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write(data)
}

// readJSONBody applies axum's Json extractor rejections: 415 without a JSON
// content type, 400 for bad JSON, 422 for a missing required field.
func readJSONBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		writeText(w, http.StatusUnsupportedMediaType, "Expected request with `Content-Type: application/json`")
		return nil, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		writeText(w, http.StatusRequestEntityTooLarge, "Failed to buffer the request body: length limit exceeded")
		return nil, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		writeText(w, http.StatusBadRequest, "Failed to parse the request body as JSON: "+err.Error())
		return nil, false
	}
	for _, key := range commitJobRequiredFields {
		if v, ok := fields[key]; !ok || string(v) == "null" {
			writeText(w, http.StatusUnprocessableEntity, fmt.Sprintf("Failed to deserialize the JSON body into the target type: missing field `%s`", key))
			return nil, false
		}
	}
	return raw, true
}

// handleSavePastedFile mirrors save_pasted_file_handler: a raw upload, so
// large attachments skip base64 over the WebSocket. save_pasted_file is the
// same save after a base64 decode.
func (s *Server) handleSavePastedFile(w http.ResponseWriter, r *http.Request) {
	filename, ok := r.URL.Query()["filename"]
	if !ok || len(filename) == 0 {
		writeText(w, http.StatusBadRequest, "Failed to deserialize query string: missing field `filename`")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPastedFileSize))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeText(w, http.StatusRequestEntityTooLarge, "Failed to buffer the request body: length limit exceeded")
		} else {
			writeText(w, http.StatusBadRequest, "Failed to buffer the request body: "+err.Error())
		}
		return
	}
	args, _ := json.Marshal(map[string]string{
		"data":     base64.StdEncoding.EncodeToString(data),
		"filename": filename[len(filename)-1],
	})
	result, err := core.Dispatch(r.Context(), s.rt, "save_pasted_file", args)
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(result)
}
