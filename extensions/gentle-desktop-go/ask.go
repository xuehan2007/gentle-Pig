package gentledesktopgo

import (
	"fmt"
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// Ask tools: ask_user_choice and ask_user_question, the question cards the
// app draws over the composer. They are a Go port of gentle-pi's
// extensions/ask-user-choice.ts and ask-user-question.ts: same tool names,
// same params, same result shapes, but they call the Go SDK's Select/Input
// dialogs (the app's `select` / `input` UI requests) instead of the TS ones.
//
// Kept in their own file so an upstream change to those two extensions has
// one place to follow: the tool schema, the label handling and the result
// text below.

const (
	choiceToolName = "ask_user_choice"
	questionToolName = "ask_user_question"
	customResponseLabel = "Type your answer"
	customResponsePlaceholder = "Type your answer"
)

func registerAskTools(ext *sdk.Extension) {
	ext.Tool(choiceToolName, "Ask one single-select question (2-4 options); free-text row shows unless allowCustomResponse=false.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"question", "options"},
			"properties": map[string]any{
				"question": map[string]any{"type": "string"},
				"options": map[string]any{
					"type":     "array",
					"minItems": 2,
					"maxItems": 4,
					"items": map[string]any{
						"type":                 "object",
						"additionalProperties": false,
						"required":             []string{"label", "description", "value"},
						"properties": map[string]any{
							"label":       map[string]any{"type": "string"},
							"description": map[string]any{"type": "string"},
							"value":       map[string]any{"type": "string"},
						},
					},
				},
				"allowCustomResponse": map[string]any{"type": "boolean"},
			},
		}, askUserChoice)
}

// choiceOption is one option of ask_user_choice.
type choiceOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Value       string `json:"value"`
}

// askUserChoice mirrors gentle-pi's ask-user-choice execute: a ctx.ui.select
// over the labels (plus "Type your answer" unless closed), then ctx.ui.input
// for the free text. The dialog answers a label only, so the free-text entry
// is omitted when an option already uses that label; typed text is never
// mapped to an option value.
func askUserChoice(ctx sdk.Context, params map[string]any) (any, error) {
	activityBlocked("")
	defer activityWorking()
	question, _ := params["question"].(string)
	rawOptions, _ := params["options"].([]any)
	options := make([]choiceOption, 0, len(rawOptions))
	for _, raw := range rawOptions {
		m, _ := raw.(map[string]any)
		label, _ := m["label"].(string)
		desc, _ := m["description"].(string)
		value, _ := m["value"].(string)
		options = append(options, choiceOption{Label: label, Description: desc, Value: value})
	}
	allowCustom := true
	if v, ok := params["allowCustomResponse"].(bool); ok && !v {
		allowCustom = false
	}

	labels := make([]string, 0, len(options))
	for _, o := range options {
		labels = append(labels, o.Label)
	}
	offerCustom := allowCustom && !containsString(labels, customResponseLabel)
	dialogOptions := labels
	if offerCustom {
		dialogOptions = append(append([]string{}, labels...), customResponseLabel)
	}

	details := map[string]any{"question": question, "options": options}
	cancelled := func() (any, error) {
		details["cancelled"] = true
		return sdk.ToolResult{Content: "User cancelled the choice", Details: details}, nil
	}

	choiceOpts := make([]map[string]any, 0, len(options))
	for _, o := range options {
		choiceOpts = append(choiceOpts, map[string]any{"label": o.Label, "description": o.Description})
	}
	setPendingQuestion(ctx, map[string]any{
		"kind": "choice", "tool": "ask_user_choice", "question": question,
		"options": choiceOpts, "multi": false, "custom": offerCustom,
		"questions": []any{map[string]any{"question": question, "header": nil, "options": choiceOpts, "multi": false, "custom": offerCustom}},
		"promptKind": "select",
	})
	defer clearPendingQuestion(ctx)
	picked, ok, err := ctx.Select(question, dialogOptions)
	if err != nil {
		return nil, err
	}
	if !ok {
		return cancelled()
	}
	pickedText, _ := picked.(string)
	if offerCustom && pickedText == customResponseLabel {
		answer, ok, err := ctx.Input(question, customResponsePlaceholder)
		if err != nil {
			return nil, err
		}
		if !ok {
			return cancelled()
		}
		text, _ := answer.(string)
		if strings.TrimSpace(text) == "" {
			return cancelled()
		}
		details["customResponse"] = text
		return sdk.ToolResult{Content: "User responded: " + text, Details: details}, nil
	}

	for i, o := range options {
		if o.Label != pickedText {
			continue
		}
		details["selection"] = map[string]any{
			"value": o.Value, "label": o.Label, "index": i + 1,
		}
		return sdk.ToolResult{
			Content: fmt.Sprintf("User selected: %d. %s (value: %s)", i+1, o.Label, o.Value),
			Details: details,
		}, nil
	}
	// A label the dialog returned that names no option: treat as cancelled.
	return cancelled()
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// ── ask_user_question (questionnaire) ────────────────────────────────────────

const (
	questionCustomLabel = "Type something."
	maxQuestions        = 4
	maxQuestionHeader   = 16
)

func registerQuestionTool(ext *sdk.Extension) {
	optionSchema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"label", "description"},
		"properties": map[string]any{
			"label":       map[string]any{"type": "string", "maxLength": 60},
			"description": map[string]any{"type": "string"},
			"preview":     map[string]any{"type": "string"},
		},
	}
	questionSchema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"question", "header", "options"},
		"properties": map[string]any{
			"question":    map[string]any{"type": "string"},
			"header":      map[string]any{"type": "string", "maxLength": maxQuestionHeader},
			"options":     map[string]any{"type": "array", "minItems": 2, "maxItems": 4, "items": optionSchema},
			"multiSelect": map[string]any{"type": "boolean", "default": false},
		},
	}
	ext.Tool(questionToolName, "Ask one to four questions as one questionnaire.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"questions"},
			"properties": map[string]any{
				"questions": map[string]any{"type": "array", "minItems": 1, "maxItems": maxQuestions, "items": questionSchema},
			},
		}, askUserQuestion)
}

type qOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Preview     string `json:"preview,omitempty"`
}

type qQuestion struct {
	Question    string    `json:"question"`
	Header      string    `json:"header"`
	Options     []qOption `json:"options"`
	MultiSelect bool      `json:"multiSelect"`
}

type qAnswer struct {
	QuestionIndex int      `json:"questionIndex"`
	Question      string   `json:"question"`
	Kind          string   `json:"kind"` // option | multi | custom
	Answer        *string  `json:"answer"`
	Selected      []string `json:"selected,omitempty"`
	Preview       string   `json:"preview,omitempty"`
}

// askUserQuestion is the Go port of gentle-pi's ask-user-question: one
// ctx.Select per question (looped for multiSelect), the free-text row always
// offered, and a cancel on any question cancels the whole questionnaire.
func askUserQuestion(ctx sdk.Context, params map[string]any) (any, error) {
	activityBlocked("")
	defer activityWorking()
	rawQuestions, _ := params["questions"].([]any)
	questions := make([]qQuestion, 0, len(rawQuestions))
	for _, raw := range rawQuestions {
		m, _ := raw.(map[string]any)
		q := qQuestion{}
		q.Question, _ = m["question"].(string)
		q.Header, _ = m["header"].(string)
		if v, ok := m["multiSelect"].(bool); ok {
			q.MultiSelect = v
		}
		if opts, ok := m["options"].([]any); ok {
			for _, o := range opts {
				om, _ := o.(map[string]any)
				opt := qOption{}
				opt.Label, _ = om["label"].(string)
				opt.Description, _ = om["description"].(string)
				opt.Preview, _ = om["preview"].(string)
				q.Options = append(q.Options, opt)
			}
		}
		questions = append(questions, q)
	}

	qOptsFor := func(q qQuestion) []map[string]any {
		out := make([]map[string]any, 0, len(q.Options))
		for _, o := range q.Options {
			out = append(out, map[string]any{"label": o.Label, "description": o.Description})
		}
		return out
	}
	qList := make([]map[string]any, 0, len(questions))
	for _, q := range questions {
		qList = append(qList, map[string]any{"question": q.Question, "header": q.Header, "options": qOptsFor(q), "multi": q.MultiSelect, "custom": true})
	}
	first := questions[0]
	setPendingQuestion(ctx, map[string]any{
		"kind": "questionnaire", "tool": "ask_user_question", "question": first.Question, "header": first.Header,
		"options": qOptsFor(first), "multi": first.MultiSelect, "custom": true, "questions": qList, "promptKind": "custom",
	})
	defer clearPendingQuestion(ctx)
	answers := make([]qAnswer, 0, len(questions))
	for i, q := range questions {
		title := q.Header + ": " + q.Question
		if q.MultiSelect {
			answer, ok, err := askMultiSelect(ctx, q)
			if err != nil {
				return nil, err
			}
			if !ok {
				return cancelledQuestionnaire(), nil
			}
			answer.QuestionIndex = i
			answers = append(answers, answer)
			continue
		}
		answer, ok, err := askSingleSelect(ctx, q)
		if err != nil {
			return nil, err
		}
		if !ok {
			return cancelledQuestionnaire(), nil
		}
		answer.QuestionIndex = i
		answers = append(answers, answer)
		_ = title
	}
	var body strings.Builder
	for _, a := range answers {
		body.WriteString(a.Question + "\n")
		switch a.Kind {
		case "multi":
			body.WriteString("selected: " + strings.Join(a.Selected, ", ") + "\n")
		case "custom":
			text := ""
			if a.Answer != nil {
				text = *a.Answer
			}
			body.WriteString("(custom) " + text)
			if len(a.Selected) > 0 {
				body.WriteString(" — selected: " + strings.Join(a.Selected, ", "))
			}
			body.WriteString("\n")
		default:
			if a.Answer != nil {
				body.WriteString(*a.Answer + "\n")
			}
		}
	}
	return sdk.ToolResult{Content: strings.TrimSpace(body.String()), Details: map[string]any{"answers": answers}}, nil
}

