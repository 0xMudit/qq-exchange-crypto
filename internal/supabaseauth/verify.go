// Package supabaseauth verifies a Supabase access token through the Supabase
// Auth user endpoint. Tokens are never trusted based on decoded JWT claims.
package supabaseauth

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Verifier struct {
	url    string
	key    string
	client *http.Client
	mu     sync.Mutex
	cache  map[[32]byte]cachedUser
}

type cachedUser struct {
	id      string
	expires time.Time
}

func New(projectURL, anonKey string) (*Verifier, error) {
	projectURL = strings.TrimRight(strings.TrimSpace(projectURL), "/")
	if projectURL == "" || anonKey == "" {
		return nil, errors.New("SUPABASE_URL and SUPABASE_ANON_KEY are required together")
	}
	return &Verifier{url: projectURL, key: anonKey, client: &http.Client{Timeout: 4 * time.Second}, cache: make(map[[32]byte]cachedUser)}, nil
}

func (v *Verifier) UserID(ctx context.Context, token string) (string, error) {
	token = strings.TrimSpace(token)
	if len(token) < 40 || len(token) > 8192 {
		return "", errors.New("a valid Supabase bearer token is required")
	}
	digest := sha256.Sum256([]byte(token))
	now := time.Now()
	v.mu.Lock()
	if item, ok := v.cache[digest]; ok && now.Before(item.expires) {
		v.mu.Unlock()
		return item.id, nil
	}
	v.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.url+"/auth/v1/user", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("apikey", v.key)
	resp, err := v.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("verify Supabase session: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("Supabase session is invalid or expired")
	}
	var user struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&user); err != nil {
		return "", fmt.Errorf("decode Supabase user: %w", err)
	}
	if user.ID == "" {
		return "", errors.New("Supabase user response has no id")
	}
	v.mu.Lock()
	if len(v.cache) >= 10000 {
		for k, item := range v.cache {
			if now.After(item.expires) {
				delete(v.cache, k)
			}
		}
		if len(v.cache) >= 10000 {
			v.cache = make(map[[32]byte]cachedUser)
		}
	}
	v.cache[digest] = cachedUser{id: user.ID, expires: now.Add(10 * time.Second)}
	v.mu.Unlock()
	return user.ID, nil
}
