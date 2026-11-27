package main

import (
	"encoding/json"
	"strings"
)

type CommentCitation struct {
	ThreadID  string `json:"threadId"`
	MessageID string `json:"messageId,omitempty"`
	Author    string `json:"author"`
	Text      string `json:"text"`
}

func (s *Server) resolveCommentCitation(doc *Document, input *CommentCitation) (*CommentCitation, error) {
	if input == nil {
		return nil, nil
	}
	if len(input.ThreadID) > 160 || len(input.MessageID) > 160 || len(input.Text) > 64000 {
		return nil, fail(413, "旁注内容过长，请从消息菜单中引用单条消息")
	}
	data, err := json.Marshal(doc.State["comments"])
	if err != nil {
		return nil, err
	}
	var threads []struct {
		ID       string `json:"id"`
		Messages []struct {
			ID     string `json:"id"`
			Author string `json:"author"`
			Text   string `json:"text"`
		} `json:"messages"`
	}
	if err = json.Unmarshal(data, &threads); err != nil {
		return nil, err
	}
	for _, thread := range threads {
		if thread.ID != input.ThreadID {
			continue
		}
		result := &CommentCitation{ThreadID: thread.ID, MessageID: input.MessageID, Author: "旁注讨论"}
		parts := []string{}
		for _, message := range thread.Messages {
			if input.MessageID != "" {
				if message.ID != input.MessageID {
					continue
				}
				result.Author = message.Author
				parts = append(parts, message.Text)
			} else {
				parts = append(parts, message.Author+"："+message.Text)
			}
		}
		if len(parts) == 0 {
			return nil, fail(404, "引用的旁注消息已删除，请重新选择")
		}
		result.Text = strings.Join(parts, "\n\n")
		if len(result.Text) > 64000 {
			return nil, fail(413, "整条讨论过长，请从消息菜单中引用单条消息")
		}
		if input.Text != "" && input.Text != result.Text {
			return nil, fail(409, "旁注已更新，请重新引用后提问")
		}
		return result, nil
	}
	return nil, fail(404, "引用的旁注已删除，请重新选择")
}
