package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// ProviderConfig holds per-provider AI endpoint and rate limit settings.
type ProviderConfig struct {
	ID             string
	APIURL         string
	APIKey         string
	Model          string
	Timeout        time.Duration
	RateLimitRPS   float64
	RateLimitBurst int
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Request struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
}

type Response struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// Client wraps OpenAI-compatible chat completion calls with rate limiting,
// exponential backoff retries, and a circuit breaker.
type Client struct {
	httpClient  *http.Client
	provider    ProviderConfig
	rateLimiter *rate.Limiter
	logger      *slog.Logger

	cbMu          sync.Mutex
	cbFailures    int
	cbLastFailure time.Time
	cbOpen        bool
	cbHalfOpenAt  time.Time
}

// NewClient constructs a new AI Client for a specific provider.
func NewClient(p ProviderConfig, logger *slog.Logger) *Client {
	if p.Timeout <= 0 {
		p.Timeout = 60 * time.Second
	}
	if p.RateLimitRPS <= 0 {
		p.RateLimitRPS = 2
	}
	if p.RateLimitBurst <= 0 {
		p.RateLimitBurst = 5
	}
	return &Client{
		httpClient:  &http.Client{Timeout: p.Timeout},
		provider:    p,
		rateLimiter: rate.NewLimiter(rate.Limit(p.RateLimitRPS), p.RateLimitBurst),
		logger:      logger,
	}
}

// ClientPool caches AI clients per provider configuration so each AI key/provider
// keeps its own rate limiter and circuit breaker.
type ClientPool struct {
	mu      sync.RWMutex
	clients map[string]*Client
	logger  *slog.Logger
}

// NewClientPool creates a new ClientPool.
func NewClientPool(logger *slog.Logger) *ClientPool {
	return &ClientPool{
		clients: make(map[string]*Client),
		logger:  logger,
	}
}

// Get returns a cached Client for the given ProviderConfig, creating one if needed.
func (pool *ClientPool) Get(p ProviderConfig) *Client {
	cacheKey := fmt.Sprintf("%s|%s|%s|%s|%v|%.2f|%d", p.ID, p.APIURL, p.APIKey, p.Model, p.Timeout, p.RateLimitRPS, p.RateLimitBurst)
	pool.mu.RLock()
	if c, ok := pool.clients[cacheKey]; ok {
		pool.mu.RUnlock()
		return c
	}
	pool.mu.RUnlock()

	pool.mu.Lock()
	defer pool.mu.Unlock()
	if c, ok := pool.clients[cacheKey]; ok {
		return c
	}
	c := NewClient(p, pool.logger)
	pool.clients[cacheKey] = c
	return c
}

// Call sends a prompt to the AI API with retry (exponential backoff + jitter) and circuit breaker.
func (c *Client) Call(ctx context.Context, prompt string) (string, error) {
	if err := c.checkCircuitBreaker(); err != nil {
		return "", err
	}

	if err := c.rateLimiter.Wait(ctx); err != nil {
		return "", fmt.Errorf("rate limit wait: %w", err)
	}

	payload := Request{
		Model:    c.provider.Model,
		Messages: []Message{{Role: "user", Content: prompt}},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	const maxRetries = 3
	var lastErr error

	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(math.Pow(2, float64(attempt))) * time.Second
			jitter := time.Duration(rand.Intn(500)) * time.Millisecond
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(backoff + jitter):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.provider.APIURL, bytes.NewReader(body))
		if err != nil {
			return "", fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+c.provider.APIKey)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			c.logger.Warn("AI request error", "attempt", attempt+1, "err", err)
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError {
			resp.Body.Close()
			lastErr = fmt.Errorf("AI returned status %d", resp.StatusCode)
			c.logger.Warn("AI retryable error", "status", resp.StatusCode, "attempt", attempt+1)
			continue
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			c.recordFailure()
			return "", fmt.Errorf("AI non-retryable status %d", resp.StatusCode)
		}

		var aiResp Response
		if err := json.NewDecoder(resp.Body).Decode(&aiResp); err != nil {
			resp.Body.Close()
			lastErr = err
			continue
		}
		resp.Body.Close()

		if len(aiResp.Choices) == 0 {
			lastErr = errors.New("AI returned empty choices")
			continue
		}

		c.recordSuccess()
		c.logger.Info("AI call success",
			"prompt_tokens", aiResp.Usage.PromptTokens,
			"completion_tokens", aiResp.Usage.CompletionTokens)
		return aiResp.Choices[0].Message.Content, nil
	}

	c.recordFailure()
	return "", fmt.Errorf("AI call failed after %d retries: %w", maxRetries, lastErr)
}

func (c *Client) checkCircuitBreaker() error {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	if c.cbOpen {
		if time.Now().Before(c.cbHalfOpenAt) {
			return errors.New("circuit breaker OPEN: AI service sedang down")
		}
		c.logger.Warn("Circuit breaker HALF-OPEN, mencoba request...")
	}
	return nil
}

func (c *Client) recordSuccess() {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	c.cbFailures = 0
	c.cbOpen = false
}

func (c *Client) recordFailure() {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	c.cbFailures++
	c.cbLastFailure = time.Now()
	if c.cbFailures >= 3 {
		c.cbOpen = true
		c.cbHalfOpenAt = time.Now().Add(30 * time.Second)
		c.logger.Error("Circuit breaker OPENED", "failures", c.cbFailures)
	}
}
