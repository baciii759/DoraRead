package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMixedSupplementHonorsTargetsAndPreservesOriginalHeadings(t *testing.T) {
	const document = "# 资料\n## 搜索\n### 1. 召回\n原答案。\n##### 示例\n原示例。\n## 训练\n### 2. 微调\n原说明。"
	source := []byte(strings.ReplaceAll(document, "\n", "\r\n"))
	sections := markdownOutline(source)
	input := SupplementInput{Mode: "auto"}
	data, _ := marshalSupplementChanges(
		SupplementPlan{"new", "h4", "如何采样", "新答案乙。", "训练主题"},
		SupplementPlan{"new", "h1", "如何排序", "新答案甲。", "搜索主题"},
		SupplementPlan{"existing", "h5", "", "微调补充。", "已有问题乙"},
		SupplementPlan{"existing", "h2", "", "#### 条件\n召回补充。", "已有问题甲"},
	)
	plans, issues := checkedSupplementPlans(data, sections, input)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	preview, err := integrateSupplementPlans(source, sections, input, plans)
	if err != nil {
		t.Fatal(err)
	}
	content := preview["content"].(string)
	if strings.Contains(strings.ReplaceAll(content, "\r\n", ""), "\n") {
		t.Fatal("changed line endings")
	}
	headings := markdownOutline([]byte(content))
	var titles []string
	for _, h := range headings {
		titles = append(titles, h.Title)
	}
	if strings.Join(titles, "/") != "资料/搜索/1. 召回/条件/示例/2. 如何排序/训练/3. 微调/4. 如何采样" || headings[3].ParentID != headings[4].ParentID {
		t.Fatal(content)
	}
	for _, question := range []struct {
		index int
		text  string
	}{{2, "召回补充。"}, {5, "新答案甲。"}, {7, "微调补充。"}, {8, "新答案乙。"}} {
		h := headings[question.index]
		if !strings.Contains(content[h.Body:h.End], question.text) || !strings.Contains(preview["fragment"].(string), question.text) {
			t.Fatal("missing question content", h)
		}
	}
	if preview["action"] != "mixed" || !preview["renumbered"].(bool) {
		t.Fatal(preview["action"])
	}
}

func TestBatchRejectsInvalidDestinationsAsAWhole(t *testing.T) {
	sections := markdownOutline([]byte("# 文档\n## 分类\n### 问题\n"))
	existing := SupplementPlan{"existing", "h2", "", "补充", "匹配问题"}
	newQuestion := SupplementPlan{"new", "h1", "新问题", "答案", "匹配分类"}
	for _, tc := range []struct {
		input SupplementInput
		plans []SupplementPlan
		field string
	}{
		{SupplementInput{Mode: "auto"}, []SupplementPlan{existing, {"existing", "bad", "", "正文", "说明"}}, "changes[1].targetId"},
		{SupplementInput{Mode: "auto"}, []SupplementPlan{existing, existing}, "changes[1].targetId"},
		{SupplementInput{Mode: "auto"}, []SupplementPlan{newQuestion, newQuestion}, "changes[1].targetId"},
		{SupplementInput{Mode: "existing", TargetID: "h2"}, []SupplementPlan{existing, newQuestion}, "changes[1].action"},
	} {
		data, _ := marshalSupplementChanges(tc.plans...)
		_, issues := checkedSupplementPlans(data, sections, tc.input)
		found := false
		for _, issue := range issues {
			if issue.Field == tc.field {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected %s: %v", tc.field, issues)
		}
	}
	for _, raw := range []string{`{}`, `{"changes":[]}`, `{"changes":null}`, `{"changes":[{}],"changes":[]}`, `{"changes":[{}],"extra":true}`} {
		if _, err := supplementItems([]byte(raw)); err == nil {
			t.Fatal("accepted", raw)
		}
	}
}

func TestSupplementPromptDecisionTable(t *testing.T) {
	var rules struct {
		Scope  map[string]string `json:"conversationScope"`
		Action map[string]struct{ TargetID, Title, Markdown string }
		Mode   map[string]struct {
			AllowedActions []string
			TargetID       string
		}
	}
	if err := json.Unmarshal([]byte(supplementDecisionRules), &rules); err != nil {
		t.Fatal(err)
	}
	if rules.Scope["turn"] == "" || rules.Scope["conversation"] == "" || rules.Action["existing"].TargetID == "" || rules.Action["existing"].Title != "" || rules.Action["new"].Title == "" {
		t.Fatal("incomplete scope or action rules")
	}
	for name, want := range map[string]string{"auto": "new,existing", "new": "new", "existing": "existing"} {
		if strings.Join(rules.Mode[name].AllowedActions, ",") != want || rules.Mode[name].TargetID == "" {
			t.Errorf("unexpected %s mode rule", name)
		}
	}
	if !strings.Contains(fallbackPrompt(doraPromptSupplement), supplementDecisionRules) {
		t.Fatal("runtime prompt is missing the decision table")
	}
}
