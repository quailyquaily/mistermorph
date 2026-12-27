package agent

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/llm"
)

const (
	transcriptBlockReasonInvalidTool     = "invalid_tool_exchange"
	transcriptBlockReasonPendingTool     = "pending_tool_exchange"
	transcriptBlockReasonProtected       = "protected_message"
	transcriptBlockReasonUnpreparedImage = "unprepared_image"
)

type transcriptBlockOptions struct {
	MetaMessageIndex            *int
	ContextMessageCount         int
	FixedMessageCount           int
	PendingToolCallIDs          map[string]struct{}
	ProtectedMessageIndexes     map[int]struct{}
	PreparedImageMessageIndexes map[int]struct{}
}

type transcriptBlock struct {
	Start           int
	End             int
	EstimatedTokens int
	Meta            bool
	Compactable     bool
	Reason          string
}

type transcriptSelection struct {
	Start           int
	End             int
	BlockCount      int
	EstimatedTokens int
	// Kept are the indexes, in order, of the runtime metadata and context messages inside the
	// selection. They are not summarized: they stay, right after the summary.
	Kept          []int
	ReachedTarget bool
}

func buildTranscriptBlocks(messages []llm.Message, opts transcriptBlockOptions) []transcriptBlock {
	start := opts.FixedMessageCount
	if start < 0 {
		start = 0
	}
	if start >= len(messages) {
		return nil
	}

	blocks := make([]transcriptBlock, 0, len(messages)-start)
	for i := start; i < len(messages); {
		message := messages[i]
		role := normalizedMessageRole(message.Role)
		if role == "assistant" && len(message.ToolCalls) > 0 {
			block, next := buildToolExchangeBlock(messages, i, opts)
			blocks = append(blocks, block)
			i = next
			continue
		}

		block := transcriptBlock{
			Start:           i,
			End:             i + 1,
			EstimatedTokens: estimateMessageTokens(message),
			Compactable:     true,
		}
		if opts.MetaMessageIndex != nil && i >= *opts.MetaMessageIndex && i <= *opts.MetaMessageIndex+opts.ContextMessageCount {
			block.Meta = true
			block.EstimatedTokens = 0
		}
		switch {
		case role == "tool":
			block.Compactable = false
			block.Reason = transcriptBlockReasonInvalidTool
		case messageIndexProtected(i, opts.ProtectedMessageIndexes):
			block.Compactable = false
			block.Reason = transcriptBlockReasonProtected
		case messageHasImagePart(message) && !messageIndexProtected(i, opts.PreparedImageMessageIndexes):
			block.Compactable = false
			block.Reason = transcriptBlockReasonUnpreparedImage
		}
		blocks = append(blocks, block)
		i++
	}
	return blocks
}

func buildToolExchangeBlock(messages []llm.Message, start int, opts transcriptBlockOptions) (transcriptBlock, int) {
	assistant := messages[start]
	callIDs := make(map[string]struct{}, len(assistant.ToolCalls))
	valid := true
	pending := false
	for _, call := range assistant.ToolCalls {
		id := strings.TrimSpace(call.ID)
		if id == "" {
			valid = false
			continue
		}
		if _, exists := callIDs[id]; exists {
			valid = false
			continue
		}
		callIDs[id] = struct{}{}
		if _, exists := opts.PendingToolCallIDs[id]; exists {
			pending = true
		}
	}

	resultIDs := make(map[string]struct{}, len(callIDs))
	end := start + 1
	for end < len(messages) && normalizedMessageRole(messages[end].Role) == "tool" {
		id := strings.TrimSpace(messages[end].ToolCallID)
		if _, exists := callIDs[id]; !exists || id == "" {
			valid = false
		} else if _, duplicate := resultIDs[id]; duplicate {
			valid = false
		} else {
			resultIDs[id] = struct{}{}
		}
		end++
	}
	if len(resultIDs) != len(callIDs) {
		valid = false
	}

	block := transcriptBlock{
		Start:           start,
		End:             end,
		EstimatedTokens: estimateMessagesTokens(messages[start:end]),
		Compactable:     valid,
	}
	if !valid {
		block.Reason = transcriptBlockReasonInvalidTool
	}
	if pending {
		block.Compactable = false
		block.Reason = transcriptBlockReasonPendingTool
	}
	for i := start; i < end; i++ {
		if messageIndexProtected(i, opts.ProtectedMessageIndexes) {
			block.Compactable = false
			block.Reason = transcriptBlockReasonProtected
			break
		}
		if messageHasImagePart(messages[i]) && !messageIndexProtected(i, opts.PreparedImageMessageIndexes) {
			block.Compactable = false
			block.Reason = transcriptBlockReasonUnpreparedImage
			break
		}
	}
	return block, end
}

