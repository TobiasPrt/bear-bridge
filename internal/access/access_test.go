package access_test

import (
	"crypto/rsa"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/TobiasPrt/bear-cloud-mcp/internal/access"
	"github.com/TobiasPrt/bear-cloud-mcp/internal/access/accesstest"
)

func TestVerify(t *testing.T) {
	f := accesstest.New(t)
	v := access.NewVerifier(f.Client())
	other := accesstest.NewKey(t)
	key := f.Key("key-1")
	set := func(k string, val any) func(jwt.MapClaims) { return func(c jwt.MapClaims) { c[k] = val } }
	drop := func(k string) func(jwt.MapClaims) { return func(c jwt.MapClaims) { delete(c, k) } }
	sign := func(m jwt.SigningMethod, k any, kid string) string {
		return accesstest.Sign(t, m, k, kid, f.Claims(nil))
	}

	tests := []struct {
		name, token string
		status      int // 0 means let in
		want        string
	}{
		{"valid user", f.Token(t, nil), 0, "user"},
		{"valid user, other letter case", f.Token(t, set("email", "Owner@Example.com")), 0, "user"},
		{"valid service token", f.Token(t, accesstest.Service), 0, "service-token:test-bot"},
		{"wrong aud", f.Token(t, set("aud", []string{"another-application"})), 401, "wrong audience"},
		{"no aud", f.Token(t, drop("aud")), 401, "required claim missing"},
		{"wrong iss", f.Token(t, set("iss", "https://other.example.com")), 401, "wrong issuer"},
		{"no iss", f.Token(t, drop("iss")), 401, "required claim missing"},
		{"expired", f.Token(t, set("exp", time.Now().Add(-time.Hour).Unix())), 401, "expired"},
		{"no exp", f.Token(t, drop("exp")), 401, "required claim missing"},
		{"not valid yet", f.Token(t, set("nbf", time.Now().Add(time.Hour).Unix())), 401, "not valid yet"},
		{"bad signature", sign(jwt.SigningMethodRS256, other, "key-1"), 401, "bad signature"},
		{"unknown kid", sign(jwt.SigningMethodRS256, other, "key-9"), 401, "unknown signing key"},
		{"no kid", sign(jwt.SigningMethodRS256, key, ""), 401, "token has no kid"},
		{"alg none", sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, "key-1"), 401, "algorithm is not RS256"},
		{"alg HS256 with the public key", sign(jwt.SigningMethodHS256, key.N.Bytes(), "key-1"), 401, "algorithm is not RS256"},
		{"alg RS512", sign(jwt.SigningMethodRS512, key, "key-1"), 401, "algorithm is not RS256"},
		{"garbage", "not-a-token", 401, "malformed token"},
		{"missing header", "", 401, "missing assertion header"},
		{"email not allowed", f.Token(t, set("email", "someone@example.com")), 403, "email not in allowed_emails"},
		{"email not allowed, allowed common_name", f.Token(t, func(c jwt.MapClaims) {
			c["email"], c["common_name"] = "someone@example.com", accesstest.ClientID
		}), 403, "email not in allowed_emails"},
		{"service token not allowed", f.Token(t, func(c jwt.MapClaims) {
			accesstest.Service(c)
			c["common_name"] = "another-client-id.access"
		}), 403, "not in service_tokens"},
		{"common_name with a sub", f.Token(t, func(c jwt.MapClaims) {
			accesstest.Service(c)
			c["sub"] = "made-up-sub"
		}), 403, "common_name together with a sub"},
		{"no identity", f.Token(t, drop("email")), 403, "neither email nor common_name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			if tt.token != "" {
				h.Set(access.Header, tt.token)
			}
			kind, refused := v.Verify(h, f.Config())
			if tt.status == 0 {
				if refused != nil || kind != tt.want {
					t.Fatalf("got %q, %+v", kind, refused)
				}
				return
			}
			if refused == nil || refused.Status != tt.status || !strings.Contains(refused.Reason, tt.want) || kind != "" {
				t.Fatalf("got %q, %+v, want %d %s", kind, refused, tt.status, tt.want)
			}
		})
	}

	h := http.Header{}
	h.Add(access.Header, f.Token(t, nil))
	h.Add(access.Header, f.Token(t, nil))
	if _, refused := v.Verify(h, f.Config()); refused == nil {
		t.Error("two assertion headers were accepted")
	}
}

func TestKeysAreCachedAndRefreshed(t *testing.T) {
	f := accesstest.New(t)
	v := access.NewVerifier(f.Client())
	now := time.Now()
	v.SetKeyClock(func() time.Time { return now })
	c := f.Config()
	verify := func(kid string, key *rsa.PrivateKey) *access.Refusal {
		h := http.Header{}
		h.Set(access.Header, accesstest.Sign(t, jwt.SigningMethodRS256, key, kid, f.Claims(nil)))
		_, refused := v.Verify(h, c)
		return refused
	}
	fetches := func(want int32) {
		t.Helper()
		if got := f.Fetches.Load(); got != want {
			t.Fatalf("%d fetches, want %d", got, want)
		}
	}

	first := f.Key("key-1")
	for range 3 {
		if r := verify("key-1", first); r != nil {
			t.Fatal(r.Reason)
		}
	}
	fetches(1)

	// Rotation: a new kid appears. Unknown kids do not cause a fetch each.
	second := accesstest.NewKey(t)
	f.SetKey("key-2", second)
	if verify("key-2", second) == nil {
		t.Fatal("refetched within the cooldown")
	}
	now = now.Add(10 * time.Second)
	if r := verify("key-2", second); r != nil {
		t.Fatal(r.Reason)
	}
	fetches(2)

	// A withdrawn key stops working once the cache is old.
	f.SetKey("key-1", nil)
	now = now.Add(time.Hour)
	if r := verify("key-1", first); r == nil || r.Reason != "unknown signing key" {
		t.Fatalf("withdrawn key: %v", r)
	}
	fetches(3)

	// Certs unreachable: cached keys still work, unknown ones do not.
	f.Close()
	now = now.Add(time.Hour)
	if r := verify("key-2", second); r != nil {
		t.Fatal(r.Reason)
	}
}
