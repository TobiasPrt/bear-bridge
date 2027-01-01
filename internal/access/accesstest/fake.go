// Package accesstest stands in for the signing side of Cloudflare Access, for
// tests. All values here are made up.
package accesstest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/config"
)

const (
	Audience = "test-audience-tag"
	Email    = "owner@example.com"
	ClientID = "made-up-client-id.access"
)

// Fake answers <team domain>/cdn-cgi/access/certs.
type Fake struct {
	*httptest.Server
	Fetches atomic.Int32

	mu   sync.Mutex
	keys map[string]*rsa.PrivateKey
}

// NewKey returns a signing key.
func NewKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// New starts a fake with one key, "key-1".
func New(t *testing.T) *Fake {
	f := &Fake{keys: map[string]*rsa.PrivateKey{"key-1": NewKey(t)}}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cdn-cgi/access/certs" {
			http.NotFound(w, r)
			return
		}
		f.Fetches.Add(1)
		f.mu.Lock()
		defer f.mu.Unlock()
		keys := []map[string]string{}
		for kid, k := range f.keys {
			keys = append(keys, map[string]string{
				"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes()),
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
	}))
	t.Cleanup(f.Close)
	return f
}

// Key returns a key by its id.
func (f *Fake) Key(kid string) *rsa.PrivateKey {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keys[kid]
}

// SetKey adds a key, or removes it when k is nil.
func (f *Fake) SetKey(kid string, k *rsa.PrivateKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if k == nil {
		delete(f.keys, kid)
		return
	}
	f.keys[kid] = k
}

// Config returns a config that trusts this fake.
func (f *Fake) Config() config.Config {
	return config.Config{
		Listen: "127.0.0.1:0", TeamDomain: f.URL, Audience: Audience, AllowedEmails: []string{Email},
		ServiceTokens: []config.ServiceToken{{Name: "test-bot", ClientID: ClientID}},
	}
}

// Claims returns the claims of a valid user token, changed by edit.
func (f *Fake) Claims(edit func(jwt.MapClaims)) jwt.MapClaims {
	c := jwt.MapClaims{
		"iss": f.URL, "aud": []string{Audience}, "email": Email, "sub": "made-up-sub",
		"iat": time.Now().Unix(), "nbf": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}
	if edit != nil {
		edit(c)
	}
	return c
}

// Service turns the claims into those of a service token.
func Service(c jwt.MapClaims) {
	delete(c, "email")
	c["sub"] = ""
	c["common_name"] = ClientID
}

// Sign signs claims with any method and key.
func Sign(t *testing.T, method jwt.SigningMethod, key any, kid string, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(method, claims)
	token.Header["kid"] = kid
	s, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Token returns a token signed with key-1.
func (f *Fake) Token(t *testing.T, edit func(jwt.MapClaims)) string {
	t.Helper()
	return Sign(t, jwt.SigningMethodRS256, f.Key("key-1"), "key-1", f.Claims(edit))
}
