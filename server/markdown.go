package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

type OutlineSection struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Level    int    `json:"level"`
	ParentID string `json:"parentId"`
	Start    int    `json:"-"`
	Body     int    `json:"-"`
	End      int    `json:"-"`
}

var numberedTitle = regexp.MustCompile(`^([0-9]+)\.[ \t]+`)
var atxPrefix = regexp.MustCompile(`^[ \t]{0,3}#{1,6}[ \t]+`)
var atxHeadingLine = regexp.MustCompile(`^( {0,3})(#{1,6})[ \t]+`)
var setextMarker = regexp.MustCompile(`^[ \t]{0,3}(=+|-+)[ \t]*\r?$`)
var closingHeadingHashes = regexp.MustCompile(`[ \t]+#+[ \t]*$`)

func lineEnd(source []byte, start int) int {
	if n := bytes.IndexByte(source[start:], '\n'); n >= 0 {
		return start + n + 1
	}
	return len(source)
}

func markdownOutline(source []byte) []OutlineSection {
	root := goldmark.DefaultParser().Parse(text.NewReader(source))
	sections := []OutlineSection{}
	stack := []int{}
	for node := root.FirstChild(); node != nil; node = node.NextSibling() {
		h, ok := node.(*ast.Heading)
		if !ok || h.Lines().Len() == 0 {
			continue
		}
		var title strings.Builder
		_ = ast.Walk(h, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if entering {
				switch v := n.(type) {
				case *ast.Text:
					title.Write(v.Value(source))
					if v.SoftLineBreak() || v.HardLineBreak() {
						title.WriteByte(' ')
					}
				case *ast.String:
					title.Write(v.Value)
				}
			}
			return ast.WalkContinue, nil
		})
		first := h.Lines().At(0).Start
		start := bytes.LastIndexByte(source[:first], '\n') + 1
		last := h.Lines().At(h.Lines().Len() - 1).Stop
		body := last
		if body == 0 || source[body-1] != '\n' {
			body = lineEnd(source, body)
		}
		if body < len(source) && !atxPrefix.Match(source[start:lineEnd(source, start)]) && setextMarker.Match(bytes.TrimSuffix(source[body:lineEnd(source, body)], []byte("\n"))) {
			body = lineEnd(source, body)
		}
		for len(stack) > 0 && sections[stack[len(stack)-1]].Level >= h.Level {
			stack = stack[:len(stack)-1]
		}
		parent := "root"
		if len(stack) > 0 {
			parent = sections[stack[len(stack)-1]].ID
		}
		sections = append(sections, OutlineSection{ID: fmt.Sprintf("h%d", len(sections)), Title: strings.TrimSpace(title.String()), Level: h.Level, ParentID: parent, Start: start, Body: body, End: len(source)})
		stack = append(stack, len(sections)-1)
	}
	for i := range sections {
		for j := i + 1; j < len(sections); j++ {
			if sections[j].Level <= sections[i].Level {
				sections[i].End = sections[j].Start
				break
			}
		}
	}
	return sections
}

func balancedMarkdown(fragment string) bool {
	var fence byte
	size, math := 0, 0
	for _, line := range strings.Split(fragment, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		if indent <= 3 && len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			char := trimmed[0]
			n := 0
			for n < len(trimmed) && trimmed[n] == char {
				n++
			}
			if n >= 3 {
				if fence == 0 {
					fence, size = char, n
				} else if char == fence && n >= size && strings.TrimSpace(trimmed[n:]) == "" {
					fence = 0
				}
				continue
			}
		}
		if fence == 0 {
			math += strings.Count(line, "$$")
		}
	}
	return fence == 0 && math%2 == 0
}

func validateFragment(markdown string, level int) error {
	if !balancedMarkdown(markdown) {
		return fail(422, "补充内容中的代码块或公式尚未闭合，请重新整理")
	}
	root := goldmark.DefaultParser().Parse(text.NewReader([]byte(markdown)))
	err := ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if heading, ok := n.(*ast.Heading); ok && heading.Level <= level {
			return ast.WalkStop, fail(422, "补充内容包含上级标题，请重新整理为当前问题下的正文或小节")
		}
		switch n.(type) {
		case *ast.HTMLBlock, *ast.RawHTML:
			return ast.WalkStop, fail(422, "补充中的 HTML 请放入代码块，再重新整理")
		}
		return ast.WalkContinue, nil
	})
	return err
}

