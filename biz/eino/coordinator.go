/*
 * Copyright 2025 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package eino

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"github.com/RanFeng/ilog"
	"github.com/cloudwego/eino/components/prompt"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"github.com/cloudwego/eino-examples/flow/agent/deer-go/biz/consts"
	"github.com/cloudwego/eino-examples/flow/agent/deer-go/biz/infra"
	bizmodel "github.com/cloudwego/eino-examples/flow/agent/deer-go/biz/model"
)

func loadMsg(ctx context.Context, name string, opts ...any) (output []*schema.Message, err error) {
	err = compose.ProcessState[*bizmodel.State](ctx, func(_ context.Context, state *bizmodel.State) error {
		sysPrompt, err := infra.GetPromptTemplate(ctx, name)
		if err != nil {
			ilog.EventInfo(ctx, "get prompt template fail")
			return err
		}

		promptTemp := prompt.FromMessages(schema.Jinja2,
			schema.SystemMessage(sysPrompt),
			schema.MessagesPlaceholder("user_input", true),
		)

		variables := map[string]any{
			"locale":              state.Locale,
			"max_step_num":        state.MaxStepNum,
			"max_plan_iterations": state.MaxPlanIterations,
			"CURRENT_TIME":        time.Now().Format("2006-01-02 15:04:05"),
			"user_input":          state.Messages,
		}
		output, err = promptTemp.Format(ctx, variables)
		return err
	})
	return output, err
}

func isHandoffTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "handoff_to_planner", "hand_to_planner", "handofftoplanner":
		return true
	default:
		return false
	}
}

func lastUserText(messages []*schema.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i] != nil && messages[i].Role == schema.User {
			return strings.TrimSpace(messages[i].Content)
		}
	}
	return ""
}

func inferLocale(text string) string {
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Cyrillic):
			return "ru-RU"
		case unicode.In(r, unicode.Han):
			return "zh-CN"
		}
	}
	return "en-US"
}

func isLikelySmallTalk(text string) bool {
	s := strings.ToLower(strings.TrimSpace(text))
	if s == "" {
		return true
	}
	// Strip common punctuation for short greeting checks.
	trimmed := strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsPunct(r) || unicode.IsSpace(r)
	})
	switch trimmed {
	case "hi", "hello", "hey", "yo", "sup",
		"привет", "здравствуй", "здравствуйте", "хай", "хелло",
		"你好", "您好",
		"how are you", "what's your name", "what is your name",
		"как дела", "кто ты", "что ты умеешь":
		return true
	}
	if len([]rune(trimmed)) <= 12 && !strings.ContainsAny(trimmed, "?？") {
		for _, p := range []string{"hi ", "hello", "hey ", "привет", "здравств"} {
			if strings.HasPrefix(trimmed, p) {
				return true
			}
		}
	}
	return false
}

func handoffFromCoordinator(state *bizmodel.State, locale string) {
	if locale != "" {
		state.Locale = locale
	}
	if state.Locale == "" {
		state.Locale = inferLocale(lastUserText(state.Messages))
	}
	if state.EnableBackgroundInvestigation {
		state.Goto = consts.BackgroundInvestigator
	} else {
		state.Goto = consts.Planner
	}
}

func router(ctx context.Context, input *schema.Message, opts ...any) (output string, err error) {
	err = compose.ProcessState[*bizmodel.State](ctx, func(_ context.Context, state *bizmodel.State) error {
		defer func() {
			output = state.Goto
		}()
		state.Goto = compose.END
		if input != nil && len(input.ToolCalls) > 0 && isHandoffTool(input.ToolCalls[0].Function.Name) {
			argMap := map[string]string{}
			_ = json.Unmarshal([]byte(input.ToolCalls[0].Function.Arguments), &argMap)
			handoffFromCoordinator(state, argMap["locale"])
			return nil
		}

		// Small local models often answer in plain text instead of calling tools.
		// Fall back to planner for non-small-talk research requests.
		userText := lastUserText(state.Messages)
		if !isLikelySmallTalk(userText) {
			ilog.EventInfo(ctx, "coordinator_fallback_handoff", "user", userText)
			handoffFromCoordinator(state, "")
		}
		return nil
	})
	return output, nil
}

func NewCAgent[I, O any](ctx context.Context) *compose.Graph[I, O] {
	cag := compose.NewGraph[I, O]()

	handoffToPlanner := &schema.ToolInfo{
		Name: "handoff_to_planner",
		Desc: "Handoff to planner agent to do plan.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"task_title": {
				Type:     schema.String,
				Desc:     "The title of the task to be handed off.",
				Required: true,
			},
			"locale": {
				Type:     schema.String,
				Desc:     "The user's detected language locale (e.g., en-US, zh-CN, ru-RU).",
				Required: true,
			},
		}),
	}

	coorModel, _ := infra.ChatModel.WithTools([]*schema.ToolInfo{handoffToPlanner})

	_ = cag.AddLambdaNode("load", compose.InvokableLambdaWithOption(loadMsg))
	_ = cag.AddChatModelNode("agent", coorModel)
	_ = cag.AddLambdaNode("router", compose.InvokableLambdaWithOption(router))

	_ = cag.AddEdge(compose.START, "load")
	_ = cag.AddEdge("load", "agent")
	_ = cag.AddEdge("agent", "router")
	_ = cag.AddEdge("router", compose.END)
	return cag
}
