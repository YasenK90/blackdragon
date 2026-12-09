package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Autumn-27/norma/skill"
	actool "github.com/Autumn-27/norma/tool"

	"github.com/blackdragon/blackdragon/internal/skillrouter"
)

// routeSkillTool is a read-only tool the agent can call to pick ONE skill for a
// task hint from the skills visible to it — redcat's router, small and Go-native.
// It names a single best skill above a floor, or says honestly that nothing
// matched (never force-fitting an unrelated skill). Deterministic; no model call.
func routeSkillTool(reg *skill.Registry) actool.CoreTool {
	return wrTool("route_skill",
		"Given a short description of what you are about to do, name the single best skill to load from the skills available to you. Returns the skill name + description, or a no-match notice when none is relevant (do not force-fit an unrelated skill).",
		objSchema(map[string]any{
			"hint": strParam("a sentence describing the task / technique you need, e.g. 'test SQL injection in the login parameter'"),
		}, "hint"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct{ Hint string }
			_ = json.Unmarshal(in, &a)
			hint := strings.TrimSpace(a.Hint)
			if hint == "" {
				return actool.Errorf("hint is required"), nil
			}
			if reg == nil {
				return actool.Text("no skill matched: this run has no skills loaded"), nil
			}
			docs := make([]skillrouter.Doc, 0)
			byName := map[string]skill.Skill{}
			for _, sk := range reg.List() {
				name := strings.TrimSpace(sk.Name)
				if name == "" && sk.Dir != "" {
					name = sk.Dir
				}
				id := name
				docs = append(docs, skillrouter.Doc{ID: id, Name: sk.Name, Description: sk.Description, WhenToUse: sk.WhenToUse})
				byName[id] = sk
			}
			best, ok := skillrouter.Best(hint, docs)
			if !ok {
				return actool.Text("no skill matched: nothing in the available skills is relevant to that hint; proceed without forcing an unrelated skill"), nil
			}
			sk := byName[best.ID]
			desc := strings.TrimSpace(sk.Description)
			if desc == "" {
				desc = "(no description)"
			}
			return actool.Text(fmt.Sprintf("best skill: %s — %s\nLoad it with the skill tool to read its instructions.", best.ID, desc)), nil
		})
}
