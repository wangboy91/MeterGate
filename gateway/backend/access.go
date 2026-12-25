package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// An application key can opt in to user JWTs without giving up direct calls.
// Existing "business" credentials remain exchange-only.
type Policy struct {
	Mode, Owner              string
	AllowUserJWT             bool
	Expires                  int64
	DailyTokens, MonthlyCost int64
	Concurrency              int
	Lanes                    []string
	LogMode                  string
	LogDays                  int
}

func validatePolicyScope(p Policy, native bool, features, aliases []string) {
	require(!p.AllowUserJWT || (p.Mode == ""), 400, "invalid_role")
	if p.Mode == "" {
		require(len(p.Lanes) == 0 && p.Owner == "" && p.Expires == 0 && p.DailyTokens == 0 && p.MonthlyCost == 0 && p.Concurrency == 0 && p.LogMode == "", 400, "legacy_policy")
		return
	}
	require(!native && has([]string{"agent", "business"}, p.Mode), 400, "invalid_role")
	require(len(features) > 0 && len(aliases) > 0 && len(p.Lanes) > 0, 400, "scope_required")
	if p.Mode == "agent" {
		validID(p.Owner)
		require(len(features) == 1, 400, "one_feature_required")
	} else {
		require(p.Owner == "", 400, "unexpected_owner")
	}
	validateList(p.Lanes)
	for _, lane := range p.Lanes {
		require(has([]string{"free", "pass", "paid"}, lane), 400, "invalid_lane")
	}
	require(p.Expires > 0 && p.Expires <= 253402300799 && p.Concurrency > 0 && p.Concurrency <= 10000 && p.DailyTokens >= 0 && p.DailyTokens <= 1e15 && p.MonthlyCost >= 0 && p.MonthlyCost <= 1e15, 400, "invalid_token_limits")
	if p.LogMode != "" {
		validatePolicy(LogPolicy{Mode: p.LogMode, Days: p.LogDays})
	}
}

func (id identity) allowedRoutes(f Feature, alias string, rt *runtimeConfig) []string {
	var routes []string
	for _, name := range f.Routes[alias] {
		lane := rt.providers[name].Lane
		// Older credentials never opt in to another spending lane.
		if id.Mode == "" && lane == f.Lane || id.Mode != "" && has(id.Lanes, lane) {
			routes = append(routes, name)
		}
	}
	return routes
}

func (id identity) canIssueUserJWT() bool {
	return id.Mode == "business" || (id.Mode == "" && id.AllowUserJWT)
}

func (id identity) allowsFeature(code string) bool {
	return len(id.features) == 0 || has(id.features, code)
}

func (id identity) accessMode() string {
	if id.Mode != "" {
		return id.Mode
	}
	if id.boundFeature != "" {
		return "jwt"
	}
	return "application"
}

type userClaims struct {
	jwt.RegisteredClaims
	App        string `json:"app"`
	Feature    string `json:"feature"`
	Client     string `json:"client_id"`
	Generation int64  `json:"generation"`
}

func signingKey() []byte {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("MG_MASTER_KEY"))
	require(err == nil && len(key) == 32, 503, "master_key_required")
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("metergate/access-token/v1"))
	return mac.Sum(nil)
}
func (rt *runtimeConfig) lookup(token string) identity {
	who, ok := rt.keys[sha256.Sum256([]byte(token))]
	require(ok && (who.Expires == 0 || time.Now().Unix() < who.Expires), 403, "forbidden")
	return who
}
func (s *Server) exchange(c *gin.Context) {
	defer adminGuard(c)
	c.Header("Cache-Control", "no-store")
	rt := s.state.Load()
	key, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	require(ok, 403, "forbidden")
	who := rt.lookup(key)
	require(who.canIssueUserJWT(), 403, "exchange_denied")
	expected := c.GetHeader("X-MeterGate-Application")
	require(expected == "" || expected == who.app, 403, "application_denied")
	var in struct {
		User    string `json:"user_id"`
		Feature string `json:"feature"`
	}
	adminBody(c, &in)
	validID(in.User)
	f, ok := rt.apps[who.app].Features[in.Feature]
	require(ok && !f.Disabled && who.allowsFeature(in.Feature), 403, "feature_denied")
	now := time.Now()
	until := now.Unix() + 300
	if who.Expires != 0 {
		until = min(until, who.Expires)
	}
	claims := userClaims{App: who.app, Client: who.keyID, Feature: in.Feature, Generation: rt.apps[who.app].Keys[who.keyID].Generation, RegisteredClaims: jwt.RegisteredClaims{
		Subject: in.User, Issuer: "metergate", Audience: jwt.ClaimStrings{"metergate-text"}, ID: randomToken(), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(time.Unix(until, 0))}}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(signingKey())
	check(err)
	c.JSON(200, gin.H{"access_token": signed, "token_type": "Bearer", "expires_in": until - now.Unix()})
}

func (rt *runtimeConfig) authenticate(c *gin.Context) identity {
	raw := c.GetHeader("Authorization")
	token, ok := strings.CutPrefix(raw, "Bearer ")
	if raw == "" {
		switch c.FullPath() {
		case "/v1/messages":
			token = c.GetHeader("x-api-key")
		case "/v1beta/models/:action", "/v1/models/:action":
			token = c.GetHeader("x-goog-api-key")
		}
		ok = token != ""
	}
	require(ok && len(token) <= 4096, 403, "forbidden")
	if _, found := rt.keys[sha256.Sum256([]byte(token))]; found {
		who := rt.lookup(token)
		require(who.Mode != "business", 403, "exchange_required")
		if who.Mode == "agent" {
			who.boundUser = who.Owner
			who.boundFeature = who.features[0]
		}
		return who
	}
	require(strings.Count(token, ".") == 2, 403, "forbidden")
	var claims userClaims
	parsed, err := jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) { return signingKey(), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithIssuer("metergate"), jwt.WithAudience("metergate-text"), jwt.WithIssuedAt())
	require(err == nil && parsed.Valid && claims.IssuedAt != nil && valid.MatchString(claims.Subject), 403, "invalid_token")
	k, exists := rt.apps[claims.App].Keys[claims.Client]
	require(exists && !k.Disabled && k.Generation == claims.Generation, 403, "forbidden")
	hash, err := hex.DecodeString(k.Hash)
	check(err)
	who, exists := rt.keys[[32]byte(hash)]
	require(exists && who.app == claims.App && who.keyID == claims.Client && who.canIssueUserJWT(), 403, "forbidden")
	f, ok := rt.apps[who.app].Features[claims.Feature]
	require(ok && !f.Disabled && who.allowsFeature(claims.Feature) && (who.Expires == 0 || time.Now().Unix() < who.Expires), 403, "forbidden")
	who.boundUser, who.boundFeature = claims.Subject, claims.Feature
	return who
}

func (r *request) bindIdentity() {
	who := r.caller
	// JWTs inherit the application's routing policy, but are bound to one user
	// and feature and can only be used on text endpoints.
	if who.boundFeature == "" {
		return
	}
	require(has([]string{"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1beta/models/:action", "/v1/models/:action"}, r.c.FullPath()), 403, "text_only")
	require((r.user == "" || r.user == who.boundUser) && (r.feature == "" || r.feature == who.boundFeature), 403, "identity_mismatch")
	r.user, r.feature = who.boundUser, who.boundFeature
	if r.id == "" && who.Mode == "agent" {
		r.id = "agent-" + randomToken()
	}
}
