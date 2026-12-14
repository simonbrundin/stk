package matchi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// keycloakPage är en förenklad version av Keycloaks inloggningssida.
const keycloakPage = `<html><body>
<script>var kcContext = {
	"baseURI": {"path": "/", "rawPath": "/", "query": "client_id=webapp&tab_id=tab-1&session_code=session-1&execution=execution-1"},
	"rawQuery": "client_id=webapp&tab_id=tab-1&session_code=session-1&execution=execution-1"
};</script>
<form action="x" method="post">
	<input name="session_code" value="session-1" />
	<input name="execution" value="execution-1" />
	<input name="tab_id" value="tab-1" />
	<input name="client_id" value="webapp" />
</form>
</body></html>`

// TestLoginWithValidSession testar att en giltig session räcker.
//
// När sessionen fortfarande gäller skickar MATCHi vidare in i
// administrationen i stället för att visa inloggningsformuläret. Klienten
// får då ingen session_code, men är redan inloggad.
func TestLoginWithValidSession(t *testing.T) {
	var authCalls int

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.Redirect(w, r, "/facility/booking/index", http.StatusFound)
		case "/facility/booking/index":
			w.Write([]byte("<html>Tidsbokning</html>"))
		case "/realms/matchi/login-actions/authenticate":
			authCalls++
			http.Redirect(w, r, "/facility/booking/index", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "user", "password", 5*time.Second, nil)

	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}

	if authCalls != 0 {
		t.Errorf("inloggningen kördes %d gånger trots giltig session", authCalls)
	}
}

// TestLoginWithCredentials testerar den vanliga inloggningsvägen.
func TestLoginWithCredentials(t *testing.T) {
	var (
		authCalls int
		user      string
		pass      string
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Write([]byte(keycloakPage))
		case "/realms/matchi/login-actions/authenticate":
			authCalls++
			_ = r.ParseForm()
			user = r.PostFormValue("username")
			pass = r.PostFormValue("password")
			http.Redirect(w, r, "/facility/booking/index", http.StatusFound)
		case "/facility/booking/index":
			w.Write([]byte("<html>Tidsbokning</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "user", "password", 5*time.Second, nil)

	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}

	if authCalls != 1 {
		t.Errorf("inloggningen kördes %d gånger, vill ha 1", authCalls)
	}

	if user != "user" || pass != "password" {
		t.Errorf("uppgifterna som skickades = %q/%q, vill ha %q/%q", user, pass, "user", "password")
	}
}

// TestLoginWithoutKeycloakParams testar att en sida utan sessionsparametrar
// ger ett fel.
func TestLoginWithoutKeycloakParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			w.Write([]byte("<html>ingen inloggningsformulär</html>"))
			return
		}

		http.NotFound(w, r)
	}))
	defer server.Close()

	client := NewClient(server.URL, "user", "password", 5*time.Second, nil)

	err := client.Login(context.Background())
	if err == nil {
		t.Fatal("sidan utan sessionsparametrar ska ge ett fel")
	}

	if !strings.Contains(err.Error(), "Keycloak") {
		t.Errorf("felet = %v, vill ha ett fel om Keycloak-parametrar", err)
	}
}

// TestLoginWithTOTP testar inloggning mot ett konto som kräver engångskod.
//
// Keycloak svarar med engångskodssidan efter att lösenordet godtagits, och
// klienten måste då skicka en kod som räknats fram ur hemligheten.
func TestLoginWithTOTP(t *testing.T) {
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

	var (
		server   *httptest.Server
		otpCalls int
		authURL  string
	)

	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Write([]byte(keycloakPage))
		case "/realms/matchi/login-actions/authenticate":
			if r.FormValue("otp") == "" {
				// Lösenordet godtogs - nu vill Keycloak ha engångskoden.
				w.Write([]byte(`<html>login-otp.ftl
<script>var kcContext = { "url": { "loginAction": "` + authURL + `" } };</script>
</html>`))

				return
			}

			otpCalls++
			http.Redirect(w, r, "/facility/booking/index", http.StatusFound)
		case "/facility/booking/index":
			w.Write([]byte("<html>Tidsbokning</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	authURL = server.URL + "/realms/matchi/login-actions/authenticate?session_code=s&execution=e&client_id=webapp&tab_id=t"

	client := NewClient(server.URL, "user", "password", 5*time.Second, nil)
	client.SetTOTPSecret(secret)

	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}

	if otpCalls != 1 {
		t.Errorf("engångskoden skickades %d gånger, vill ha 1", otpCalls)
	}
}

// TestLoginWithoutTOTPSecret kontrollerar att ett konto med engångskod ger
// ett tydligt fel när hemligheten saknas.
func TestLoginWithoutTOTPSecret(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Write([]byte(keycloakPage))
		case "/realms/matchi/login-actions/authenticate":
			w.Write([]byte(`<html>login-otp.ftl</html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "user", "password", 5*time.Second, nil)

	err := client.Login(context.Background())
	if err == nil {
		t.Fatal("inloggning utan engångskodshemlighet ska ge ett fel")
	}

	if !strings.Contains(err.Error(), "MATCHI_TOTP_SECRET") {
		t.Errorf("felet = %v, vill nämna MATCHI_TOTP_SECRET", err)
	}
}
