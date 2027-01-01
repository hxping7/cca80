package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"firerouter-iot/internal/model"
)

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	items := s.deps.Rules.List()
	if items == nil {
		items = []*model.Rule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	var rule model.Rule
	if !decodeJSON(w, r, &rule) {
		return
	}
	rule.ID = ""
	rule.CreatedAt = 0
	rule.UpdatedAt = 0
	rule.LastTriggeredAt = 0
	out, err := s.deps.Rules.Create(&rule)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_rule", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "rule_create", out.ID, out.Name)
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetRule(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	rule, ok := s.deps.Rules.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "rule_not_found", "规则不存在", nil)
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handleUpdateRule(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	if _, ok := s.deps.Rules.Get(id); !ok {
		writeErr(w, http.StatusNotFound, "rule_not_found", "规则不存在", nil)
		return
	}
	var rule model.Rule
	if !decodeJSON(w, r, &rule) {
		return
	}
	rule.ID = id
	rule.LastTriggeredAt = 0
	out, err := s.deps.Rules.Update(id, &rule)
	if err != nil {
		if strings.Contains(err.Error(), "不存在") {
			writeErr(w, http.StatusNotFound, "rule_not_found", "规则不存在", nil)
			return
		}
		writeErr(w, http.StatusBadRequest, "invalid_rule", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "rule_update", out.ID, out.Name)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	if _, ok := s.deps.Rules.Get(id); !ok {
		writeErr(w, http.StatusNotFound, "rule_not_found", "规则不存在", nil)
		return
	}
	if err := s.deps.Rules.Delete(id); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "rule_delete", id, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRunRule(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	if _, ok := s.deps.Rules.Get(id); !ok {
		writeErr(w, http.StatusNotFound, "rule_not_found", "规则不存在", nil)
		return
	}
	log, err := s.deps.Rules.RunNow(r.Context(), id)
	if err != nil {
		if errors.Is(err, errRuleNotFound) || strings.Contains(err.Error(), "不存在") {
			writeErr(w, http.StatusNotFound, "rule_not_found", "规则不存在", nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, "rule_run_failed", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "rule_run", id, log.Status)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "log": log})
}

func (s *Server) handleRuleLogs(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	ruleID := r.PathValue("id")
	if ruleID == "" {
		ruleID = r.URL.Query().Get("rule_id")
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	fetch := limit
	if status != "" {
		fetch = limit * 4
		if fetch > 1000 {
			fetch = 1000
		}
	}
	items, err := s.deps.Rules.Logs(ruleID, fetch)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	if status != "" {
		filtered := make([]*model.RuleLog, 0, limit)
		for _, l := range items {
			if l.Status == status {
				filtered = append(filtered, l)
				if len(filtered) >= limit {
					break
				}
			}
		}
		items = filtered
	}
	if items == nil {
		items = []*model.RuleLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// errRuleNotFound is only used for errors.Is checks; rules engines may return
// their own error containing "不存在".
var errRuleNotFound = errors.New("rule not found")
