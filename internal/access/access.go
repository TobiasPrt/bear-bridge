// Package access checks the identity that Cloudflare Access signs into every
// request.
package access

import (
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/config"
)

const (
	// Header carries the signed identity. No other header is trusted.
	Header = "Cf-Access-Jwt-Assertion"

	// CallerUser and CallerService are the kinds of caller. A service token's
	// name follows after a colon.
	CallerUser    = "user"
	CallerService = "service-token"

	keyTTL      = time.Hour        // refetch, so that withdrawn keys are dropped
	keyCooldown = 10 * time.Second // forged key ids must not cause a fetch each
	clockLeeway = 30 * time.Second
)

var (
	errNoKid           = errors.New("token has no kid")
	errUnknownKid      = errors.New("unknown signing key")
	errKeysUnavailable = errors.New("signing keys unavailable")
)

// Refusal says which check failed. The reason goes to the log only and never
// contains a value from the token or the config.
type Refusal struct {
	Status int
	Reason string
}

func unauthorized(reason string) *Refusal { return &Refusal{http.StatusUnauthorized, reason} }
func forbidden(reason string) *Refusal    { return &Refusal{http.StatusForbidden, reason} }

type accessClaims struct {
	Email      string `json:"email"`
	CommonName string `json:"common_name"`
	jwt.RegisteredClaims
}

// Verifier checks the signed identity of requests.
type Verifier struct {
	keys *keyCache
	now  func() time.Time
}

// NewVerifier returns a Verifier that fetches signing keys with client.
func NewVerifier(client *http.Client) *Verifier {
	return &Verifier{keys: &keyCache{client: client, now: time.Now}, now: time.Now}
}

// Verify checks the Access assertion and returns the kind of caller.
func (v *Verifier) Verify(h http.Header, c config.Config) (string, *Refusal) {
	values := h.Values(Header)
	switch {
	case len(values) == 0 || values[0] == "":
		return "", unauthorized("missing assertion header")
	case len(values) > 1:
		return "", unauthorized("more than one assertion header")
	}

	var claims accessClaims
	token, err := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer(c.TeamDomain),
		jwt.WithAudience(c.Audience),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(clockLeeway),
		jwt.WithTimeFunc(v.now),
	).ParseWithClaims(values[0], &claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if kid == "" {
			return nil, errNoKid
		}
		return v.keys.get(strings.TrimRight(c.TeamDomain, "/")+"/cdn-cgi/access/certs", kid)
	})
	if err != nil {
		return "", unauthorized(failedCheck(token, err))
	}

	// A user has an email. A service token has no email and an empty sub, and
	// is identified by common_name (its client id).
	switch {
	case claims.Email != "":
		if slices.ContainsFunc(c.AllowedEmails, func(e string) bool { return strings.EqualFold(e, claims.Email) }) {
			return CallerUser, nil
		}
		return "", forbidden("caller not allowed: email not in allowed_emails")
	case claims.CommonName != "":
		if claims.Subject != "" {
			return "", forbidden("caller not allowed: common_name together with a sub")
		}
		for _, t := range c.ServiceTokens {
			if t.ClientID == claims.CommonName {
				return CallerService + ":" + t.Name, nil
			}
		}
		return "", forbidden("caller not allowed: common_name not in service_tokens")
	default:
		return "", forbidden("caller not allowed: token has neither email nor common_name")
	}
}

func failedCheck(token *jwt.Token, err error) string {
	if token != nil && token.Header != nil {
		if alg, _ := token.Header["alg"].(string); alg != "RS256" {
			return "algorithm is not RS256"
		}
	}
	for _, check := range []struct {
		err    error
		reason string
	}{
		{errNoKid, errNoKid.Error()},
		{errUnknownKid, errUnknownKid.Error()},
		{errKeysUnavailable, errKeysUnavailable.Error()},
		{jwt.ErrTokenMalformed, "malformed token"},
		{jwt.ErrTokenSignatureInvalid, "bad signature"},
		{jwt.ErrTokenExpired, "expired"},
		{jwt.ErrTokenNotValidYet, "not valid yet"},
		{jwt.ErrTokenRequiredClaimMissing, "required claim missing (exp or aud)"},
		{jwt.ErrTokenInvalidIssuer, "wrong issuer"},
		{jwt.ErrTokenInvalidAudience, "wrong audience"},
	} {
		if errors.Is(err, check.err) {
			return check.reason
		}
	}
	return "invalid token"
}

// keyCache holds the public keys of one certs URL.
type keyCache struct {
	client *http.Client
	now    func() time.Time

	mu      sync.Mutex
	url     string
	keys    map[string]*rsa.PublicKey
	fetched time.Time // last successful fetch
	tried   time.Time // last fetch, successful or not
}

func (k *keyCache) get(url, kid string) (*rsa.PublicKey, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if url != k.url {
		k.url, k.keys, k.fetched, k.tried = url, nil, time.Time{}, time.Time{}
	}
	key, known := k.keys[kid]
	now := k.now()
	if known && now.Sub(k.fetched) < keyTTL {
		return key, nil
	}
	if now.Sub(k.tried) >= keyCooldown {
		k.tried = now
		if keys, err := fetchKeys(k.client, url); err == nil {
			k.keys, k.fetched = keys, now
			key, known = keys[kid]
		}
	}
	switch {
	case known:
		return key, nil
	case k.keys == nil:
		return nil, errKeysUnavailable
	default:
		return nil, errUnknownKid
	}
}

func fetchKeys(client *http.Client, url string) (map[string]*rsa.PublicKey, error) {
	res, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("certs: status %d", res.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set); err != nil {
		return nil, err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, j := range set.Keys {
		n, errN := base64.RawURLEncoding.DecodeString(j.N)
		e, errE := base64.RawURLEncoding.DecodeString(j.E)
		if j.Kid == "" || j.Kty != "RSA" || errN != nil || errE != nil || len(n) < 256 || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[j.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(keys) == 0 {
		return nil, errors.New("certs: no usable keys")
	}
	return keys, nil
}
