package matchi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Client pratar med MATCHis adminapplikation via cookie-baserad inloggning.
//
// Klienten håller en cookie-jar och loggar in vid behov. Inloggningen
// serialiseras med en mutex eftersom flera anrop kan komma samtidigt.
type Client struct {
	baseURL      string
	authRealmURL string
	username     string
	password     string
	totpSecret   string
	location     *time.Location
	httpClient   *http.Client

	mu        sync.Mutex
	loggedIn  bool
	loginTime time.Time
}

// NewClient skapar en klient mot MATCHi.
//
// Tomma argument faller tillbaka på defaultvärdena: bas-URL, realm, timeout
// och tidszon.
func NewClient(baseURL, username, password string, timeout time.Duration, location *time.Location) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if location == nil {
		location, _ = time.LoadLocation(DefaultLocation)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		jar = nil
	}

	return &Client{
		baseURL:      strings.TrimRight(baseURL, "/"),
		authRealmURL: DefaultAuthRealmPath,
		username:     username,
		password:     password,
		location:     location,
		httpClient: &http.Client{
			Timeout: timeout,
			Jar:     jar,
		},
	}
}

// SetTOTPSecret konfigurerar hemligheten bakom kontots engångskod (2FA).
//
// Utan hemligheten kan klienten inte logga in i ett konto som kräver en
// engångskod.
func (c *Client) SetTOTPSecret(secret string) {
	c.totpSecret = strings.TrimSpace(secret)
}

// isEncryptedSecret identifierar ett värde som inte dekrypterats.
//
// SOPS krypterade värden börjar med "ENC[" - om ett sådant värde skickas
// som lösenord till Keycloak räknas det som ett ogiltigt inloggningsförsök.
func isEncryptedSecret(value string) bool {
	return strings.HasPrefix(strings.TrimSpace(value), "ENC[")
}

// Location returnerar tidszonen klienten tolkar tiderna i.
func (c *Client) Location() *time.Location {
	return c.location
}

// Login loggar in i MATCHi och sparar sessionens cookies.
//
// Inloggningen görs om varje gång sessionen har gått ut, vilket händer
// efter ett antal timmar.
func (c *Client) Login(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.login(ctx)
}

// login utför inloggningen. Anropas med låsen held.
//
// Keycloak svarar ibland med en sida som saknar sessionsparametrarna, vilket
// gör inloggningen flaky. Därför görs inloggningen om ett par gånger innan
// den ger upp.
func (c *Client) login(ctx context.Context) error {
	if c.username == "" || c.password == "" {
		return errors.New("matchi: användarnamn och lösenord krävs")
	}

	// Krypterade hemligheter får aldrig skickas som lösenord. Ett felaktigt
	// dekrypterat secret skulle annars ge Keycloak ogiltiga inloggningsförsök
	// och riskera att kontot låses av brute force-skyddet.
	if isEncryptedSecret(c.password) {
		return errors.New("matchi: lösenordet ser ut att vara krypterat - kontrollera att secreten är dekrypterad")
	}

	var err error

	for attempt := 1; attempt <= loginAttempts; attempt++ {
		err = c.loginOnce(ctx)
		if err == nil {
			c.loggedIn = true
			c.loginTime = time.Now()

			return nil
		}

		if attempt < loginAttempts {
			log.Printf("matchi: inloggningen misslyckades (försök %d av %d): %v", attempt, loginAttempts, err)

			// Cookie-jarret töms mellan försöken. En gammal session kan annars
			// göra att MATCHi skickar vidare in i administrationen, så att
			// inloggningsformuläret aldrig visas.
			c.resetSession()

			time.Sleep(loginRetryDelay * time.Duration(attempt))
		}
	}

	return err
}

