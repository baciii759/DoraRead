package main

import (
	"context"
	"strings"
)

type doraSyncResult struct {
	MCPServers int
	Prompts    int
	Skills     int
}

// syncDoraAssets is an explicit one-way bootstrap command, not startup
// behavior. It creates missing managed prompts and copies local Skills that do
// not yet exist in DoraEval. Existing remote assets are never overwritten.
func (s *Server) syncDoraAssets(ctx context.Context) (doraSyncResult, error) {
	result := doraSyncResult{}
	if s.dora == nil {
		return result, fail(503, "DORAEVAL_BASE_URL is not configured")
	}
	prompts, err := s.dora.ListPrompts(ctx)
	if err != nil {
		return result, err
	}
	existingPrompts := map[string]bool{}
	for _, prompt := range prompts {
		existingPrompts[prompt.Slug] = true
	}
	names := map[doraPromptKind]string{
		doraPromptReader:     "DoraRead System",
		doraPromptRoute:      "DoraRead Agent Route",
		doraPromptEdit:       "DoraRead Document Edit",
		doraPromptSupplement: "DoraRead Document Supplement",
	}
	for _, kind := range []doraPromptKind{doraPromptReader, doraPromptRoute, doraPromptEdit, doraPromptSupplement} {
		slug := s.dora.promptSlugs[kind]
		if slug == "" || existingPrompts[slug] {
			continue
		}
		if err := s.dora.CreatePrompt(ctx, slug, names[kind], fallbackPrompt(kind)); err != nil {
			return result, err
		}
		result.Prompts++
	}

	remote, err := s.dora.ListSkills(ctx, true)
	if err != nil {
		return result, err
	}
	remoteNames := map[string]bool{}
	for _, skill := range remote {
		remoteNames[strings.TrimSpace(skill.Name)] = true
	}
	local, err := s.localSkills()
	if err != nil {
		return result, err
	}
	for _, skill := range local {
		name := strings.TrimSpace(skill.Name)
		if name == "" || remoteNames[name] {
			continue
		}
		slug := "doraread-skill-" + strings.ToLower(skill.ID)
		if len(slug) > 64 {
			slug = slug[:64]
		}
		if _, err := s.dora.CreateSkillWithSlug(ctx, skill, slug); err != nil {
			return result, err
		}
		remoteNames[name] = true
		result.Skills++
	}
	result.MCPServers, err = s.importLocalMCPs(ctx)
	return result, err
}
