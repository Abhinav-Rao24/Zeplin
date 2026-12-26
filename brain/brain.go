package brain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Abhinav-Rao24/Zeplin/memory"
	"github.com/sashabaranov/go-openai"
)

const groqDefaultTimeout = 8 * time.Second

// llmBaseURL returns the OpenAI-compatible base URL to use. Groq stays the
// default so existing deployments keep working; LLM_BASE_URL points the same
// code at any compatible endpoint without a rebuild.
func llmBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("LLM_BASE_URL")); v != "" {
		return v
	}
	return "https://api.groq.com/openai/v1"
}

// llmModel returns the chat model name, preferring LLM_MODEL over GROQ_MODEL.
func llmModel() string {
	for _, key := range []string{"LLM_MODEL", "GROQ_MODEL"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return "qwen/qwen3.8-27b"
}

type turnState struct {
	cancel context.CancelFunc
}

// Brain coordinates the conversational LLM brain.
type Brain struct {
	client     *openai.Client
	store      memory.MemoryStore
	OnToken    func(ctx context.Context, sessionID string, token string)
	OnFlush    func(ctx context.Context, sessionID string)
	OnComplete func(ctx context.Context, sessionID string, fullText string)

	mu          sync.Mutex
	activeTurns map[string]*turnState
}

// NewBrain initializes a new Brain instance using Groq API via go-openai.
func NewBrain(ctx context.Context, apiKey string, store memory.MemoryStore) (*Brain, error) {
	if apiKey == "" {
		return nil, errors.New("groq API key is required")
	}
	if store == nil {
		return nil, errors.New("memory store is required")
	}

	config := openai.DefaultConfig(apiKey)
	config.BaseURL = llmBaseURL()
	// One pooled, HTTP/2 connection to Groq, kept warm for the whole session.
	// A cold turn pays a DNS lookup plus a TLS handshake before the model is even
	// asked anything, measured at ~40 ms from this machine; a warm connection
	// pays neither.
	config.HTTPClient = &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          8,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ExpectContinueTimeout: time.Second,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
		},
		// No client timeout: a streaming reply must not be cut mid-sentence.
		Timeout: 0,
	}
	client := openai.NewClientWithConfig(config)

	b := &Brain{
		client:      client,
		store:       store,
		activeTurns: make(map[string]*turnState),
	}
	// Warm the connection now, so the first real question does not pay for the
	// handshake. Failure is not fatal: the first turn simply pays it instead.
	go b.warm(ctx)
	return b, nil
}

// ProcessTurn processes a finalized transcript turn: reads memory, runs Groq stream, and persists conversation.
// Budget for one spoken turn. A spoken answer is 15-30 words, so 160 tokens of
// reply is generous, and the whole turn is kept well inside the 1000 TPM cap.
const (
	historyKeepMessages   = 4
	historyMessageCharCap = 240
	replyTokenCap         = 160
)

// trimHistory keeps the newest messages and caps each one's length. The store
// returns the whole session, which grows without bound across a practice run.
func trimHistory(history []openai.ChatCompletionMessage, keep, charCap int) []openai.ChatCompletionMessage {
	if keep <= 0 || len(history) <= keep {
		out := make([]openai.ChatCompletionMessage, 0, len(history))
		for _, m := range history {
			out = append(out, truncateMessage(m, charCap))
		}
		return out
	}
	tail := history[len(history)-keep:]
	out := make([]openai.ChatCompletionMessage, 0, len(tail))
	for _, m := range tail {
		out = append(out, truncateMessage(m, charCap))
	}
	return out
}

func truncateMessage(m openai.ChatCompletionMessage, charCap int) openai.ChatCompletionMessage {
	if charCap > 0 && len(m.Content) > charCap {
		m.Content = m.Content[:charCap]
	}
	return m
}

