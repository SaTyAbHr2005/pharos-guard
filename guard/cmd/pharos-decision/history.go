package main

import (
	"encoding/json/jsontext"
	"errors"
	"log/slog"
	"net/http"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/cloud"
)

// history turns old conversations into events. The worker that reads them asks for it.
func history(w http.ResponseWriter, r *http.Request, core *cloud.Core, body []byte, log *slog.Logger) {
	if core == nil {
		answer(w, http.StatusServiceUnavailable, problem{"The settings for vendors are missing.", http.StatusServiceUnavailable})
		return
	}
	conversation, err := cloud.ReadConversation(body)
	var events []jsontext.Value
	unchecked := 0
	if err == nil {
		events, unchecked, err = core.History(r.Context(), conversation)
	}
	switch {
	case errors.Is(err, cloud.ErrHistory):
		answer(w, http.StatusUnprocessableEntity, problem{"The request does not have the right form.", http.StatusUnprocessableEntity})
	case errors.Is(err, cloud.ErrDetectors):
		answer(w, http.StatusServiceUnavailable, problem{"The detectors do not answer.", http.StatusServiceUnavailable})
	case errors.Is(err, cloud.ErrNoPolicies):
		answer(w, http.StatusServiceUnavailable, problem{"This company has no policies yet.", http.StatusServiceUnavailable})
	case err != nil:
		log.Error("a history cannot be turned into events")
		answer(w, http.StatusInternalServerError, problem{"Something went wrong.", http.StatusInternalServerError})
	default:
		log.Info("read a history", "messages", len(conversation.Messages), "events", len(events), "unchecked", unchecked)
		answer(w, http.StatusOK, struct {
			Events    []jsontext.Value `json:"events"`
			Unchecked int              `json:"unchecked"`
		}{events, unchecked})
	}
}
