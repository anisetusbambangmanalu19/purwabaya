package httpapi

import (
	"encoding/json"
	"net/http"

	"equnix.asia/purwabaya/internal/manager"
)

type errorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErrorCode(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{Error: message, Code: code})
}

// writeError maps a manager.AppError's Code to the status conventions in
// brief §8: 400 invalid params, 404 not found, 409 redundant/conflict.
// Anything else (including plain errors from decoding) is a 500.
func writeError(w http.ResponseWriter, err error) {
	ae, ok := err.(*manager.AppError)
	if !ok {
		writeErrorCode(w, http.StatusInternalServerError, "ERR_INTERNAL", err.Error())
		return
	}
	var status int
	switch ae.Code {
	case manager.ErrInvalidParam:
		status = http.StatusBadRequest
	case manager.ErrNotFound:
		status = http.StatusNotFound
	case manager.ErrRedundantACL, manager.ErrConflict:
		status = http.StatusConflict
	default:
		status = http.StatusInternalServerError
	}
	writeErrorCode(w, status, string(ae.Code), ae.Message)
}