func selectTranscriptPrefix(blocks []transcriptBlock, targetTokens int) (transcriptSelection, bool) {
	if len(blocks) < 2 || targetTokens <= 0 {
		return transcriptSelection{}, false
	}

	selection := transcriptSelection{Start: blocks[0].Start}
	previousEnd := blocks[0].Start
	for i := 0; i < len(blocks)-1; i++ {
		block := blocks[i]
		if !block.Compactable || block.Start != previousEnd || block.End <= block.Start {
			break
		}
		selection.End = block.End
		if block.Meta {
			selection.Kept = append(selection.Kept, block.Start)
		} else {
			selection.BlockCount++
		}
		selection.EstimatedTokens += block.EstimatedTokens
		previousEnd = block.End
		if selection.EstimatedTokens >= targetTokens {
			selection.ReachedTarget = true
			break
		}
	}
	if selection.BlockCount == 0 {
		return transcriptSelection{}, false
	}
	return selection, true
}

const (
	messageFramingTokens            = 10
	toolCallFramingTokens           = 8
	unmeasuredImagePlaceholderToken = 1600
)

func estimateMessagesTokens(messages []llm.Message) int {
	total := 0
	for _, message := range messages {
		total += estimateMessageTokens(message)
	}
	return total
}

func estimateMessageTokens(message llm.Message) int {
	tokens := messageFramingTokens
	if len(message.Parts) > 0 {
		hasTextPart := false
		for _, part := range message.Parts {
			if isImagePart(part) {
				tokens += unmeasuredImagePlaceholderToken
				continue
			}
			if part.Text != "" {
				hasTextPart = true
			}
			tokens += estimateTextTokens(part.Text)
		}
		if !hasTextPart && message.Content != "" {
			tokens += estimateTextTokens(message.Content)
		}
	} else if message.Content != "" {
		tokens += estimateTextTokens(message.Content)
	}
	if message.ReasoningContent != "" {
		tokens += estimateTextTokens(message.ReasoningContent)
	}
	for _, tc := range message.ToolCalls {
		tokens += toolCallFramingTokens
		tokens += estimateTextTokens(tc.Name) + estimateTextTokens(tc.ID)
		if strings.TrimSpace(tc.RawArguments) != "" {
			tokens += estimateTextTokens(tc.RawArguments)
		} else if len(tc.Arguments) > 0 {
			if raw, err := json.Marshal(tc.Arguments); err == nil {
				tokens += estimateTextTokens(string(raw))
			}
		}
	}
	if normalizedMessageRole(message.Role) == "tool" || strings.TrimSpace(message.ToolCallID) != "" {
		tokens += toolCallFramingTokens
		tokens += estimateTextTokens(message.ToolCallID)
	}
	if tokens < 1 {
		return 1
	}
	return tokens
}

func estimateToolSchemaTokens(tool llm.Tool) int {
	return toolCallFramingTokens +
		estimateTextTokens(tool.Name) +
		estimateTextTokens(tool.Description) +
		estimateTextTokens(tool.ParametersJSON)
}

func estimateTextTokens(text string) int {
	if text == "" {
		return 0
	}
	asciiBytes := 0
	cjkRunes := 0
	otherBytes := 0
	for _, r := range text {
		switch {
		case r < 0x80:
			asciiBytes++
		case isCJKRune(r):
			cjkRunes++
		default:
			otherBytes += utf8.RuneLen(r)
		}
	}
	return (asciiBytes+3)/4 + (cjkRunes+1)/2 + (otherBytes+2)/3
}

func isCJKRune(r rune) bool {
	if (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x3000 && r <= 0x30FF) ||
		(r >= 0xAC00 && r <= 0xD7AF) ||
		(r >= 0xFF00 && r <= 0xFFEF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0x20000 && r <= 0x2FA1F) {
		return true
	}
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func normalizedMessageRole(role string) string {
	return strings.ToLower(strings.TrimSpace(role))
}

func messageHasImagePart(message llm.Message) bool {
	for _, part := range message.Parts {
		switch strings.ToLower(strings.TrimSpace(part.Type)) {
		case llm.PartTypeImageBase64, llm.PartTypeImageURL:
			return true
		}
	}
	return false
}

func messageIndexProtected(index int, indexes map[int]struct{}) bool {
	if len(indexes) == 0 {
		return false
	}
	_, ok := indexes[index]
	return ok
}
