package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	jevDefaultBaseURL = "https://ai-gateway.edgeone.link"
	jevDefaultModel   = "@makers/jev"
)

// JevClient calls EdgeOne's TypeSafe System One endpoint. Jev returns
// structured decisions, not chat completions, so it is only used by the
// route_question tool.
type JevClient struct {
	URL    string
	APIKey string
	Model  string
	Client *http.Client
}

type jevQuestion struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
	Criteria     Object `json:"criteria,omitempty"`
}

type jevRequest struct {
	Model     string                 `json:"model"`
	State     any                    `json:"state"`
	Questions map[string]jevQuestion `json:"questions"`
}

type jevAnswer struct {
	Type          string             `json:"type"`
	Choice        string             `json:"choice"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
}

type jevResponse struct {
	Model   string               `json:"model"`
	Answers map[string]jevAnswer `json:"answers"`
	Usage   aiUsage              `json:"usage"`
}

type jevDecision struct {
	Action        string
	Confidence    float64
	Probabilities map[string]float64
	Usage         aiUsage
	Model         string
}

func configureJev() (*JevClient, error) {
	key := strings.TrimSpace(os.Getenv("JEV_API_KEY"))
	if key == "" {
		return nil, nil
	}
	base := strings.TrimSpace(os.Getenv("JEV_BASE_URL"))
	if base == "" {
		base = jevDefaultBaseURL
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("JEV_BASE_URL must be an HTTP(S) origin without credentials, query or fragment")
	}
	model := strings.TrimSpace(os.Getenv("JEV_MODEL"))
	if model == "" {
		model = jevDefaultModel
	}
	return &JevClient{
		URL:    strings.TrimRight(base, "/") + "/v1/systemone",
		APIKey: key,
		Model:  model,
		Client: &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func jevRouteState(input AIInput, title string) Object {
	state := Object{
		"documentTitle":   title,
		"scope":           input.Scope,
		"selectedText":    input.Anchor.Quote,
		"before":          input.Anchor.Prefix,
		"after":           input.Anchor.Suffix,
		"recentChat":      input.History,
		"question":        input.Question,
		"attachmentCount": len(input.AttachmentIDs),
	}
	if input.PendingEdit != nil {
		state["pendingEdit"] = input.PendingEdit
	}
	return state
}

const jevRouteInstructions = `判断用户最新消息应该走 answer 还是 edit。

answer：解释、分析、总结、翻译、举例、比较、头脑风暴、询问建议，或用户只是想知道某件事。回答内容本身不需要持久写入文档。
edit：用户明确要求修改当前文档并希望结果保存到文档中，例如新增、删除、替换、改写、润色、优化、移动、重排、补充或更新标题、段落、章节和正文。

结合 recentChat 理解“继续改”“把刚才那段删掉”“再短一点”等指代。仅当用户的最新意图是持久修改文档时选择 edit；如果主要是在咨询怎么做、请求示例或只想得到回答，选择 answer。无法确定时选择 answer，避免误改文档。

如果 pendingEdit 存在，表示当前文档已有一份等待用户确认的修改提案。用户的新消息可能是在继续调整这份提案（选择 edit），也可能是在问一个与提案无关的问题（选择 answer），按最新消息的主要意图判断。`

const jevRouteAnswerCriteria = "普通问答、解释、分析、总结、翻译、举例、比较、建议或咨询，回答内容不需要写入文档。"
const jevRouteEditCriteria = "用户明确要求新增、删除、替换、改写、润色、移动、重排或更新当前文档内容，并希望结果保存到文档中。"

func (j *JevClient) route(ctx context.Context, input AIInput, title string) (jevDecision, error) {
	request := jevRequest{
		Model: j.Model,
		State: jevRouteState(input, title),
		Questions: map[string]jevQuestion{
			"action": {
				Type:         "choice",
				Instructions: jevRouteInstructions,
				Criteria: Object{
					"answer": jevRouteAnswerCriteria,
					"edit":   jevRouteEditCriteria,
				},
			},
		},
	}
	state, _ := ctx.Value(contextCallKey{}).(contextCall)
	if state.Span != nil && state.Span.span != nil {
		state.Span.span.SetRequest(Object{"stage": "route_jev", "request": request})
	}
	body, err := json.Marshal(request)
	if err != nil {
		return jevDecision{}, fail(500, "无法生成 Jev 路由请求")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, j.URL, bytes.NewReader(body))
	if err != nil {
		return jevDecision{}, fail(502, "无法创建 Jev 路由请求")
	}
	httpRequest.Header.Set("Authorization", "Bearer "+j.APIKey)
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := j.Client.Do(httpRequest)
	if err != nil {
		return jevDecision{}, fmt.Errorf("Jev request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
		failure := &upstreamCallError{Status: response.StatusCode, Message: "意图路由服务暂时无法完成请求", Body: string(detail), RequestID: response.Header.Get("X-Request-ID")}
		if state.Span != nil && state.Span.span != nil {
			state.Span.span.AddEvent("route fallback", failure.Diagnostics())
		}
		return jevDecision{}, failure
	}
	var value jevResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&value); err != nil {
		return jevDecision{}, errors.New("Jev returned an unreadable decision")
	}
	if state.Span != nil && state.Span.span != nil {
		state.Span.span.SetResponse(value)
	}
	answer, ok := value.Answers["action"]
	if !ok || answer.Type != "choice" || answer.Choice != "answer" && answer.Choice != "edit" {
		return jevDecision{}, errors.New("Jev returned an invalid route decision")
	}
	model := strings.TrimSpace(value.Model)
	if model == "" {
		model = j.Model
	}
	return jevDecision{Action: answer.Choice, Confidence: answer.Confidence, Probabilities: answer.Probabilities, Usage: value.Usage, Model: model}, nil
}
