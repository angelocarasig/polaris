// Package linear is the tracker backed by Linear's GraphQL API. Issues opt in
// with a label and are read from one team or project; see Tracker.
//
// Linear allows 2,500 requests per hour per API key. The client keeps well
// under it by backing off: a rate-limited request waits for the reset Linear
// reports, and a failing or unreachable API waits 30s, doubling to 5m.
package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/tracker"
)

// DefaultBaseURL is Linear's GraphQL endpoint.
const DefaultBaseURL = "https://api.linear.app/graphql"

const (
	backoffBase = 30 * time.Second
	backoffMax  = 5 * time.Minute
	// rateLimitFallback is the wait when a rate-limited response names no
	// reset time.
	rateLimitFallback = time.Minute
	// maxResponseBytes caps a response body read.
	maxResponseBytes = 16 << 20
)

// unauthorizedHint is how to fix a rejected key.
const unauthorizedHint = "create a personal API key at linear.app/settings/api and set LINEAR_API_KEY"

// UnavailableError reports a request that failed on Linear's side (5xx) or
// never reached it. The client sends nothing more until RetryAt.
type UnavailableError struct {
	RetryAt time.Time
	Err     error
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("linear unavailable; retry at %s: %v", e.RetryAt.UTC().Format(time.RFC3339), e.Err)
}

func (e *UnavailableError) Unwrap() error { return e.Err }

// BackoffUntil is when the client sends requests again; see
// tracker.BackoffUntil.
func (e *UnavailableError) BackoffUntil() time.Time { return e.RetryAt }

// Client sends GraphQL requests to Linear with a personal API key. It is safe
// for concurrent use.
type Client struct {
	// BaseURL is the GraphQL endpoint; empty means DefaultBaseURL.
	BaseURL string
	// HTTP sends requests; nil means http.DefaultClient.
	HTTP *http.Client
	// APIKey is a personal API key, sent as the Authorization header with no
	// "Bearer" prefix.
	APIKey string

	now func() time.Time

	mu       sync.Mutex
	failures int
	// blockedUntil and blockedErr hold the backoff in force: requests before
	// blockedUntil return blockedErr without being sent.
	blockedUntil time.Time
	blockedErr   error
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphQLResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []graphQLError  `json:"errors"`
}

type graphQLError struct {
	Message    string `json:"message"`
	Extensions struct {
		Code                   string `json:"code"`
		UserPresentableMessage string `json:"userPresentableMessage"`
	} `json:"extensions"`
}

// do sends one query and decodes its data into out.
func (c *Client) do(ctx context.Context, query string, variables map[string]any, out any) error {
	if err := c.waitErr(); err != nil {
		return err
	}

	body, err := json.Marshal(graphQLRequest{Query: query, Variables: variables})
	if err != nil {
		return fmt.Errorf("encode linear request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build linear request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", c.APIKey)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return c.backoff(fmt.Errorf("send linear request: %w", err))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return c.backoff(fmt.Errorf("read linear response: %w", err))
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return unauthorized()
	case resp.StatusCode == http.StatusTooManyRequests:
		return c.rateLimited(resp.Header)
	case resp.StatusCode >= 500:
		return c.backoff(fmt.Errorf("linear returned HTTP %d", resp.StatusCode))
	}

	var decoded graphQLResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("linear returned HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("decode linear response: %w", err)
	}
	for _, gqlErr := range decoded.Errors {
		switch gqlErr.Extensions.Code {
		case "RATELIMITED":
			return c.rateLimited(resp.Header)
		case "AUTHENTICATION_ERROR":
			return unauthorized()
		}
	}
	if len(decoded.Errors) > 0 {
		if entity, ok := entityNotFound(decoded.Errors); ok {
			missing := &EntityNotFoundError{Entity: entity, Message: errorMessages(decoded.Errors)}
			if entity == "Issue" {
				return fmt.Errorf("%w: %w", missing, tracker.ErrNotFound)
			}
			return missing
		}
		return fmt.Errorf("linear query failed: %s", errorMessages(decoded.Errors))
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("linear returned HTTP %d", resp.StatusCode)
	}

	c.succeeded()
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(decoded.Data, out); err != nil {
		return fmt.Errorf("decode linear data: %w", err)
	}
	return nil
}

