package main

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

func readSkillArchive(data []byte) (Object, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fail(400, "ZIP 文件无法读取，请检查文件是否完整或是否已加密")
	}
	if len(archive.File) > 128 {
		return nil, fail(413, "压缩包文件过多，请仅打包需要导入的一个 Skill")
	}
	var selected *zip.File
	var expanded uint64
	files := 0
	for _, file := range archive.File {
		name := strings.TrimSuffix(file.Name, "/")
		for strings.HasPrefix(name, "./") {
			name = strings.TrimPrefix(name, "./")
		}
		if strings.ContainsAny(name, "\\:\x00") || path.IsAbs(name) || name != path.Clean(name) || name == ".." || strings.HasPrefix(name, "../") || (!file.FileInfo().IsDir() && !file.Mode().IsRegular()) {
			return nil, fail(400, "压缩包包含无效路径或特殊文件，请重新打包")
		}
		if file.UncompressedSize64 > 2<<20 || expanded > (2<<20)-file.UncompressedSize64 {
			return nil, fail(413, "压缩包解压后超过 2 MB，请移除无关附件")
		}
		expanded += file.UncompressedSize64
		if file.FileInfo().IsDir() || strings.HasPrefix(name, "__MACOSX/") || strings.HasPrefix(path.Base(name), ".") {
			continue
		}
		files++
		if strings.EqualFold(path.Base(name), "SKILL.md") {
			if selected != nil {
				return nil, fail(400, "压缩包中有多个 SKILL.md，请每次导入一个 Skill")
			}
			selected = file
		}
	}
	if selected == nil {
		return nil, fail(400, "压缩包中没有 SKILL.md，请将规则文件放在根目录或 Skill 文件夹内")
	}
	if selected.UncompressedSize64 > 32000 {
		return nil, fail(413, "SKILL.md 超过 32 KB，请缩短规则内容")
	}
	reader, err := selected.Open()
	if err != nil {
		return nil, fail(400, "SKILL.md 无法解压，请检查压缩格式或加密设置")
	}
	defer reader.Close()
	content, err := io.ReadAll(io.LimitReader(reader, 32001))
	if err != nil {
		return nil, fail(400, "SKILL.md 解压校验失败，请重新打包")
	}
	if len(content) > 32000 {
		return nil, fail(413, "SKILL.md 超过 32 KB，请缩短规则内容")
	}
	if !utf8.Valid(content) || strings.TrimSpace(string(content)) == "" {
		return nil, fail(400, "SKILL.md 必须是非空的 UTF-8 文本")
	}
	return Object{"content": string(content), "filename": selected.Name, "ignoredFiles": files - 1}, nil
}

func (s *Server) serveSkillArchive(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		aiError(w, fail(405, "请求方法不支持"))
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5<<20))
	if err != nil {
		aiError(w, fail(413, "ZIP 文件超过 5 MB，请移除无关附件"))
		return
	}
	value, err := readSkillArchive(data)
	if err != nil {
		aiError(w, err)
		return
	}
	jsonResponse(w, 200, value)
}
