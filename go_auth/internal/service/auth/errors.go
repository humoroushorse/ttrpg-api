package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// The failures the handlers answer with their own status and fixed text. Each comes wrapped with
// Keycloak's answer, which is for the log only: it can name accounts and the realm's setup.
var (
	// ErrInvalidCredentials: Keycloak refused the username and password, or the account is disabled
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrUsernameTaken      = errors.New("username taken")
	ErrEmailTaken         = errors.New("email taken")
	// ErrUserExists: a conflict whose message names neither the username nor the email alone
	ErrUserExists = errors.New("user exists")
	// ErrWeakPassword: the realm's password policy refused the password
	ErrWeakPassword = errors.New("password refused")
	ErrUserRejected = errors.New("user refused")
	// ErrUnavailable: Keycloak couldn't be reached, timed out, or answered 5xx
	ErrUnavailable = errors.New("keycloak unavailable")
	// errRefused: any other refusal, which is our setup (a wrong client secret, a missing realm)
	errRefused = errors.New("keycloak refused the request")
)

// keycloakError is what says which error a Keycloak error body is: the token endpoint's
// {"error": "invalid_grant"}, the admin API's {"errorMessage": "User exists with same username"}
// or {"field": "password", "errorMessage": "invalidPasswordMinLengthMessage"}.
type keycloakError struct {
	Error        string `json:"error"`
	ErrorMessage string `json:"errorMessage"`
	Field        string `json:"field"`
}

func readKeycloakError(body []byte) keycloakError {
	var e keycloakError
	// not JSON: the zero value, which classifies by status alone
	_ = json.Unmarshal(body, &e)
	return e
}

// failed wraps kind with what failed and Keycloak's answer.
func failed(kind error, what string, status int, body []byte) error {
	return fmt.Errorf("%s: %w: %s (status: %d)", what, kind, strings.TrimSpace(string(body)), status)
}

// unreachable wraps a request that got no answer (refused, timed out) or whose answer couldn't be read.
func unreachable(what string, err error) error {
	return fmt.Errorf("%s: %w: %v", what, ErrUnavailable, err)
}

// tokenError classifies a failed password grant.
func tokenError(status int, body []byte) error {
	switch {
	case status >= http.StatusInternalServerError:
		return ErrUnavailable
	case readKeycloakError(body).Error == "invalid_grant":
		return ErrInvalidCredentials
	default:
		return errRefused
	}
}

// createUserError classifies a failed user creation.
func createUserError(status int, body []byte) error {
	e := readKeycloakError(body)
	message := strings.ToLower(e.ErrorMessage)
	switch {
	case status >= http.StatusInternalServerError:
		return ErrUnavailable
	case status == http.StatusConflict:
		username, email := strings.Contains(message, "username"), strings.Contains(message, "email")
		switch {
		case username && !email:
			return ErrUsernameTaken
		case email && !username:
			return ErrEmailTaken
		default:
			return ErrUserExists
		}
	case status == http.StatusBadRequest && passwordRefused(e):
		return ErrWeakPassword
	case status == http.StatusBadRequest:
		return ErrUserRejected
	default:
		return errRefused
	}
}

// passwordRefused: Keycloak names its password policy messages invalidPassword...
func passwordRefused(e keycloakError) bool {
	return e.Field == "password" || strings.HasPrefix(e.ErrorMessage, "invalidPassword") ||
		strings.HasPrefix(e.Error, "invalidPassword") || strings.Contains(strings.ToLower(e.ErrorMessage), "password policy")
}
