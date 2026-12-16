package brain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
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
	client := openai.NewClientWithConfig(config)

	return &Brain{
		client:      client,
		store:       store,
		activeTurns: make(map[string]*turnState),
	}, nil
}

// ProcessTurn processes a finalized transcript turn: reads memory, runs Groq stream, and persists conversation.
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

	// 1. Fetch historical transcripts from MemoryStore
	history, err := b.store.Read(turnCtx, sessionID)
	if err != nil {
		return fmt.Errorf("failed to read memory for session %s: %w", sessionID, err)
	}

	// 2. Prepare messages for Groq
	sysMsg := openai.ChatCompletionMessage{
		Role: openai.ChatMessageRoleSystem,
		Content: `You are Zeplin, an ambient, intelligent AI music tutor and guitar co-pilot. Your words are spoken aloud in real-time.
Guidelines:
1. VOICE DELIVERY: Keep answers natural, encouraging, and brief (1-3 sentences, 15-30 words). Never use markdown, bullet points, asterisks, or code.
2. CONVERSATIONAL & DIRECT: For casual talk or mic checks, respond warmly and directly without unsolicited practice lectures.
3. MUSIC THEORY & GUITAR ANATOMY: When the student asks conceptual questions (e.g., "What is a fretboard?", "Difference between a chord and a note"), give an open, crystal-clear, intuitive explanation in 1-2 spoken sentences.
4. CHORD INTEGRITY: If the student asks what chord they played:
   - Use [Most Recent Strum Fact] if provided (e.g. "That was a clean C major!").
   - If no strum was detected, honestly say you didn't hear one and ask them to strum clearly. Never guess or claim they played the lesson target.
5. BIOMECHANICS: When advising on muted or buzzing strings, give practical physical tips (arch knuckles, fret right behind the wire, mute unneeded bass strings).`,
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
		Model:    modelName,
		Messages: messages,
		Stream:   true,
	}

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
