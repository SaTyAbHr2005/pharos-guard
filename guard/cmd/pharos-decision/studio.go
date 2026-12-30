package main

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/cloud"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/copilotstudio"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/entra"
)

const (
	studioPath = "/copilot-studio/"
	// The vendor waits less than a second for the whole exchange, with the network (D-081).
	storeUntil = 740 * time.Millisecond // so that no verdict is stored that nobody gets
	blockAfter = 800 * time.Millisecond
	lateAfter  = 900 * time.Millisecond
	maxApps    = 10
	maxNames   = 3
)

const noTime = "There was not enough time to check it."

var copilotStudio = cloud.Connector{
	ID: copilotstudio.ID, Vendor: "microsoft", HowToGoOn: copilotstudio.HowToGoOn, Pace: cloud.Quick,
}

func studioRules(tenant string, audiences, apps []string) (*entra.Rules, error) {
	if !entra.IsGUID(tenant) {
		return nil, errors.New("the tenant of copilot_studio in the vendor file has to be a GUID in small letters")
	}
	if len(audiences) == 0 || len(audiences) > maxNames || slices.Contains(audiences, "") {
		return nil, errors.New("copilot_studio in the vendor file needs 1 to 3 audiences")
	}
	if len(apps) == 0 || len(apps) > maxApps || slices.ContainsFunc(apps, func(one string) bool { return !entra.IsGUID(one) }) {
		return nil, errors.New("copilot_studio in the vendor file needs 1 to 10 apps, each a GUID in small letters")
	}
	return &entra.Rules{Tenant: tenant, Audiences: audiences, Apps: apps}, nil
}

// know gets the policies and the keys ready, so that the first request does not wait.
func (v *vendors) know(ctx context.Context) {
	var claude, studio, tenants []string
	for company, access := range *v.file.access.Load() {
		if len(access.secrets) > 0 {
			claude = append(claude, company)
		}
		if access.studio != nil {
			studio, tenants = append(studio, company), append(tenants, access.studio.Tenant)
		}
	}
	slices.Sort(claude)
	slices.Sort(studio)
	v.core.Know(ctx, claude)
	v.studio.Know(ctx, studio)
	if v.tokens.Know(ctx, tenants) != nil {
		v.log.Warn("the keys of Microsoft Entra cannot be read yet")
	}
}

// serveStudio goes through the checks of docs/contracts.md, "Copilot Studio", in their
// order. rest is what follows studioPath.
func (v *vendors) serveStudio(w http.ResponseWriter, r *http.Request, rest string) {
	arrived := time.Now()
	company, action, _ := strings.Cut(rest, "/")
	access := (*v.file.access.Load())[company]
	if access.studio == nil || r.Method != http.MethodPost || action != "validate" && action != "analyze-tool-execution" {
		refuseStudio(w, http.StatusNotFound)
		return
	}
	defer func() {
		if recover() != nil { // nothing was written yet: decideStudio has its own
			v.log.Error("a request of Copilot Studio failed in an unexpected way", "company", company)
			refuseStudio(w, http.StatusServiceUnavailable)
		}
	}()
	token := ""
	if values := r.Header.Values("Authorization"); len(values) == 1 && len(values[0]) > 7 && strings.EqualFold(values[0][:7], "Bearer ") {
		token = values[0][7:]
	}
	if err := v.tokens.Check(r.Context(), token, *access.studio); err != nil {
		v.studio.Refused(company)
		if errors.Is(err, entra.ErrAway) {
			v.log.Error("nobody can say if a token is right", "company", company, "error", err)
			refuseStudio(w, http.StatusServiceUnavailable)
			return
		}
		if entra.ByVendor(err) {
			v.log.Warn("a token of the company was refused", "company", company, "reason", err)
		}
		w.Header().Set("Connection", "close") // the body is not read
		refuseStudio(w, http.StatusUnauthorized)
		return
	}
	if action == "validate" {
		if !v.studio.Ready(r.Context(), company) {
			refuseStudio(w, http.StatusServiceUnavailable)
			return
		}
		answer(w, http.StatusOK, struct {
			Good   bool   `json:"isSuccessful"`
			Status string `json:"status"`
		}{true, "OK"})
		return
	}
	result, ok := v.decideStudio(w, r, arrived, company, access.studio.Tenant)
	if !ok {
		v.studio.Refused(company)
		refuseStudio(w, http.StatusServiceUnavailable)
		return
	}
	body := copilotstudio.Allow()
	if !result.Allow {
		// The numbers are the same in both packages.
		body = copilotstudio.Block(int(result.Why), result.Reason, result.Reference)
	}
	secure(w, "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	_ = http.NewResponseController(w).Flush()
	if time.Since(arrived) > lateAfter {
		v.studio.Late(company)
	}
	if result.After != nil {
		result.After()
	}
}

// decideStudio always has an answer in time. From here on, everything that does not work
// is a block, because an error could let the tool run. It is not ok only when the company
// has no policies.
func (v *vendors) decideStudio(w http.ResponseWriter, r *http.Request, arrived time.Time, company, tenant string) (cloud.Answer, bool) {
	ctx, cancel := context.WithDeadline(r.Context(), arrived.Add(blockAfter))
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(arrived.Add(blockAfter)) // only a test has no deadlines
	body, free, status := v.read(ctx, r, copilotstudio.MaxBody)
	if status != http.StatusOK {
		cancel()
		free()
		// When the connection ends in the middle of a body, the vendor never reads the answer,
		// and that counts as an error. So the rest is read and thrown away while there is time.
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			w.Header().Set("Connection", "close")
		}
		return v.studio.Unseen(company, "It is too large, or it did not come in time."), true
	}
	_ = control.SetReadDeadline(time.Time{})
	type outcome struct {
		cloud.Answer
		ok bool
	}
	done := make(chan outcome, 1)
	go func() {
		defer cancel()
		defer free()
		defer func() {
			if recover() != nil {
				v.log.Error("a request of Copilot Studio failed in an unexpected way", "company", company)
				done <- outcome{v.studio.Unseen(company, "Something in Pharos did not work."), true}
			}
		}()
		frame, err := copilotstudio.Read(body)
		if err != nil {
			done <- outcome{v.studio.Unseen(company, "It cannot be read."), true}
			return
		}
		if frame.Organization != tenant {
			done <- outcome{v.studio.Unseen(company, "Its agent belongs to another company."), true}
			return
		}
		frame.RequestID = rand.Text() // the vendor has no ID that counts only once
		inner, end := context.WithDeadline(ctx, arrived.Add(storeUntil))
		defer end()
		result, err := v.studio.Decide(inner, company, frame)
		switch {
		case errors.Is(err, cloud.ErrNoPolicies):
			done <- outcome{}
		case ctx.Err() != nil: // nobody waits any more
		case inner.Err() != nil:
			done <- outcome{v.studio.Unseen(company, noTime), true}
		case err != nil:
			done <- outcome{v.studio.Unseen(company, "Something in Pharos did not work."), true}
		default:
			done <- outcome{result, true}
		}
	}()
	select {
	case one := <-done:
		return one.Answer, one.ok
	case <-ctx.Done():
	}
	select { // both can be ready
	case one := <-done:
		return one.Answer, one.ok
	default:
		return v.studio.Unseen(company, noTime), true
	}
}

// refuseStudio answers with an error in the form of the vendor.
func refuseStudio(w http.ResponseWriter, status int) {
	answer(w, status, struct {
		Code    int    `json:"errorCode"`
		Message string `json:"message"`
		Status  int    `json:"httpStatus"`
	}{status, refusals[status], status})
}
