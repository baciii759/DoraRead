package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

type PDFPage struct {
	Number int     `json:"number"`
	Start  int     `json:"start"`
	End    int     `json:"end"`
	Label  string  `json:"label"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}
type PDFOutline struct {
	Title string `json:"title"`
	Page  int    `json:"page"`
	Level int    `json:"level"`
}
type PDFMetadata struct {
	Hash       string       `json:"hash"`
	SourceFile string       `json:"sourceFile"`
	Bytes      int          `json:"bytes"`
	Pages      []PDFPage    `json:"pages"`
	Outline    []PDFOutline `json:"outline"`
	HasText    bool         `json:"hasText"`
	DraftID    string       `json:"draftId,omitempty"`
}
type PDFImport struct {
	Dimensions []struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"dimensions"`
	Name      string       `json:"name"`
	Data      string       `json:"data"`
	Pages     []string     `json:"pages"`
	Labels    []string     `json:"labels"`
	Outline   []PDFOutline `json:"outline"`
	SourceKey string       `json:"sourceKey"`
}

func utf16Length(text string) int { return len(utf16.Encode([]rune(text))) }

func (s *Server) importPDF(input PDFImport) (*Document, error) {
	if path.Base(input.Name) != input.Name || strings.ToLower(path.Ext(input.Name)) != ".pdf" || len(input.Name) > 250 || len(input.Name) < 5 {
		return nil, fail(400, "请选择 PDF 文件")
	}
	source, err := base64.StdEncoding.DecodeString(input.Data)
	if err != nil || len(source) < 8 || len(source) > 20<<20 || !bytes.Contains(source[:min(1024, len(source))], []byte("%PDF-")) {
		return nil, fail(400, "PDF 文件无效或超过 20 MB")
	}
	if len(input.Pages) == 0 || len(input.Pages) > 2000 || len(input.Outline) > 3000 {
		return nil, fail(413, "PDF 页数或目录过多，暂时无法导入")
	}
	hash := digest(source)
	for _, doc := range s.library.Documents {
		if doc.PDF != nil && doc.PDF.Hash == hash && (doc.Name == input.Name || input.SourceKey != "" && doc.SourceKey == input.SourceKey) {
			s.touch(doc)
			return doc, nil
		}
	}
	var content strings.Builder
	pages := []PDFPage{}
	position := 0
	hasText := false
	for i, text := range input.Pages {
		if !utf8.ValidString(text) || len(text) > 2<<20 {
			return nil, fail(413, "PDF 单页文字过长或编码无效")
		}
		prefix := fmt.Sprintf("[第 %d 页]\n", i+1)
		content.WriteString(prefix)
		position += utf16Length(prefix)
		label := fmt.Sprint(i + 1)
		if i < len(input.Labels) && len(input.Labels[i]) <= 100 {
			label = input.Labels[i]
		}
		width, height := 595.0, 842.0
		if i < len(input.Dimensions) {
			d := input.Dimensions[i]
			if d.Width > 0 && d.Width < 20000 && d.Height > 0 && d.Height < 20000 {
				width, height = d.Width, d.Height
			}
		}
		pages = append(pages, PDFPage{Width: width, Height: height, Number: i + 1, Start: position, End: position + utf16Length(text), Label: label})
		content.WriteString(text)
		content.WriteString("\n\n")
		position += utf16Length(text) + 2
		hasText = hasText || strings.TrimSpace(text) != ""
		if content.Len() > 8<<20 {
			return nil, fail(413, "PDF 提取文字超过 8 MB，请拆分文件")
		}
	}
	for _, item := range input.Outline {
		if item.Page < 1 || item.Page > len(pages) || item.Level < 1 || item.Level > 6 || len(item.Title) > 1000 {
			return nil, fail(400, "PDF 目录无效")
		}
	}
	text := content.String()
	version := digest([]byte(text))
	id := randomToken(16)
	file := hash + ".pdf"
	doc := &Document{ID: id, Name: input.Name, Title: strings.TrimSuffix(input.Name, path.Ext(input.Name)), Version: version, Modified: now(), Readonly: true, SourceKey: input.SourceKey, Assets: map[string]string{"pdf/source/" + file: file}, State: emptyState(), Revision: 1, PDF: &PDFMetadata{Hash: hash, SourceFile: file, Bytes: len(source), Pages: pages, Outline: input.Outline, HasText: hasText}}
	s.stageBlob(id, "content", version, []byte(text))
	s.stageBlob(id, "asset", file, source)
	s.library.Documents[id] = doc
	s.touch(doc)
	return doc, nil
}

func (s *Server) pdfDraft(doc *Document) (*Document, error) {
	if doc.PDF == nil {
		return nil, fail(400, "当前文件不是 PDF")
	}
	if existing := s.library.Documents[doc.PDF.DraftID]; existing != nil {
		s.touch(existing)
		return existing, nil
	}
	if !doc.PDF.HasText {
		return nil, fail(422, "此 PDF 没有可提取文字，需先通过 OCR 获取文字后再创建解析稿")
	}
	source, err := s.contents(doc)
	if err != nil {
		return nil, err
	}
	textRunes := utf16.Encode([]rune(string(source)))
	var markdown strings.Builder
	fmt.Fprintf(&markdown, "# %s\n\n", strings.ReplaceAll(doc.Title, "\n", " "))
	for _, page := range doc.PDF.Pages {
		if page.Start < 0 || page.End > len(textRunes) || page.End < page.Start {
			return nil, fail(500, "PDF 文字索引无效")
		}
		fmt.Fprintf(&markdown, "## 第 %d 页\n\n%s\n\n", page.Number, string(utf16.Decode(textRunes[page.Start:page.End])))
	}
	draft, err := s.importDocument(Import{Name: strings.TrimSuffix(doc.Name, path.Ext(doc.Name)) + " 解析稿.md", Content: markdown.String(), State: clone(doc.State), Force: true})
	if err != nil {
		return nil, err
	}
	draft.OriginPDF = doc.ID
	doc.PDF.DraftID = draft.ID
	doc.Revision++
	return draft, nil
}

// Called under the library transaction lock, after session authentication.
func (s *Server) servePDFSource(w http.ResponseWriter, r *http.Request, doc *Document) error {
	if r.Method != "GET" && r.Method != "HEAD" {
		return fail(405, "请求方法不支持")
	}
	if doc.PDF == nil {
		return fail(404, "PDF 原件不存在")
	}
	source, err := s.readBlob(doc.ID, "asset", doc.PDF.SourceFile)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="document.pdf"; filename*=UTF-8''`+url.PathEscape(doc.Name))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, doc.Name, time.Time{}, bytes.NewReader(source))
	return nil
}

func readonlyHelp(doc *Document) string {
	if doc.PDF != nil {
		return "PDF 原件不可编辑，请先打开可编辑解析稿"
	}
	return "当前文档只读，请先创建副本"
}
func validatePDFView(value any) bool {
	item, ok := value.(map[string]any)
	if !ok {
		return false
	}
	page, pok := item["page"].(float64)
	rotation, rok := item["rotation"].(float64)
	if !pok || page < 1 || page > 2000 || page != float64(int(page)) || !rok || rotation < 0 || rotation >= 360 || int(rotation)%90 != 0 || rotation != float64(int(rotation)) {
		return false
	}
	switch zoom := item["zoom"].(type) {
	case string:
		return zoom == "fit-width" || zoom == "fit-page"
	case float64:
		return zoom >= .1 && zoom <= 4
	}
	return false
}
