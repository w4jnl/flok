package feed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// This file is all flok knows about Claude Code's transcript lines. The format is not
// documented: what is newer than a plain user or assistant line (origin, queued_command,
// turn_duration) only adds to what is read, and a line without it reads as it always did.

// entry is the part of a transcript line the feed reads.
type entry struct {
	Type        string    `json:"type"`
	Subtype     string    `json:"subtype"`
	UUID        string    `json:"uuid"`
	Timestamp   time.Time `json:"timestamp"`
	IsSidechain bool      `json:"isSidechain"`
	IsMeta      bool      `json:"isMeta"`
	// The summary Claude Code writes itself after a compaction, as a user turn of thousands of
	// characters (isCompactSummary; the boundary before it is the note the feed shows), and
	// what it shows in the transcript alone.
	IsCompactSummary bool   `json:"isCompactSummary"`
	TranscriptOnly   bool   `json:"isVisibleInTranscriptOnly"`
	Origin           origin `json:"origin"`
	Message          *struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
	// A prompt sent while the agent works is no user line: the turn takes it in as an attachment.
	Attachment *struct {
		Type   string          `json:"type"`
		Prompt json.RawMessage `json:"prompt"`
		Origin origin          `json:"origin"`
	} `json:"attachment"`
}

// origin says who a user turn is from: "human", "peer" (another session, or with SenderTaskID
// one of this agent's own subagents reporting back), "task-notification", …; "" in older lines.
type origin struct {
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Body         string `json:"body"`
	SenderTaskID string `json:"senderTaskId"`
}

type block struct {
	Type  string         `json:"type"`
	Text  string         `json:"text"`
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
}

// Mark is what a line means for the log of turns besides the item it may carry.
type Mark int

const (
	MarkNone        Mark = iota
	MarkMidTurn          // the prompt went into the turn that was running
	MarkWake             // background work finished and woke the agent: the same turn goes on
	MarkEnd              // the agent stopped
	MarkInterrupted      // the user stopped it
)

// Parse reads one transcript line for the feed: the user's prompts, those other agents sent,
// the assistant's text, its tool calls and the pictures it sent. Everything else is skipped: thinking, tool results,
// a subagent's side chain and reports, the session's bookkeeping, the summary it writes into a
// user turn after a compaction (the `Context compacted` note stands for it), and the text
// Claude Code itself puts into a user turn (reminders, task notifications, command output).
func Parse(line []byte) (Item, bool) {
	it, _, ok := parseClaude(line)
	return it, ok
}

// parseClaude is Parse with the line's mark; a line may have a mark and no item (ok false).
func parseClaude(line []byte) (Item, Mark, bool) {
	var e entry
	if json.Unmarshal(bytes.TrimSpace(line), &e) != nil || e.IsSidechain {
		return Item{}, MarkNone, false
	}
	switch e.Type {
	case "system":
		switch e.Subtype {
		case "compact_boundary":
			return Item{ID: id(e), Kind: KindNote, At: e.Timestamp, Text: "Context compacted"}, MarkNone, true
		case "turn_duration":
			return Item{At: e.Timestamp}, MarkEnd, false
		}
		return Item{}, MarkNone, false
	case "attachment":
		if a := e.Attachment; a != nil && a.Type == "queued_command" && (a.Origin.Kind == "human" || a.Origin.Kind == "peer") {
			it, mark, ok := prompt(e, a.Origin, a.Prompt)
			if ok {
				mark = MarkMidTurn
			}
			return it, mark, ok
		}
		return Item{}, MarkNone, false
	case "user":
		if e.Message == nil || e.IsCompactSummary || e.TranscriptOnly {
			return Item{}, MarkNone, false
		}
		if caption, images := sentImages(e.ToolUseResult, e.Timestamp); len(images) > 0 {
			if caption == "" {
				caption = "Sent " + plural(len(images), "image")
			}
			return Item{ID: id(e), Kind: KindImages, At: e.Timestamp, Text: cut(caption, MaxText), Images: images}, MarkNone, true
		}
		return prompt(e, e.Origin, e.Message.Content)
	case "assistant":
	default:
		return Item{}, MarkNone, false
	}
	if e.Message == nil || e.IsMeta || e.TranscriptOnly {
		return Item{}, MarkNone, false
	}
	blocks, _ := contentBlocks(e.Message.Content)
	for _, b := range blocks { // one block per line in practice; the first that reads is it
		switch b.Type {
		case "text":
			if t := strings.TrimSpace(b.Text); t != "" {
				return Item{ID: id(e), Kind: KindText, At: e.Timestamp, Text: cut(t, MaxText)}, MarkNone, true
			}
		case "tool_use":
			return Item{ID: id(e), Kind: KindTool, At: e.Timestamp, Text: Line(b.Name, b.Input), Tool: b.Name}, MarkNone, true
		}
	}
	return Item{}, MarkNone, false
}

func contentBlocks(raw json.RawMessage) ([]block, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []block{{Type: "text", Text: s}}, true
	}
	var blocks []block
	return blocks, json.Unmarshal(raw, &blocks) == nil
}

const interrupted = "[Request interrupted by user"

var (
	// what Claude Code wraps around pasted text and adds for a pasted image
	pasteMarks = regexp.MustCompile(`</?pasted_content[^>]*>\n?|\[Image: source: [^\]\n]*\]`)
	command    = regexp.MustCompile(`(?s)<command-name>(.*?)</command-name>`)
	commandArg = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
)

