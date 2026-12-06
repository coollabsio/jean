package model

import "fmt"

// ContentBlockType is the "type" tag of a ContentBlock.
type ContentBlockType string

const (
	BlockText      ContentBlockType = "text"
	BlockToolUse   ContentBlockType = "tool_use"
	BlockThinking  ContentBlockType = "thinking"
	BlockUserInput ContentBlockType = "user_input" // user text injected into a running turn (Codex turn/steer)
)

var contentBlockTypes = []string{"text", "tool_use", "thinking", "user_input"}

// ContentBlock is one piece of an assistant message, in response order.
// Rust: an enum tagged by "type" (#[serde(tag = "type", rename_all = "snake_case")]).
// Only the field of the block's Type is used: Text for text and user_input,
// ToolCallID for tool_use, Thinking for thinking. Build blocks with the
// constructors below.
type ContentBlock struct {
	Type       ContentBlockType
	Text       string
	ToolCallID string
	Thinking   string
}

func TextBlock(text string) ContentBlock  { return ContentBlock{Type: BlockText, Text: text} }
func ToolUseBlock(id string) ContentBlock { return ContentBlock{Type: BlockToolUse, ToolCallID: id} }
func ThinkingBlock(text string) ContentBlock {
	return ContentBlock{Type: BlockThinking, Thinking: text}
}
func UserInputBlock(text string) ContentBlock { return ContentBlock{Type: BlockUserInput, Text: text} }

// The wire shapes, with the tag first as serde writes it.
type (
	textBlockJSON struct {
		Type ContentBlockType `json:"type"`
		Text string           `json:"text"`
	}
	toolUseBlockJSON struct {
		Type       ContentBlockType `json:"type"`
		ToolCallID string           `json:"tool_call_id"`
	}
	thinkingBlockJSON struct {
		Type     ContentBlockType `json:"type"`
		Thinking string           `json:"thinking"`
	}
)

func (b ContentBlock) MarshalJSON() ([]byte, error) {
	switch b.Type {
	case BlockText, BlockUserInput:
		return marshalNoEscape(textBlockJSON{b.Type, b.Text})
	case BlockToolUse:
		return marshalNoEscape(toolUseBlockJSON{b.Type, b.ToolCallID})
	case BlockThinking:
		return marshalNoEscape(thinkingBlockJSON{b.Type, b.Thinking})
	}
	return nil, fmt.Errorf("invalid ContentBlock type %q", string(b.Type))
}

func (b *ContentBlock) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "ContentBlock")
	if err != nil {
		return err
	}
	var tag string
	if err := decodeField(obj, fieldSpec{key: "type", required: true}, &tag); err != nil {
		return err
	}
	*b = ContentBlock{Type: ContentBlockType(tag)}
	switch b.Type {
	case BlockText, BlockUserInput:
		return decodeField(obj, fieldSpec{key: "text", required: true}, &b.Text)
	case BlockToolUse:
		return decodeField(obj, fieldSpec{key: "tool_call_id", required: true}, &b.ToolCallID)
	case BlockThinking:
		return decodeField(obj, fieldSpec{key: "thinking", required: true}, &b.Thinking)
	}
	return unknownVariant(tag, contentBlockTypes)
}