func (c *Client) baseURL() string {
	if c.BaseURL == "" {
		return DefaultBaseURL
	}
	return c.BaseURL
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP == nil {
		return http.DefaultClient
	}
	return c.HTTP
}

func (c *Client) clock() time.Time {
	if c.now == nil {
		return time.Now()
	}
	return c.now()
}

// waitErr returns the error in force while a backoff lasts, or nil.
func (c *Client) waitErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blockedErr != nil && c.clock().Before(c.blockedUntil) {
		return c.blockedErr
	}
	return nil
}

// backoff records a failure and holds requests for 30s, doubling with each
// consecutive failure up to 5m.
func (c *Client) backoff(cause error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures++
	wait := backoffBase
	for i := 1; i < c.failures && wait < backoffMax; i++ {
		wait *= 2
	}
	wait = min(wait, backoffMax)
	err := &UnavailableError{RetryAt: c.clock().Add(wait), Err: cause}
	c.blockedUntil, c.blockedErr = err.RetryAt, err
	return err
}

// rateLimited holds requests until the reset Linear reports: Retry-After in
// seconds, else X-RateLimit-Requests-Reset in epoch milliseconds.
func (c *Client) rateLimited(header http.Header) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	retryAt := now.Add(rateLimitFallback)
	if seconds, err := strconv.Atoi(strings.TrimSpace(header.Get("Retry-After"))); err == nil && seconds >= 0 {
		retryAt = now.Add(time.Duration(seconds) * time.Second)
	} else if ms, err := strconv.ParseInt(strings.TrimSpace(header.Get("X-RateLimit-Requests-Reset")), 10, 64); err == nil && ms > 0 {
		retryAt = time.UnixMilli(ms)
	}
	err := tracker.ErrRateLimited{RetryAt: retryAt}
	c.blockedUntil, c.blockedErr = retryAt, err
	return err
}

func (c *Client) succeeded() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures = 0
	c.blockedUntil, c.blockedErr = time.Time{}, nil
}

func unauthorized() error {
	return fmt.Errorf("linear rejected the API key (%s): %w", unauthorizedHint, tracker.ErrUnauthorized)
}

// EntityNotFoundError reports a request that names an entity Linear does not
// have. Only a missing Issue also wraps tracker.ErrNotFound: a missing
// WorkflowState or Comment is Polaris's stale reference, not a lost issue.
type EntityNotFoundError struct {
	// Entity is the type Linear names, such as "Issue" or "WorkflowState".
	Entity  string
	Message string
}

func (e *EntityNotFoundError) Error() string {
	return fmt.Sprintf("linear %s not found: %s", e.Entity, e.Message)
}

// entityNotFoundPrefix is how Linear words a missing entity; it reports it
// only in the message, as "Entity not found: Issue".
const entityNotFoundPrefix = "entity not found:"

// entityNotFound returns the entity type named by a not-found error.
func entityNotFound(errs []graphQLError) (string, bool) {
	for _, e := range errs {
		lower := strings.ToLower(e.Message)
		i := strings.Index(lower, entityNotFoundPrefix)
		if i < 0 {
			continue
		}
		rest := strings.Fields(e.Message[i+len(entityNotFoundPrefix):])
		if len(rest) == 0 {
			return "", true
		}
		return strings.Trim(rest[0], ".,;:-"), true
	}
	return "", false
}

// isEntityNotFound reports whether err is a missing entity of type entity.
func isEntityNotFound(err error, entity string) bool {
	var missing *EntityNotFoundError
	return errors.As(err, &missing) && missing.Entity == entity
}

func errorMessages(errs []graphQLError) string {
	messages := make([]string, 0, len(errs))
	for _, e := range errs {
		msg := e.Extensions.UserPresentableMessage
		if msg == "" {
			msg = e.Message
		}
		messages = append(messages, msg)
	}
	return strings.Join(messages, "; ")
}