// prompt reads a user turn, sent in its own line or taken in while the agent worked.
func prompt(e entry, o origin, content json.RawMessage) (Item, Mark, bool) {
	none := func(m Mark) (Item, Mark, bool) { return Item{At: e.Timestamp}, m, false }
	item := func(text string) Item {
		return Item{ID: id(e), Kind: KindPrompt, At: e.Timestamp, Text: cut(text, MaxText)}
	}
	switch o.Kind {
	case "peer":
		body := strings.TrimSpace(o.Body)
		if o.SenderTaskID != "" || body == "" {
			return none(MarkWake)
		}
		it := item(body)
		if it.From = cut(strings.Join(strings.Fields(o.Name), " "), 40); it.From == "" {
			it.From = "another agent"
		}
		return it, MarkNone, true
	case "human", "":
	default: // a task notification, a schedule, whatever comes next: not somebody's words
		return none(MarkWake)
	}
	if e.IsMeta {
		return none(MarkNone)
	}
	blocks, ok := contentBlocks(content)
	if !ok {
		return none(MarkNone)
	}
	var texts []string
	images := 0
	for _, b := range blocks {
		switch b.Type {
		case "text":
			t := strings.TrimSpace(b.Text)
			if strings.HasPrefix(t, interrupted) {
				return Item{ID: id(e), Kind: KindNote, At: e.Timestamp, Text: "Interrupted"}, MarkInterrupted, true
			}
			if o.Kind == "human" {
				t = typed(t)
			} else if strings.HasPrefix(t, "<") { // without an origin a tag is all there is to go by
				t = ""
			}
			if t != "" {
				texts = append(texts, t)
			}
		case "image":
			images++
		}
	}
	text := strings.Join(texts, "\n\n")
	if images > 0 {
		if text != "" {
			text += "\n\n"
		}
		text += fmt.Sprintf("[%s]", plural(images, "image"))
	}
	if text == "" {
		return none(MarkNone)
	}
	return item(text), MarkNone, true
}

// typed is what the user typed, without the marks Claude Code puts around a paste; a slash
// command as it was entered.
func typed(t string) string {
	if m := command.FindStringSubmatch(t); m != nil {
		name := strings.TrimSpace(m[1])
		if a := commandArg.FindStringSubmatch(t); a != nil {
			name += " " + strings.TrimSpace(a[1])
		}
		return strings.TrimSpace(name)
	}
	return strings.TrimSpace(pasteMarks.ReplaceAllString(t, ""))
}

func id(e entry) string {
	if e.UUID != "" {
		return e.UUID
	}
	return e.Timestamp.Format(time.RFC3339Nano)
}

// Line is a tool call in a few words, the way a reader would say it: "Ran go test ./..."
// (Bash's own description when it has one), "Read notes.go", "Edited model.go", "Searched for
// func Parse", "Asked: Which branch?", "Started an agent: review the diff". Nothing of the
// input beyond that one phrase.
func Line(tool string, input map[string]any) string {
	s := func(k string) string {
		v, _ := input[k].(string)
		return strings.TrimSpace(v)
	}
	first := func(v string) string {
		if i := strings.IndexByte(v, '\n'); i >= 0 {
			v = v[:i]
		}
		return v
	}
	var line string
	switch tool {
	case "Bash":
		if d := s("description"); d != "" {
			line = "Ran " + d
		} else {
			line = "Ran " + first(s("command"))
		}
	case "Read":
		line = "Read " + filepath.Base(s("file_path"))
	case "Edit", "MultiEdit", "NotebookEdit":
		line = "Edited " + filepath.Base(s("file_path"))
	case "Write":
		line = "Wrote " + filepath.Base(s("file_path"))
	case "Grep":
		line = "Searched for " + first(s("pattern"))
	case "Glob":
		line = "Looked for " + first(s("pattern"))
	case "Agent", "Task":
		line = "Started an agent: " + s("description")
	case "WebFetch":
		host := s("url")
		if u, err := url.Parse(host); err == nil && u.Host != "" {
			host = u.Host
		}
		line = "Fetched " + host
	case "WebSearch":
		line = "Searched the web for " + s("query")
	case "Skill":
		line = "Used the skill " + s("skill")
	case "TodoWrite":
		line = "Updated the todo list"
	case "AskUserQuestion":
		line = "Asked a question"
		if qs, ok := input["questions"].([]any); ok && len(qs) > 0 {
			if q, ok := qs[0].(map[string]any); ok {
				if t, _ := q["question"].(string); strings.TrimSpace(t) != "" {
					line = "Asked: " + first(strings.TrimSpace(t))
				}
			}
		}
	case "SendUserFile":
		line = "Sent a file"
		if files, ok := input["files"].([]any); ok && len(files) > 0 {
			name, _ := files[0].(string)
			if line = "Sent " + filepath.Base(name); len(files) > 1 {
				line = "Sent " + plural(len(files), "file")
			}
		}
	case "EnterPlanMode":
		line = "Started planning"
	case "ExitPlanMode":
		line = "Presented the plan"
	default:
		name := tool
		if strings.HasPrefix(tool, "mcp__") {
			if parts := strings.SplitN(tool, "__", 3); len(parts) == 3 {
				name = parts[1] + ": " + parts[2]
			}
		}
		line = "Used " + name
	}
	return cut(strings.TrimRight(line, " :"), MaxLine)
}
