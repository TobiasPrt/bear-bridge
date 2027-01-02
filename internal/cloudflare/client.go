// Package cloudflare creates and checks what the bridge needs at Cloudflare.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// DefaultAPI is the public API.
const DefaultAPI = "https://api.cloudflare.com/client/v4"

// Client calls the API with a token that is never stored or printed.
type Client struct {
	API   string
	Token string
	HTTP  *http.Client
	// Name marks what belongs to this installation. Empty means "bear-bridge".
	// Only a test setup has another name, so that both leave each other alone.
	Name string
	// ReadOnly makes every change fail with a *NeedsSetup, for doctor.
	ReadOnly bool
	// Changes counts the changes made so far.
	Changes int
}

// Error is a refusal by the API.
type Error struct {
	Status  int
	Code    int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("Cloudflare answered %d: %s (code %d)", e.Status, e.Message, e.Code)
}

// Forbidden says whether the token lacks a permission.
func Forbidden(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden)
}

func notFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// NeedsSetup means that something at Cloudflare is missing or different.
type NeedsSetup struct{ What string }

func (e *NeedsSetup) Error() string { return e.What + " is missing or was changed" }

// Conflict means that the host name is already used by something that
// bear-bridge did not create.
type Conflict struct{ What string }

func (e *Conflict) Error() string { return e.What + " already uses this address" }

func code(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}

type object = map[string]any

func (c *Client) get(ctx context.Context, path string, out any) error {
	_, err := c.do(ctx, http.MethodGet, path, nil, out)
	return err
}

// change sends a write. what names it for doctor.
func (c *Client) change(ctx context.Context, what, method, path string, body, out any) error {
	if c.ReadOnly {
		return &NeedsSetup{what}
	}
	if _, err := c.do(ctx, method, path, body, out); err != nil {
		return err
	}
	c.Changes++
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) (pages int, err error) {
	if body == nil {
		return c.send(ctx, method, path, "", nil, out)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	return c.send(ctx, method, path, "application/json", bytes.NewReader(data), out)
}

func (c *Client) send(ctx context.Context, method, path, kind string, payload io.Reader, out any) (pages int, err error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.API+path, payload)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("User-Agent", "bear-bridge")
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("Cloudflare's API cannot be reached: %w", err)
	}
	defer res.Body.Close()
	var answer struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result     json.RawMessage `json:"result"`
		ResultInfo struct {
			TotalPages int `json:"total_pages"`
			TotalCount int `json:"total_count"`
			PerPage    int `json:"per_page"`
		} `json:"result_info"`
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return 0, err
	}
	if len(data) == 0 && res.StatusCode < 300 {
		return 0, nil // nothing to say about something deleted
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return 0, &Error{Status: res.StatusCode, Message: "the answer is not JSON"}
	}
	if !answer.Success || res.StatusCode >= 400 {
		e := &Error{Status: res.StatusCode, Message: http.StatusText(res.StatusCode)}
		if len(answer.Errors) > 0 {
			e.Code, e.Message = answer.Errors[0].Code, answer.Errors[0].Message
		}
		return 0, e
	}
	if out != nil {
		if err := json.Unmarshal(answer.Result, out); err != nil {
			return 0, fmt.Errorf("unexpected answer from Cloudflare to %s", method)
		}
	}
	info := answer.ResultInfo
	if info.TotalPages == 0 && info.PerPage > 0 {
		info.TotalPages = (info.TotalCount + info.PerPage - 1) / info.PerPage
	}
	return info.TotalPages, nil
}

// list reads all pages.
func (c *Client) list(ctx context.Context, path string, query url.Values) ([]object, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("per_page", "50")
	var all []object
	for page := 1; ; page++ {
		query.Set("page", strconv.Itoa(page))
		var items []object
		pages, err := c.do(ctx, http.MethodGet, path+"?"+query.Encode(), nil, &items)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if page >= pages {
			return all, nil
		}
	}
}

func str(o object, key string) string {
	s, _ := o[key].(string)
	return s
}

// holds says whether have contains everything in want. Lists must have the
// same length; durations may be written differently.
func holds(have, want any) bool {
	switch w := want.(type) {
	case object:
		h, ok := have.(object)
		if !ok {
			return false
		}
		for k, v := range w {
			if !holds(h[k], v) {
				return false
			}
		}
		return true
	case []any:
		h, ok := have.([]any)
		if !ok || len(h) != len(w) {
			return false
		}
		for i := range w {
			if !holds(h[i], w[i]) {
				return false
			}
		}
		return true
	case string:
		h, ok := have.(string)
		if !ok {
			return false
		}
		if a, err := time.ParseDuration(h); err == nil {
			if b, err := time.ParseDuration(w); err == nil {
				return a == b
			}
		}
		return h == w
	default:
		return reflect.DeepEqual(have, want)
	}
}

// merge lays want over have and keeps everything else.
func merge(have, want object) object {
	out := object{}
	for k, v := range have {
		out[k] = v
	}
	for k, v := range want {
		h, okH := out[k].(object)
		w, okW := v.(object)
		if okH && okW {
			out[k] = merge(h, w)
			continue
		}
		out[k] = v
	}
	return out
}

func hostOf(uri string) string {
	host, _, _ := strings.Cut(strings.TrimPrefix(uri, "https://"), "/")
	return strings.ToLower(host)
}