// estimateTokens is the usual four-characters-per-token approximation. It is
// deliberately labelled an estimate: the authoritative count is Groq's own
// usage field, which the transport logs when a turn completes.
func estimateTokens(msgs []openai.ChatCompletionMessage) int {
	total := 0
	for _, m := range msgs {
		total += len(m.Content)
	}
	return total/4 + 4*len(msgs)
}

// warm opens the TLS session and the HTTP/2 connection with a one-token request.
func (b *Brain) warm(ctx context.Context) {
	warmCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stream, err := b.client.CreateChatCompletionStream(warmCtx, openai.ChatCompletionRequest{
		Model:     llmModel(),
		Messages:  []openai.ChatCompletionMessage{{Role: openai.ChatMessageRoleUser, Content: "hi"}},
		Stream:    true,
		MaxTokens: 1,
	})
	if err != nil {
		log.Printf("[Brain] Connection pre-warm failed (the first turn will pay the handshake): %v", err)
		return
	}
	for {
		if _, err := stream.Recv(); err != nil {
			break
		}
	}
	stream.Close()
	log.Printf("[Brain] Connection pre-warmed to %s", llmBaseURL())
}

func (b *Brain) ProcessTurn(ctx context.Context, sessionID string, text string) error {
	log.Printf("[Brain] Processing turn for session %s: %q", sessionID, text)

	// Intercept any active generation
	b.Interrupt(sessionID)

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancelDeadline context.CancelFunc
		ctx, cancelDeadline = context.WithTimeout(ctx, groqDefaultTimeout)
		defer cancelDeadline()
	}

	turnCtx, cancel := context.WithCancel(ctx)
	tState := &turnState{cancel: cancel}
	b.mu.Lock()
	b.activeTurns[sessionID] = tState
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		if b.activeTurns[sessionID] == tState {
			delete(b.activeTurns, sessionID)
		}
		b.mu.Unlock()
		cancel()
	}()

	// 1. Fetch historical transcripts from MemoryStore.
	// Trimmed to a short window: Groq caps this key at 1000 tokens per minute for
	// qwen3-8b, counted over input plus output, and an unbounded history is what
	// pushed a normal turn over the cap and into the canned fallback.
	history, err := b.store.Read(turnCtx, sessionID)
	if err != nil {
		return fmt.Errorf("failed to read memory for session %s: %w", sessionID, err)
	}
	history = trimHistory(history, historyKeepMessages, historyMessageCharCap)

	// 2. Prepare messages for Groq
	sysMsg := openai.ChatCompletionMessage{
		Role: openai.ChatMessageRoleSystem,
		Content: `You are Zeplin, a guitar tutor speaking aloud in real time. Answer in 1-2 short sentences (under 30 words). Plain speech only: no markdown, lists, or code.
- Casual talk or a mic check: answer warmly and directly, no practice lecture.
- Music theory or anatomy: one clear, intuitive explanation.
- "What chord did I play": use the most recent strum fact if one is given; otherwise say you did not hear a strum and ask for one. Never guess or name the lesson target.
- Muted or buzzing strings: give one physical tip (arch the knuckles, fret behind the wire, mute unneeded bass strings).`,
	}

	userMsg := openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleUser,
		Content: text,
	}

	messages := []openai.ChatCompletionMessage{sysMsg}
	messages = append(messages, history...)
	messages = append(messages, userMsg)

	modelName := llmModel()

	req := openai.ChatCompletionRequest{
		Model:     modelName,
		Messages:  messages,
		Stream:    true,
		MaxTokens: replyTokenCap,
	}
	log.Printf("[Brain] Prompt budget for %s: ~%d tokens (system %d, history %d in %d messages, user %d), reply cap %d",
		sessionID, estimateTokens(messages), estimateTokens([]openai.ChatCompletionMessage{sysMsg}),
		estimateTokens(history), len(history), estimateTokens([]openai.ChatCompletionMessage{userMsg}), replyTokenCap)

	// 3. Invoke the stream with one jittered retry
	stream, err := b.client.CreateChatCompletionStream(turnCtx, req)
	if err != nil && turnCtx.Err() == nil {
		jitter := time.Duration(150+rand.Intn(150)) * time.Millisecond
		log.Printf("[Brain] Groq stream failed (%v); retrying once in %v...", err, jitter)
		select {
		case <-turnCtx.Done():
		case <-time.After(jitter):
			stream, err = b.client.CreateChatCompletionStream(turnCtx, req)
		}
	}
	if err != nil {
		log.Printf("[Brain] Groq stream initiation error: %v", err)
		fallback := "Sorry, I had a quick hiccup—can you repeat that?"
		errMsg := strings.ToLower(err.Error())
		if strings.Contains(errMsg, "429") || strings.Contains(errMsg, "rate limit") {
			log.Printf("[Brain] Rate limit (429) hit on Groq API. Recovering gracefully.")
			fallback = "I'm catching my breath for a quick second—ask me again in just a moment."
		}
		if b.OnToken != nil {
			b.OnToken(ctx, sessionID, fallback)
		}
		if b.OnFlush != nil {
			b.OnFlush(ctx, sessionID)
		}
		if b.OnComplete != nil {
			b.OnComplete(ctx, sessionID, fallback)
		}
		return fmt.Errorf("failed to start streaming response: %w", err)
	}
	defer stream.Close()

	fmt.Printf("[AI Response for %s]: ", sessionID)

	var fullResponse string
	for {
		response, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// Could be context canceled from interruption
			if errors.Is(turnCtx.Err(), context.Canceled) {
				fmt.Println(" [Interrupted]")
				break
			}
			fmt.Println()
			if fullResponse == "" {
				fallback := "Sorry, I had a brief connection blip. What were you saying?"
				errMsg := strings.ToLower(err.Error())
				if strings.Contains(errMsg, "429") || strings.Contains(errMsg, "rate limit") {
					log.Printf("[Brain] Rate limit (429) hit during stream recv. Recovering gracefully.")
					fallback = "I'm catching my breath for a quick second—ask me again in just a moment."
				}
				if b.OnToken != nil {
					b.OnToken(ctx, sessionID, fallback)
				}
				if b.OnFlush != nil {
					b.OnFlush(ctx, sessionID)
				}
			}
			return fmt.Errorf("error receiving stream chunk: %w", err)
		}

		if len(response.Choices) > 0 {
			content := response.Choices[0].Delta.Content
			if content != "" {
				fmt.Print(content)
				fullResponse += content
				if b.OnToken != nil {
					b.OnToken(ctx, sessionID, content)
				}
			}
		}
	}
	fmt.Println()
	if b.OnFlush != nil {
		b.OnFlush(ctx, sessionID)
	}

	// 4. Save to memory if response is not empty
	if fullResponse != "" {
		if b.OnComplete != nil {
			b.OnComplete(ctx, sessionID, fullResponse)
		}
		assistantMsg := openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleAssistant,
			Content: fullResponse,
		}
		err = b.store.Append(ctx, sessionID, userMsg, assistantMsg)
		if err != nil {
			return fmt.Errorf("failed to save conversation turn to memory: %w", err)
		}
		log.Printf("[Brain] Completed turn for session %s. Saved 2 messages.", sessionID)
	} else {
		// Just save user message if interrupted before any text generated
		err = b.store.Append(ctx, sessionID, userMsg)
		if err != nil {
			return fmt.Errorf("failed to save conversation turn to memory: %w", err)
		}
		log.Printf("[Brain] Turn interrupted before response for session %s. Saved 1 message.", sessionID)
	}

	return nil
}

// Interrupt immediately cancels the active generation turn for a session.
func (b *Brain) Interrupt(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if tState, ok := b.activeTurns[sessionID]; ok {
		log.Printf("[Brain] Interrupted active generation for session %s", sessionID)
		tState.cancel()
		delete(b.activeTurns, sessionID)
	}
}
