package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRequiresSourceVerbatim(t *testing.T) {
	for _, question := range []string{"补充完整内容", "查找原文", "把全文写进文档", "补充正文内容"} {
		if !requiresSourceVerbatim(question) {
			t.Fatalf("expected verbatim request: %s", question)
		}
	}
	for _, question := range []string{"总结一下这篇文章", "解释这段代码", "帮我改写标题"} {
		if requiresSourceVerbatim(question) {
			t.Fatalf("unexpected verbatim request: %s", question)
		}
	}
}

func TestValidateDocumentEditSourcesRejectsSynopsis(t *testing.T) {
	source := strings.Repeat("清显在月修寺外等候，聪子最终没有出来相见。", 10)
	invented := strings.Repeat("这是一个原创概述，与松枝清显和本多繁邦的真实经历无关。", 10)
	plan := DocumentEditPlan{Edits: []DocumentEditOperation{{
		Op:      "insert_after",
		Find:    "# 春雪",
		Content: "\n\n## 故事梗概\n\n" + invented,
	}}}
	issues := validateDocumentEditSources(plan, source)
	if len(issues) == 0 {
		t.Fatal("invented synopsis was accepted as source text")
	}
	if !strings.Contains(issues[0].Message, "逐字核对") {
		t.Fatalf("unexpected issue: %s", issues[0].Message)
	}
}

func TestValidateDocumentEditSourcesAcceptsVerbatimText(t *testing.T) {
	source := strings.Repeat("清显在月修寺外等候，聪子最终没有出来相见。", 10)
	plan := DocumentEditPlan{Edits: []DocumentEditOperation{{
		Op:      "insert_after",
		Find:    "# 春雪",
		Content: "\n\n## 第一章\n\n" + source,
	}}}
	if issues := validateDocumentEditSources(plan, source); len(issues) != 0 {
		t.Fatalf("verbatim source text was rejected: %v", issues)
	}
}

func TestValidateDocumentEditSourcesAcceptsNearVerbatimText(t *testing.T) {
	source := "依照惯例，宫中歌会的预选作品按地位从下往上顺序发表，第一个先念标题，再念官位姓名；以后的人不念标题，一开始就念官位姓名，然后进入正文。清显把宫内省的许可证和四个人联名的寄人名单拿给父亲看。"
	// A single dropped character and changed punctuation must not reject an
	// otherwise verbatim excerpt.
	content := "依照惯例，宫中歌会的预选作品按地位从下往顺序发表，第一个先念标题，再念官位姓名；以后的人不念标题，一开始就念官位姓名，然后进入正文。清显把宫内省的许可证和四个人联名的寄人名单拿给父亲看。"
	plan := DocumentEditPlan{Edits: []DocumentEditOperation{{
		Op:      "insert_after",
		Find:    "# 春雪",
		Content: "\n\n## 第五十章节选\n\n" + content,
	}}}
	if issues := validateDocumentEditSources(plan, source); len(issues) != 0 {
		t.Fatalf("near-verbatim excerpt was rejected: %v", issues)
	}
}

func TestValidateDocumentEditSourcesRejectsLinkOnlyEdit(t *testing.T) {
	source := "依照惯例，宫中歌会的预选作品按地位从下往上顺序发表，第一个先念标题，再念官位姓名。"
	plan := DocumentEditPlan{Edits: []DocumentEditOperation{{
		Op:      "insert_after",
		Find:    "# 春雪",
		Content: "\n\n[《春雪》正版阅读入口（QQ 阅读）](https://book.qq.com/book-detail/35523642)\n",
	}}}
	if issues := validateDocumentEditSources(plan, source); len(issues) == 0 {
		t.Fatal("link-only edit was accepted as source content")
	}
}

func TestValidateDocumentEditSourcesRejectsWhenNothingFetched(t *testing.T) {
	plan := DocumentEditPlan{Edits: []DocumentEditOperation{{
		Op:      "insert_after",
		Find:    "# 春雪",
		Content: "\n\n" + strings.Repeat("没有打开网页就写入的正文内容。", 20),
	}}}
	if issues := validateDocumentEditSources(plan, ""); len(issues) == 0 {
		t.Fatal("content without fetched source was accepted")
	}
}

func TestResearchSourceTextOnlyUsesFetchedPages(t *testing.T) {
	data, err := json.Marshal([]Object{
		{"tool": "search_web", "result": `{"results":[{"title":"索引摘要"}]}`},
		{"tool": "fetch_web_page", "result": `{"text":"实际抓取的页面正文"}`},
		{"tool": "fetch_web_page", "result": `{"error":"抓取失败"}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, fetched := researchSourceText(string(data))
	if !fetched {
		t.Fatal("fetch attempt was not detected")
	}
	if text != "实际抓取的页面正文" {
		t.Fatalf("unexpected source text: %q", text)
	}
	if strings.Contains(text, "索引摘要") {
		t.Fatal("search snippets must not be treated as source text")
	}
}
