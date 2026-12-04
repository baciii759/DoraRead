package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxArchiveEntries      = 2000
	maxArchiveUncompressed = 256 << 20
	maxArchiveEntryBytes   = 8 << 20
	maxArchiveTextBytes    = 192 << 10
	maxArchiveListedPaths  = 400
)

type archiveInfo struct {
	Text    string
	Entries int
	Texts   int
}

var archiveSkipPrefixes = []string{".git/", "node_modules/", "vendor/", "__pycache__/", ".venv/", "venv/", "target/"}

func isArchiveMIME(kind string) bool {
	return kind == "application/zip"
}

func validZipArchive(data []byte) bool {
	return bytes.HasPrefix(data, []byte("PK\x03\x04")) || bytes.HasPrefix(data, []byte("PK\x05\x06")) || bytes.HasPrefix(data, []byte("PK\x07\x08"))
}

func archiveEntryName(file *zip.File) string {
	name, ok := archiveEntryPath(file.Name)
	if !ok {
		return ""
	}
	return name
}

// archiveEntryPath rejects absolute and parent-relative names instead of
// normalising them away, so a hostile archive cannot escape the listing.
func archiveEntryPath(name string) (string, bool) {
	name = strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\x00\r\n") {
		return "", false
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == ".." {
			return "", false
		}
	}
	clean := path.Clean(name)
	if clean == "" || clean == "." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func archiveSkipped(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range archiveSkipPrefixes {
		if strings.HasPrefix(lower, prefix) || strings.Contains(lower, "/"+prefix) {
			return true
		}
	}
	return false
}

func looksLikeText(data []byte) bool {
	if len(data) == 0 || bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	return utf8.Valid(data)
}

// analyzeArchive lists an archive and extracts a bounded plain-text digest.
// Binary files, dependency directories and oversized members are listed only.
func analyzeArchive(data []byte) (archiveInfo, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return archiveInfo{}, fail(415, "压缩包无法解析，请确认是有效的 ZIP 文件")
	}
	files := []*zip.File{}
	var declared int64
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() || entry.Mode()&os.ModeSymlink != 0 {
			continue
		}
		name := archiveEntryName(entry)
		if name == "" {
			continue
		}
		declared += int64(entry.UncompressedSize64)
		if declared > maxArchiveUncompressed {
			return archiveInfo{}, fail(413, "压缩包解压后超过 256 MiB，请拆分后再上传")
		}
		files = append(files, entry)
		if len(files) > maxArchiveEntries {
			return archiveInfo{}, fail(413, fmt.Sprintf("压缩包内文件超过 %d 个，请拆分后再上传", maxArchiveEntries))
		}
	}
	sort.Slice(files, func(i, j int) bool { return archiveEntryName(files[i]) < archiveEntryName(files[j]) })

	var out strings.Builder
	fmt.Fprintf(&out, "压缩包：%d 个文件", len(files))
	if len(files) == 0 {
		out.WriteString("（空压缩包）")
	}
	out.WriteString("\n")
	if len(files) > 0 {
		out.WriteString("文件列表：\n")
		listed := 0
		for _, entry := range files {
			if listed >= maxArchiveListedPaths {
				fmt.Fprintf(&out, "…其余 %d 个文件未列出\n", len(files)-listed)
				break
			}
			out.WriteString(archiveEntryName(entry))
			out.WriteString("\n")
			listed++
		}
	}

	remaining := maxArchiveTextBytes
	texts := 0
	var body strings.Builder
	for _, entry := range files {
		name := archiveEntryName(entry)
		if remaining <= 0 || archiveSkipped(name) || entry.UncompressedSize64 > maxArchiveEntryBytes {
			continue
		}
		stream, openErr := entry.Open()
		if openErr != nil {
			continue
		}
		content, readErr := io.ReadAll(io.LimitReader(stream, maxArchiveEntryBytes+1))
		stream.Close()
		if readErr != nil || len(content) > maxArchiveEntryBytes || !looksLikeText(content) {
			continue
		}
		text := limitTextBytes(string(content), remaining)
		if strings.TrimSpace(text) == "" {
			continue
		}
		fmt.Fprintf(&body, "\n---- 文件：%s ----\n%s\n", name, text)
		if len(text) < len(content) {
			body.WriteString("…（该文件已截断）\n")
		}
		remaining -= len(text)
		texts++
	}
	if texts == 0 {
		out.WriteString("\n未发现可读取的文本文件。\n")
	} else {
		fmt.Fprintf(&out, "\n已提取 %d 个文本文件", texts)
		if remaining <= 0 {
			out.WriteString("（达到文本提取上限，其余内容未读取）")
		}
		out.WriteString("：\n")
		out.WriteString(body.String())
	}
	return archiveInfo{Text: out.String(), Entries: len(files), Texts: texts}, nil
}
