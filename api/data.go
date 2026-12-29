// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/sentrie-sh/sentrie/api/middleware"
	"github.com/sentrie-sh/sentrie/ports"
)

// NewDataAPI creates the API through which writers push datasets. It has
// listeners of its own, so that callers who only need decisions can be kept away
// from it, and serves nothing else.
func NewDataAPI(receiver *ports.Receiver) *HTTPAPI {
	api := NewHTTPAPI(nil)
	api.receiver = receiver
	return api
}

func (api *HTTPAPI) dataRoutes() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, write writeFunc) {
		mux.Handle(pattern, middleware.RequestIDMiddleware(api.handleWrite(write)))
	}
	handle("PUT /data/{bind}", func(r *http.Request, p *ports.Pushed, body []byte) (string, error) {
		return p.Replace(r.Context(), body)
	})
	handle("PATCH /data/{bind}", func(r *http.Request, p *ports.Pushed, body []byte) (string, error) {
		return p.SetKeys(r.Context(), body)
	})
	handle("DELETE /data/{bind}/{key}", func(r *http.Request, p *ports.Pushed, _ []byte) (string, error) {
		return p.DeleteKey(r.Context(), r.PathValue("key"))
	})
	return mux
}

// writeFunc changes a dataset as r and its body say and returns the new version.
type writeFunc func(r *http.Request, p *ports.Pushed, body []byte) (string, error)

// WriteResponse is the answer to a write that was accepted.
type WriteResponse struct {
	Bind    string `json:"bind"`
	Version string `json:"version"`
}

func (api *HTTPAPI) handleWrite(write writeFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bind := r.PathValue("bind")
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") {
			token = ""
		}
		pushed, err := api.receiver.Bind(bind, token)
		if err != nil {
			// The names in the request are left out: anyone can send them. With
			// the connection to be closed, the answer does not wait for the body.
			api.logger.WarnContext(r.Context(), "Data write refused", "method", r.Method, "error", err)
			w.Header().Set("Connection", "close")
			api.writeRefusal(w, r, err)
			return
		}
		log := api.logger.With("method", r.Method, "bind", bind)
		version := ""
		body, err := readBody(w, r, pushed.MaxBody())
		if err == nil {
			version, err = write(r, pushed, body)
		}
		if err != nil {
			log.WarnContext(r.Context(), "Data write refused", "error", err)
			api.writeRefusal(w, r, err)
			return
		}
		log.DebugContext(r.Context(), "Data written", "data_version", version)
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(WriteResponse{Bind: bind, Version: version}); err != nil {
			log.DebugContext(r.Context(), "Error writing response", "error", err)
		}
	}
}

func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	if r.ContentLength > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil && !bodyTooLarge(err) {
		return nil, fmt.Errorf("%w: %w", errUnreadable, err)
	}
	return body, err
}

var errUnreadable = errors.New("the request body could not be read")

// writeRefusal says why a write was refused.
func (api *HTTPAPI) writeRefusal(w http.ResponseWriter, r *http.Request, err error) {
	status, title := http.StatusInternalServerError, "Write Failed"
	detail := err.Error()
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, ports.ErrUnauthorized):
		w.Header().Set("WWW-Authenticate", "Bearer")
		status, title = http.StatusUnauthorized, "Unauthorized"
	case errors.Is(err, ports.ErrUnknownBind):
		status, title = http.StatusNotFound, "Unknown Bind"
	case errors.As(err, &tooLarge):
		status, title = http.StatusRequestEntityTooLarge, "Request Body Too Large"
		detail = fmt.Sprintf("The request body is larger than the port's limit of %d bytes", tooLarge.Limit)
	case errors.Is(err, errUnreadable):
		status, title = http.StatusBadRequest, "Unreadable Request Body"
	case errors.Is(err, ports.ErrMalformed):
		status, title = http.StatusBadRequest, "Invalid JSON"
	case errors.Is(err, ports.ErrNoDataset):
		status, title = http.StatusConflict, "No Dataset Yet"
	case errors.Is(err, ports.ErrNotKeyed):
		status, title = http.StatusConflict, "Dataset Has No Keys"
	case errors.Is(err, ports.ErrRejected):
		status, title = http.StatusUnprocessableEntity, "Dataset Rejected"
	}
	api.writeErrorResponse(w, r, status, title, detail)
}
