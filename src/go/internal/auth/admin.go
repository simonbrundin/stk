// Package auth kontrollerar behörighet för ändrande endpoints.
package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// rolesClaim är Zitadels claim för projektroller.
const rolesClaim = "urn:zitadel:iam:org:project:roles"

// Admin kontrollerar att anroparen har en administratörsroll.
//
// Gatewayen (Envoy) autentiserar med OIDC och vidarebefordrar access-token i
// X-Access-Token. Rollerna hämtas från Zitadels userinfo-endpoint och cachas
// kort, så varje anrop inte kostar ett extra HTTP-anrop.
type Admin struct {
	// Required slår på kontrollen. False används i dev, där ingen gateway
	// sätter någon token.
	Required bool

	// UserInfoURL är Zitadels userinfo-endpoint, t.ex.
	// https://auth.simonbrundin.com/oidc/v1/userinfo.
	UserInfoURL string

	// Role är rollen som krävs, t.ex. "admin".
	Role string

	client *http.Client
	cache  map[string]cacheEntry
}

type cacheEntry struct {
	allowed bool
	until   time.Time
}

// New skapar en behörighetskontroll.
func New(required bool, userInfoURL, role string) *Admin {
	return &Admin{
		Required:    required,
		UserInfoURL: strings.TrimSpace(userInfoURL),
		Role:        strings.TrimSpace(role),
		client:      &http.Client{Timeout: 5 * time.Second},
		cache:       map[string]cacheEntry{},
	}
}

// Allowed avgör om anropet får ändra något.
//
// När kontrollen inte är påslagen (dev) släpps anropet igenom. I prod krävs
// en token som Zitadel säger har rätt projektroll.
func (a *Admin) Allowed(ctx context.Context, token string) (bool, string) {
	if !a.Required {
		return true, ""
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return false, "ingen inloggning hittades"
	}

	if entry, ok := a.cache[token]; ok && time.Now().Before(entry.until) {
		return entry.allowed, ""
	}

	allowed, err := a.check(ctx, token)
	if err != nil {
		log.Printf("auth: kunde inte kontrollera roll: %v", err)
		return false, "kunde inte kontrollera behörigheten"
	}

	a.cache[token] = cacheEntry{allowed: allowed, until: time.Now().Add(time.Minute)}

	if !allowed {
		return false, fmt.Sprintf("rollen %q krävs", a.Role)
	}

	return true, ""
}

// check frågar Zitadel vilka roller tokenen har.
func (a *Admin) check(ctx context.Context, token string) (bool, error) {
	if a.UserInfoURL == "" {
		return false, fmt.Errorf("userinfo-url saknas")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.UserInfoURL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := a.client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("userinfo svarade %d", resp.StatusCode)
	}

	var claims map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&claims); err != nil {
		return false, err
	}

	roles, ok := claims[rolesClaim].(map[string]any)
	if !ok {
		return false, nil
	}

	_, has := roles[a.Role]

	return has, nil
}
