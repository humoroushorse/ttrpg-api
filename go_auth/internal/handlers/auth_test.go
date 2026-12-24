package handlers

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/humoroushorse/go_auth/internal/service/auth"
	"github.com/humoroushorse/go_auth/pkg/config"
)

// keycloakAnswer is what the fake Keycloak answers one endpoint with.
type keycloakAnswer struct {
	status int
	body   string
}

// fakeKeycloak answers the realm's token endpoint, the master realm's (the admin token) and user creation.
type fakeKeycloak struct {
	token, adminToken, createUser keycloakAnswer
}

func (f fakeKeycloak) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var answer keycloakAnswer
	switch r.URL.Path {
	case "/realms/ttrpg/protocol/openid-connect/token":
		answer = f.token
	case "/realms/master/protocol/openid-connect/token":
		answer = f.adminToken
	case "/admin/realms/ttrpg/users":
		answer = f.createUser
		if answer.status == http.StatusCreated {
			w.Header().Set("Location", "http://keycloak/admin/realms/ttrpg/users/new-user-id")
		}
	default:
		answer = keycloakAnswer{http.StatusNotFound, `{"error":"not found"}`}
	}
	w.WriteHeader(answer.status)
	_, _ = w.Write([]byte(answer.body))
}

// handlerFor is an AuthHandler talking to keycloakURL.
func handlerFor(keycloakURL string) *AuthHandler {
	keycloakConfig := &config.KeycloakConfig{URL: keycloakURL, DefaultRealm: "ttrpg", ClientID: "ttrpg-ui",
		AdminUser: "admin", AdminPass: "admin"}
	return NewAuthHandler(auth.NewKeycloakService(keycloakConfig), keycloakConfig,
		&config.CookieConfig{Path: "/"}, slog.New(slog.DiscardHandler))
}

// unreachableURL is a Keycloak URL nothing listens on.
func unreachableURL(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	return server.URL
}

func readError(t *testing.T, recorder *httptest.ResponseRecorder) ErrorResponse {
	t.Helper()
	var answer ErrorResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("body %q isn't an ErrorResponse: %v", recorder.Body.String(), err)
	}
	return answer
}

const tokenBody = `{"access_token":"a","refresh_token":"r","id_token":"i","token_type":"Bearer","expires_in":300}`

func TestLoginStatuses(t *testing.T) {
	tests := []struct {
		name     string
		token    keycloakAnswer
		down     bool
		wantCode int
		wantErr  string
	}{
		{"signed in", keycloakAnswer{200, tokenBody}, false, 200, ""},
		{"wrong password", keycloakAnswer{401, `{"error":"invalid_grant","error_description":"Invalid user credentials"}`}, false, 401, "invalid_credentials"},
		{"disabled account", keycloakAnswer{400, `{"error":"invalid_grant","error_description":"Account disabled"}`}, false, 401, "invalid_credentials"},
		{"keycloak error", keycloakAnswer{502, `bad gateway`}, false, 503, "auth_unavailable"},
		{"keycloak down", keycloakAnswer{}, true, 503, "auth_unavailable"},
		{"wrong client secret", keycloakAnswer{401, `{"error":"invalid_client"}`}, false, 500, "login_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keycloakURL := ""
			if tt.down {
				keycloakURL = unreachableURL(t)
			} else {
				server := httptest.NewServer(fakeKeycloak{token: tt.token})
				defer server.Close()
				keycloakURL = server.URL
			}
			form := url.Values{"username": {"aria"}, "password": {"secret-password"}}
			request := httptest.NewRequest(http.MethodPost, "/auth/session/token", strings.NewReader(form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			recorder := httptest.NewRecorder()

			handlerFor(keycloakURL).Login(recorder, request)

			if recorder.Code != tt.wantCode {
				t.Fatalf("status %d, want %d (body %s)", recorder.Code, tt.wantCode, recorder.Body.String())
			}
			if tt.wantErr != "" {
				if got := readError(t, recorder).Error; got != tt.wantErr {
					t.Errorf("error %q, want %q", got, tt.wantErr)
				}
			}
		})
	}
}

func TestRegisterStatuses(t *testing.T) {
	adminOK := keycloakAnswer{200, tokenBody}
	tests := []struct {
		name       string
		adminToken keycloakAnswer
		createUser keycloakAnswer
		down       bool
		wantCode   int
		wantErr    string
	}{
		{"created", adminOK, keycloakAnswer{201, ``}, false, 201, ""},
		{"username taken", adminOK, keycloakAnswer{409, `{"errorMessage":"User exists with same username"}`}, false, 409, "username_taken"},
		{"email taken", adminOK, keycloakAnswer{409, `{"errorMessage":"User exists with same email"}`}, false, 409, "email_taken"},
		{"either taken", adminOK, keycloakAnswer{409, `{"errorMessage":"User exists with same username or email"}`}, false, 409, "user_exists"},
		{"password policy", adminOK, keycloakAnswer{400, `{"field":"password","errorMessage":"invalidPasswordMinDigitsMessage","params":["1"]}`}, false, 400, "weak_password"},
		{"other refusal", adminOK, keycloakAnswer{400, `{"errorMessage":"invalid email"}`}, false, 400, "invalid_user"},
		{"keycloak error", adminOK, keycloakAnswer{500, `oops`}, false, 503, "auth_unavailable"},
		{"admin token refused", keycloakAnswer{401, `{"error":"invalid_grant"}`}, keycloakAnswer{}, false, 503, "auth_unavailable"},
		{"keycloak down", keycloakAnswer{}, keycloakAnswer{}, true, 503, "auth_unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keycloakURL := ""
			if tt.down {
				keycloakURL = unreachableURL(t)
			} else {
				server := httptest.NewServer(fakeKeycloak{adminToken: tt.adminToken, createUser: tt.createUser})
				defer server.Close()
				keycloakURL = server.URL
			}
			body := `{"userName":"aria","email":"aria@example.com","password":"secret-password","firstName":"Aria","lastName":"Vale"}`
			request := httptest.NewRequest(http.MethodPost, "/auth/user", strings.NewReader(body))
			recorder := httptest.NewRecorder()

			handlerFor(keycloakURL).Register(recorder, request)

			if recorder.Code != tt.wantCode {
				t.Fatalf("status %d, want %d (body %s)", recorder.Code, tt.wantCode, recorder.Body.String())
			}
			if tt.wantErr == "" {
				return
			}
			answer := readError(t, recorder)
			if answer.Error != tt.wantErr {
				t.Errorf("error %q, want %q", answer.Error, tt.wantErr)
			}
			// Keycloak's own text names accounts and the realm's setup: only the log gets it
			if strings.Contains(answer.Message, "User exists with") || strings.Contains(answer.Message, "status:") {
				t.Errorf("message %q passes on Keycloak's answer", answer.Message)
			}
		})
	}
}
