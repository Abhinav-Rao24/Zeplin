package brain

import (
	"strings"
	"testing"

	openai "github.com/sashabaranov/go-openai"
)

// The Groq key he uses caps qwen3-8b at 1000 tokens per minute, counted over
// input plus output. A turn that exceeds it gets a 429 and falls back to the
// canned line, so the budget is a correctness property, not a nicety.
func TestTurnStaysInsideTheTokenCap(t *testing.T) {
	system := openai.ChatCompletionMessage{
		Role: openai.ChatMessageRoleSystem,
		Content: `You are Zeplin, a guitar tutor speaking aloud in real time. Answer in 1-2 short sentences (under 30 words). Plain speech only: no markdown, lists, or code.
- Casual talk or a mic check: answer warmly and directly, no practice lecture.
- Music theory or anatomy: one clear, intuitive explanation.
- "What chord did I play": use the most recent strum fact if one is given; otherwise say you did not hear a strum and ask for one. Never guess or name the lesson target.
- Muted or buzzing strings: give one physical tip (arch the knuckles, fret behind the wire, mute unneeded bass strings).`,
	}

	// A long practice session: twenty prior exchanges, each a full sentence.
	var history []openai.ChatCompletionMessage
	for i := 0; i < 20; i++ {
		history = append(history,
			openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: strings.Repeat("my fingers keep muting the b string when i change chords quickly ", 3)},
			openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: strings.Repeat("try arching your knuckles and pressing just behind the fret wire ", 3)},
		)
	}
	trimmed := trimHistory(history, historyKeepMessages, historyMessageCharCap)

	msgs := []openai.ChatCompletionMessage{system}
	msgs = append(msgs, trimmed...)
	msgs = append(msgs, openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: "do you hear me"})

	in := estimateTokens(msgs)
	total := in + replyTokenCap
	t.Logf("measured prompt: %d input tokens over %d messages, plus %d reply cap = %d total", in, len(msgs), replyTokenCap, total)

	if in > 500 {
		t.Fatalf("input budget is %d tokens, too close to the 1000 TPM cap", in)
	}
	if total > 800 {
		t.Fatalf("turn budget is %d tokens, too close to the 1000 TPM cap", total)
	}
	if len(trimmed) != historyKeepMessages {
		t.Fatalf("history kept %d messages, want %d", len(trimmed), historyKeepMessages)
	}
	for _, m := range trimmed {
		if len(m.Content) > historyMessageCharCap {
			t.Fatalf("history message of %d chars exceeds the cap", len(m.Content))
		}
	}
}