// A model can return a heading that is equal to or above the insertion point.
// Keep the authored hierarchy but move every heading below the target section.
func normalizeFragmentHeadings(markdown string, level int) string {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	atx := make([]int, len(lines))
	setext := make([]int, len(lines))
	minLevel := 0
	var fence byte
	fenceSize := 0
	for index, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		if indent <= 3 && len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			count := 0
			for count < len(trimmed) && trimmed[count] == trimmed[0] {
				count++
			}
			if count >= 3 {
				if fence == 0 {
					fence, fenceSize = trimmed[0], count
				} else if trimmed[0] == fence && count >= fenceSize && strings.TrimSpace(trimmed[count:]) == "" {
					fence = 0
				}
				continue
			}
		}
		if fence != 0 {
			continue
		}
		if match := atxHeadingLine.FindStringSubmatch(line); match != nil {
			atx[index] = len(match[2])
			if minLevel == 0 || atx[index] < minLevel {
				minLevel = atx[index]
			}
			continue
		}
		if index > 0 && strings.TrimSpace(lines[index-1]) != "" && setextMarker.MatchString(line) && !atxHeadingLine.MatchString(lines[index-1]) {
			setext[index] = 2
			if strings.HasPrefix(strings.TrimSpace(line), "=") {
				setext[index] = 1
			}
			if minLevel == 0 || setext[index] < minLevel {
				minLevel = setext[index]
			}
		}
	}
	if minLevel == 0 || minLevel > level {
		return markdown
	}

	remove := make([]bool, len(lines))
	delta := level - minLevel + 1
	for index := range lines {
		if setext[index] > 0 {
			title := strings.TrimSpace(lines[index-1])
			if level >= 6 {
				lines[index-1] = "**" + title + "**"
			} else {
				lines[index-1] = strings.Repeat("#", min(setext[index]+delta, 6)) + " " + title
			}
			remove[index] = true
			continue
		}
		if atx[index] == 0 {
			continue
		}
		match := atxHeadingLine.FindStringSubmatchIndex(lines[index])
		if match == nil {
			continue
		}
		if level >= 6 {
			title := strings.TrimSpace(lines[index][match[5]:])
			lines[index] = "**" + strings.TrimSpace(closingHeadingHashes.ReplaceAllString(title, "")) + "**"
		} else {
			lines[index] = lines[index][:match[4]] + strings.Repeat("#", min(atx[index]+delta, 6)) + lines[index][match[5]:]
		}
	}
	result := make([]string, 0, len(lines))
	for index, line := range lines {
		if !remove[index] {
			result = append(result, line)
		}
	}
	return strings.Join(result, "\n")
}

func sequentialDomain(source []byte, sections []OutlineSection, level, start, end int) bool {
	number := 0
	for _, section := range sections {
		if section.Level != level || section.Start < start || section.Start >= end {
			continue
		}
		line := string(source[section.Start:lineEnd(source, section.Start)])
		line = atxPrefix.ReplaceAllString(line, "")
		match := numberedTitle.FindStringSubmatch(line)
		number++
		if len(match) == 0 || match[1] != strconv.Itoa(number) {
			return false
		}
	}
	return number > 0
}

// Renumber only a recognized 1..N sequence, leaving all answer bytes intact.
func renumberQuestions(source []byte, level, start, end int) ([]byte, bool) {
	sections := markdownOutline(source)
	number, changes := 0, 0
	type edit struct {
		start, stop int
		text        string
	}
	edits := []edit{}
	for _, section := range sections {
		if section.Level != level || section.Start < start || section.Start >= end {
			continue
		}
		number++
		line := source[section.Start:lineEnd(source, section.Start)]
		prefix := atxPrefix.Find(line)
		position := section.Start + len(prefix)
		match := numberedTitle.FindIndex(source[position:lineEnd(source, section.Start)])
		stop := position
		if match != nil {
			stop += match[1]
		}
		replacement := strconv.Itoa(number) + ". "
		if string(source[position:stop]) != replacement {
			edits = append(edits, edit{position, stop, replacement})
			changes++
		}
	}
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		source = append(append(append([]byte{}, source[:e.start]...), e.text...), source[e.stop:]...)
	}
	return source, changes > 1
}