func cancelledQuestionnaire() sdk.ToolResult {
	return sdk.ToolResult{Content: "User cancelled the questionnaire", Details: map[string]any{"cancelled": true}}
}

func askSingleSelect(ctx sdk.Context, q qQuestion) (qAnswer, bool, error) {
	labels := make([]string, 0, len(q.Options)+1)
	for _, o := range q.Options {
		labels = append(labels, o.Label)
	}
	labels = append(labels, questionCustomLabel)
	picked, ok, err := ctx.Select(q.Header+": "+q.Question, labels)
	if err != nil {
		return qAnswer{}, false, err
	}
	if !ok {
		return qAnswer{}, false, nil
	}
	text, _ := picked.(string)
	if text == questionCustomLabel {
		answer, ok, err := askCustomAnswer(ctx, q, nil)
		return answer, ok, err
	}
	for _, o := range q.Options {
		if o.Label == text {
			v := o.Label
			return qAnswer{Question: q.Question, Kind: "option", Answer: &v, Preview: o.Preview}, true, nil
		}
	}
	return qAnswer{}, false, nil
}

func askCustomAnswer(ctx sdk.Context, q qQuestion, selected []string) (qAnswer, bool, error) {
	answer, ok, err := ctx.Input(q.Header+": "+q.Question, questionCustomLabel)
	if err != nil || !ok {
		return qAnswer{}, false, err
	}
	text, _ := answer.(string)
	if strings.TrimSpace(text) == "" {
		return qAnswer{}, false, nil
	}
	return qAnswer{Question: q.Question, Kind: "custom", Answer: &text, Selected: selected}, true, nil
}

func askMultiSelect(ctx sdk.Context, q qQuestion) (qAnswer, bool, error) {
	toggled := make([]bool, len(q.Options))
	cap := len(q.Options) + 2
	for round := 0; round < cap; round++ {
		roundOptions := make([]string, 0, len(q.Options)+2)
		for i, o := range q.Options {
			label := o.Label
			if toggled[i] {
				label = "[x] " + label
			}
			roundOptions = append(roundOptions, label)
		}
		roundOptions = append(roundOptions, "Done", questionCustomLabel)
		picked, ok, err := ctx.Select(q.Header+": "+q.Question, roundOptions)
		if err != nil {
			return qAnswer{}, false, err
		}
		if !ok {
			return qAnswer{}, false, nil
		}
		text, _ := picked.(string)
		idx := -1
		for i, label := range roundOptions {
			if label == text {
				idx = i
				break
			}
		}
		if idx == len(q.Options) {
			return finishMulti(q, toggled), true, nil
		}
		if idx == len(q.Options)+1 {
			var selected []string
			for i, o := range q.Options {
				if toggled[i] {
					selected = append(selected, o.Label)
				}
			}
			answer, ok, err := askCustomAnswer(ctx, q, selected)
			return answer, ok, err
		}
		if idx < 0 {
			return qAnswer{}, false, nil
		}
		toggled[idx] = !toggled[idx]
		all := true
		for _, t := range toggled {
			if !t {
				all = false
				break
			}
		}
		if all {
			return finishMulti(q, toggled), true, nil
		}
	}
	return qAnswer{}, false, nil
}

func finishMulti(q qQuestion, toggled []bool) qAnswer {
	var selected []string
	for i, o := range q.Options {
		if toggled[i] {
			selected = append(selected, o.Label)
		}
	}
	return qAnswer{Question: q.Question, Kind: "multi", Selected: selected}
}
