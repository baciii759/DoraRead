package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	minGroundedSourceRunes = 40
	minSourceClauseRunes   = 12
	minClauseBigramMatch   = 80
)

// requiresSourceVerbatim reports whether the request asks for the actual text
// of an external source rather than a summary or commentary.
func requiresSourceVerbatim(question string) bool {
	question = strings.ToLower(strings.TrimSpace(question))
	for _, marker := range []string{"原文", "全文", "完整内容", "完整正文", "全书", "正文内容", "逐字", "原样"} {
		if strings.Contains(question, marker) {
			return true
		}
	}
	return false
}

// researchSourceText extracts the text of pages that were actually fetched in
// this turn. Search snippets are intentionally excluded: they are indexes, not
// verified source text.
func researchSourceText(data string) (string, bool) {
	if strings.TrimSpace(data) == "" {
		return "", false
	}
	var results []struct {
		Tool   string `json:"tool"`
		Result string `json:"result"`
	}
	if json.Unmarshal([]byte(data), &results) != nil {
		return "", false
	}
	texts := []string{}
	fetched := false
	for _, result := range results {
		if result.Tool != webFetchTool.Name {
			continue
		}
		fetched = true
		var page struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(result.Result), &page) == nil && strings.TrimSpace(page.Text) != "" {
			texts = append(texts, page.Text)
		}
	}
	return strings.Join(texts, "\n\n"), fetched
}

// validateDocumentEditSources rejects inserted text that cannot be found in
// the fetched pages. This stops synopsis, paraphrase or invention from being
// presented as the requested original text.
func validateDocumentEditSources(plan DocumentEditPlan, sourceText string) []supplementValidationIssue {
	added := strings.Builder{}
	for _, operation := range plan.Edits {
		switch operation.Op {
		case "replace":
			added.WriteString(operation.Replace)
			added.WriteString("\n")
		case "insert_before", "insert_after":
			added.WriteString(operation.Content)
			added.WriteString("\n")
		}
	}
	clauses := sourceClauses(added.String())
	if len(clauses) == 0 {
		return nil
	}
	source := normalizeSourceText(sourceText)
	grounded := 0
	if source != "" {
		for _, clause := range clauses {
			if clauseGrounded(source, clause) {
				grounded++
			}
		}
	}
	contentRunes := utf8.RuneCountInString(normalizeSourceText(added.String()))
	if grounded*2 >= len(clauses) && contentRunes >= minGroundedSourceRunes {
		return nil
	}
	return []supplementValidationIssue{{
		Field: "edits",
		Message: "补充内容没有在已读取的网页正文中逐字核对（" +
			strconv.Itoa(grounded) + "/" + strconv.Itoa(len(clauses)) + " 段可匹配）。" +
			"用户要求原文或完整内容时，只能使用工具实际返回并核对过的正文；" +
			"请从已读取正文中插入一段连续原文（至少约 80 字），并在 summary 说明覆盖范围；" +
			"不得只放链接、目录或说明，也不要插入改写、梗概或编造内容。",
	}}
}

// clauseGrounded accepts verbatim text and small copy differences such as a
// dropped character or changed punctuation, while rejecting paraphrases.
func clauseGrounded(source, clause string) bool {
	if strings.Contains(source, clause) {
		return true
	}
	runes := []rune(clause)
	if len(runes) < minSourceClauseRunes {
		return false
	}
	matched, total := 0, 0
	for index := 0; index+1 < len(runes); index++ {
		total++
		if strings.Contains(source, string(runes[index:index+2])) {
			matched++
		}
	}
	return total > 0 && matched*100 >= total*minClauseBigramMatch
}

func sourceClauses(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	fields := strings.FieldsFunc(text, func(r rune) bool {
		switch r {
		case '。', '！', '？', '；', '，', '、', ',', ';', '\n', '\r':
			return true
		}
		return false
	})
	clauses := []string{}
	for _, field := range fields {
		field = strings.TrimLeft(strings.TrimSpace(field), "#>*-• \t")
		normalized := normalizeSourceText(field)
		if utf8.RuneCountInString(normalized) >= minSourceClauseRunes {
			clauses = append(clauses, normalized)
		}
	}
	return clauses
}

func normalizeSourceText(text string) string {
	var builder strings.Builder
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}
