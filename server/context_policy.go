package main

import (
	"fmt"
	"os"
	"path/filepath"
)

type ContextPolicy struct {
	TriggerRatio        float64 `json:"triggerRatio"`
	TargetRatio         float64 `json:"targetRatio"`
	SafetyRatio         float64 `json:"safetyRatio"`
	ReplyTokens         int     `json:"replyTokens"`
	ThinkingReplyTokens int     `json:"thinkingReplyTokens"`
	FallbackWindow      int     `json:"fallbackWindow"`
	SummaryTokens       int     `json:"summaryTokens"`
	RecentTurns         int     `json:"recentTurns"`
}

func defaultContextPolicy() ContextPolicy {
	return ContextPolicy{TriggerRatio: .8, TargetRatio: .65, SafetyRatio: .05, ReplyTokens: 8192, ThinkingReplyTokens: 32768, FallbackWindow: 32768, SummaryTokens: 8192, RecentTurns: 2}
}
func (s *Server) policy() ContextPolicy {
	if s.contextPolicy != nil {
		return *s.contextPolicy
	}
	return defaultContextPolicy()
}
func (s *Server) configureContextPolicy() error {
	policy := defaultContextPolicy()
	if err := readJSON(filepath.Join(s.data, "context-policy.json"), &policy); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("context policy configuration unreadable")
	}
	if policy.TargetRatio <= 0 || policy.TargetRatio >= policy.TriggerRatio || policy.TriggerRatio >= 1 || policy.SafetyRatio <= 0 || policy.SafetyRatio >= .3 || policy.ReplyTokens < 256 || policy.ThinkingReplyTokens < 256 || policy.FallbackWindow < 4096 || policy.SummaryTokens < 256 || policy.RecentTurns < 1 {
		return fmt.Errorf("invalid context policy configuration")
	}
	s.contextPolicy = &policy
	return nil
}
