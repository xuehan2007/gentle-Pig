// btw: a side conversation that runs beside the main one.
//
// A Go port of pi-btw's core loop: `/btw <question>` asks the model a side
// question in a child session of its own (the main session's context is not
// touched and the main turn keeps running), and the answer shows as a
// `btw-note` message the app draws like an answer.
package pigbtwgo

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// Extension is the factory PiG loads.
func Extension() *sdk.Extension {
	ext := sdk.New("pig-btw-go")
	b := &side{}

	ext.Command("btw", "Ask a side question without interrupting the main task: /btw <question>", func(ctx sdk.Context, args string) error {
		return b.ask(ctx, args)
	})
	ext.Command("btw:new", "Start a fresh side conversation: /btw:new <question>", func(ctx sdk.Context, args string) error {
		b.reset()
		return b.ask(ctx, args)
	})
	ext.Command("btw:clear", "Clear the side conversation", func(ctx sdk.Context, args string) error {
		b.reset()
		ctx.Notify("btw: cleared", "info")
		return nil
	})
	ext.Command("btw:inject", "Put the last side answer into the main conversation", func(ctx sdk.Context, args string) error {
		answer := b.last()
		if answer == "" {
			ctx.Notify("btw: nothing to inject yet", "warn")
			return nil
		}
		noTurn := false
		if err := ctx.SendMessage("btw-note", answer, true, sdk.SendMessageOptions{TriggerTurn: &noTurn}); err != nil {
			return err
		}
		ctx.Notify("btw: answer added to the conversation", "info")
		return nil
	})
	ext.Command("btw:copy", "Show the last side answer", func(ctx sdk.Context, args string) error {
		answer := b.last()
		if answer == "" {
			ctx.Notify("btw: nothing yet", "warn")
			return nil
		}
		ctx.SetStatus("btw", answer)
		return nil
	})
	return ext
}

// side keeps the child session and its thread between commands.
type side struct {
	mu     sync.Mutex
	child  *sdk.AgentSession
	thread []string
	answer string
}

func (s *side) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.child != nil {
		s.child.Dispose()
		s.child = nil
	}
	s.thread = nil
	s.answer = ""
}

func (s *side) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answer
}

func (s *side) ask(ctx sdk.Context, args string) error {
	question := strings.TrimSpace(args)
	if question == "" {
		ctx.Notify("btw: ask something, e.g. /btw what does this function do?", "warn")
		return nil
	}
	s.mu.Lock()
	child := s.child
	history := append([]string(nil), s.thread...)
	s.mu.Unlock()

	if child == nil {
		// A side conversation of its own: the main transcript is untouched.
		created, err := ctx.CreateAgentSession(sdk.CreateAgentSessionOptions{
			Cwd: ctx.Cwd(),
			// Reads only: a side question never edits or runs commands.
			Tools: []string{"read", "grep", "find", "ls"},
		})
		if err != nil {
			return fmt.Errorf("btw: could not start a side conversation: %w", err)
		}
		s.mu.Lock()
		s.child = created
		child = created
		s.mu.Unlock()
	}

	var prompt strings.Builder
	for _, turn := range history {
		prompt.WriteString(turn)
		prompt.WriteString("\n")
	}
	prompt.WriteString("User: ")
	prompt.WriteString(question)

	timeout, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	ctx.SetStatus("btw", "thinking…")
	defer ctx.ClearStatus("btw")
	if err := child.Prompt(timeout, prompt.String()); err != nil {
		return fmt.Errorf("btw: %w", err)
	}
	answer, failure := latestAnswer(child)
	if failure != "" {
		ctx.Notify("btw: "+failure, "warn")
		return nil
	}
	if answer == "" {
		ctx.Notify("btw: the side conversation answered nothing", "warn")
		return nil
	}
	s.mu.Lock()
	s.thread = append(s.thread, "User: "+question, "Assistant: "+answer)
	s.answer = answer
	s.mu.Unlock()
	// The side answer shows as its own note, never as a turn of the main run.
	noTurn := false
	if err := ctx.SendMessage("btw-note", answer, true, sdk.SendMessageOptions{TriggerTurn: &noTurn}); err != nil {
		return err
	}
	return nil
}

// latestAnswer is the text of the newest assistant message, or why it failed:
// a provider error (rate limit, a bad key) leaves no text.
func latestAnswer(child *sdk.AgentSession) (string, string) {
	if state, err := child.State(); err == nil && state.LastAssistantText != nil {
		if text := strings.TrimSpace(*state.LastAssistantText); text != "" {
			return text, ""
		}
	}
	messages, err := child.Messages()
	if err != nil {
		return "", ""
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i]["role"] != "assistant" {
			continue
		}
		if text := assistantText(messages[i]); text != "" {
			return text, ""
		}
		if reason, ok := messages[i]["errorMessage"].(string); ok && strings.TrimSpace(reason) != "" {
			return "", strings.TrimSpace(reason)
		}
	}
	return "", ""
}

// assistantText is the text blocks of an assistant message joined.
func assistantText(message map[string]any) string {
	content, ok := message["content"].([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, raw := range content {
		block, ok := raw.(map[string]any)
		if !ok || block["type"] != "text" {
			continue
		}
		if text, ok := block["text"].(string); ok && strings.TrimSpace(text) != "" {
			parts = append(parts, strings.TrimSpace(text))
		}
	}
	return strings.Join(parts, "\n")
}
