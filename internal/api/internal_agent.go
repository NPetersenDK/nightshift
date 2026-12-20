package api

import (
	"fmt"
	"net/http"
	"strings"

	"nightshift/internal/auth"
	"nightshift/internal/runner"
	"nightshift/internal/store"
	"nightshift/internal/webhook"
)

func (s *Server) verifyRunAuth(r *http.Request) (*auth.RunClaims, error) {
	scheme, tok, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return nil, auth.ErrUnauthenticated
	}
	claims, err := s.Sessions.VerifyRunToken(strings.TrimSpace(tok))
	if err != nil {
		return nil, err
	}
	if claims.RunID != r.PathValue("runId") {
		return nil, fmt.Errorf("run id mismatch")
	}
	return claims, nil
}

func (s *Server) handleInternalBootstrap(w http.ResponseWriter, r *http.Request) {
	claims, err := s.verifyRunAuth(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid run token")
		return
	}
	boot, ok := s.Runner.GetBootstrap(claims.RunID)
	if !ok {
		writeError(w, http.StatusNotFound, "bootstrap payload not found")
		return
	}
	writeJSON(w, http.StatusOK, boot)
}

func (s *Server) handleInternalClose(w http.ResponseWriter, r *http.Request) {
	claims, err := s.verifyRunAuth(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid run token")
		return
	}
	var req struct {
		ItemNumber  int64  `json:"itemNumber"`
		Comment     string `json:"comment"`
		CommentOnly bool   `json:"commentOnly"`
		NoCascade   bool   `json:"noCascade"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Comment) == "" {
		writeError(w, http.StatusBadRequest, "comment is required")
		return
	}
	targetNum := claims.ItemNumber
	if req.ItemNumber > 0 && req.ItemNumber != claims.ItemNumber {
		writeError(w, http.StatusForbidden, "run token is not scoped to this item")
		return
	}

	prs := webhook.ExtractPRURLs(req.Comment)
	res, err := store.CascadeClose(r.Context(), s.Store, claims.TeamID, targetNum, "Claude", req.Comment, prs, req.CommentOnly, req.NoCascade)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	lines := res.Lines
	if !req.CommentOnly {
		if run, err := s.Store.GetRun(r.Context(), claims.TeamID, claims.RunID); err == nil {
			run.PRLinks = store.MergePRLinks(run.PRLinks, prs)
			run.Summary = req.Comment
			_ = s.Store.SaveRun(r.Context(), run)
		}
		if team, err := s.Store.GetTeam(r.Context(), claims.TeamID); err == nil && team.WebhookURL != "" {
			itemURL := fmt.Sprintf("%s/?team=%s&item=%d", strings.TrimRight(s.Cfg.PublicURL, "/"), team.ID, targetNum)
			wh := webhook.Webhook{URL: team.WebhookURL, Format: team.WebhookFormat}
			if err := wh.Send(targetNum, res.Primary.Title, itemURL, prs); err != nil {
				lines = append(lines, "webhook failed: "+err.Error())
			} else {
				lines = append(lines, "webhook sent")
			}
		}
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "item_updated", TeamID: claims.TeamID, ItemNumber: targetNum, RunID: claims.RunID})
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}