// loginOnce gör ett enda inloggningsförsök.
func (c *Client) loginOnce(ctx context.Context) error {
	// Steg 1: Starta inloggningen. Kedjan av omdirigeringar slutar i
	// Keycloak, där vi får session_code, execution och tab_id.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/login", nil)
	if err != nil {
		return fmt.Errorf("matchi: create login request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("matchi: start login: %w", err)
	}
	defer resp.Body.Close()

	body, err := readBody(resp)
	if err != nil {
		return fmt.Errorf("matchi: read login page: %w", err)
	}

	// En giltig session gör att MATCHi skickar vidare in i administrationen
	// i stället för att visa Keycloaks inloggningsformulär. Då finns inga
	// sessionsparametrar att plocka ut, men vi är redan inloggade.
	if c.isAuthenticated(resp) {
		return nil
	}

	realmURL := c.realmURLFrom(resp.Request.URL)
	action, err := loginAction(realmURL, body)
	if err != nil {
		return err
	}

	// Steg 2: Skicka användarnamn och lösenord till Keycloak.
	form := url.Values{
		"username":     {c.username},
		"password":     {c.password},
		"credentialId": {""},
	}

	authReq, err := http.NewRequestWithContext(ctx, http.MethodPost, action, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("matchi: create auth request: %w", err)
	}
	authReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	authResp, err := c.httpClient.Do(authReq)
	if err != nil {
		return fmt.Errorf("matchi: authenticate: %w", err)
	}
	defer authResp.Body.Close()

	authBody, err := readBody(authResp)
	if err != nil {
		return fmt.Errorf("matchi: read auth response: %w", err)
	}

	// Steg 3: Konton med tvåfaktorsinloggning får en sida till: Keycloak vill
	// ha engångskoden innan sessionen skapas.
	if isOTPPage(authBody) {
		return c.submitOTP(ctx, authBody)
	}

	// Steg 4: Kontrollera att vi landade på MATCHi och inte på login-sidan.
	finalURL := authResp.Request.URL
	if finalURL.Host != "" && !strings.Contains(finalURL.Host, hostOf(c.baseURL)) {
		return fmt.Errorf("matchi: inloggning misslyckades, hamnade på %s", finalURL.Host)
	}

	if strings.HasPrefix(finalURL.Path, "/login") {
		return errors.New("matchi: inloggning misslyckades, sessionen återfördes till inloggningen")
	}

	return nil
}

// otpActionPattern plockar ut adressen till engångskodsformuläret ur
// Keycloaks sida.
var otpActionPattern = regexp.MustCompile(`"loginAction"\s*:\s*"([^"]+)"`)

// isOTPPage avgör om svaret är Keycloaks engångskodssida.
func isOTPPage(body string) bool {
	return strings.Contains(body, "login-otp.ftl")
}

// submitOTP skickar engångskoden och kontrollerar att inloggningen gick
// igenom.
func (c *Client) submitOTP(ctx context.Context, page string) error {
	if c.totpSecret == "" {
		return errors.New("matchi: kontot kräver en engångskod - sätt MATCHI_TOTP_SECRET")
	}

	match := otpActionPattern.FindStringSubmatch(page)
	if len(match) < 2 {
		return errors.New("matchi: kunde inte hitta engångskodsformuläret")
	}

	action := strings.ReplaceAll(match[1], `\/`, "/")

	code, err := totpCode(c.totpSecret, time.Now())
	if err != nil {
		return err
	}

	form := url.Values{
		"otp":          {code},
		"credentialId": {""},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, action, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("matchi: create otp request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("matchi: skicka engångskod: %w", err)
	}
	defer resp.Body.Close()

	body, err := readBody(resp)
	if err != nil {
		return fmt.Errorf("matchi: read otp response: %w", err)
	}

	finalURL := resp.Request.URL
	if finalURL.Host != "" && !strings.Contains(finalURL.Host, hostOf(c.baseURL)) {
		if isOTPPage(body) {
			return errors.New("matchi: engångskoden godtogs inte")
		}

		return fmt.Errorf("matchi: inloggning misslyckades efter engångskod, hamnade på %s", finalURL.Host)
	}

	if strings.HasPrefix(finalURL.Path, "/login") {
		return errors.New("matchi: inloggning misslyckades efter engångskod")
	}

	return nil
}

// isAuthenticated avgör om svaret visar att vi redan är inloggade i MATCHi.
//
// En giltig session gör att MATCHi skickar vidare till administrationen,
// medan en utgången session landar på Keycloaks inloggningssida.
func (c *Client) isAuthenticated(resp *http.Response) bool {
	if resp == nil || resp.Request == nil || resp.Request.URL == nil {
		return false
	}

	target := resp.Request.URL
	base := hostOf(c.baseURL)

	if target.Host != base && !strings.HasSuffix(target.Host, "."+base) {
		return false
	}

	return !strings.HasPrefix(target.Path, "/login")
}

// InvalidateSession markerar sessionen som utgången, så att nästa anrop
// loggar in igen. Används när ett svar mitt i en körning visar inloggningssidan.
//
// Flera anrop kan misslyckas samtidigt (t.ex. parallella arbetare). Bara en
// inloggning ska göras: en ny inloggning ogiltigförklarar den föregående,
// så att alla andra samtidigt pågående anrop skulle slås ut igen.
func (c *Client) InvalidateSession() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if time.Since(c.loginTime) < 5*time.Second {
		return
	}

	c.loggedIn = false
	c.resetSession()
}

// resetSession tömmer cookie-jarret, så att nästa inloggningsförsök börjar
// från en ren session.
func (c *Client) resetSession() {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return
	}

	c.httpClient.Jar = jar
}

// ensureLogin loggar in om sessionen saknas eller är för gammal.
func (c *Client) ensureLogin(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.loggedIn && time.Since(c.loginTime) < sessionTTL {
		return nil
	}

	return c.login(ctx)
}

// sessionTTL är hur länge en session antas hålla utan att förnya den.
const sessionTTL = 30 * time.Minute

const (
	// loginAttempts är hur många gånger inloggningen försöks innan den
	// ger upp.
	loginAttempts = 3

	// loginRetryDelay är grundväntet mellan inloggningsförsöken. Väntet
	// fördubblas för varje försök.
	loginRetryDelay = 2 * time.Second
)

// realmURLFrom räknar ut Keycloak-realms URL utifrån den URL som
// inloggningen slutade på.
func (c *Client) realmURLFrom(u *url.URL) string {
	if u == nil {
		return c.baseURL + c.authRealmURL
	}

	if idx := strings.Index(u.Path, "/protocol/"); idx > 0 {
		return u.Scheme + "://" + u.Host + u.Path[:idx]
	}

	return c.baseURL + c.authRealmURL
}

// hostOf returnerar värden på en URL.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}
