package handlers

import (
	"errors"
	"net/http"

	"github.com/humoroushorse/go_auth/internal/service/auth"
)

// failure is an error answer: the status, the code a client branches on, and text fit to show.
type failure struct {
	status  int
	code    string
	message string
}

var unavailable = failure{http.StatusServiceUnavailable, "auth_unavailable",
	"Signing in and registering are unavailable right now. Try again in a few minutes."}

// loginFailure: a wrong password stays a 401, and Keycloak being down is a 503, so an outage doesn't
// read as a wrong password.
func loginFailure(err error) failure {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		return failure{http.StatusUnauthorized, "invalid_credentials", "Invalid username or password"}
	case errors.Is(err, auth.ErrUnavailable):
		return unavailable
	default:
		return failure{http.StatusInternalServerError, "login_failed", "Login failed"}
	}
}

// registerFailure names what to change; Keycloak's own text stays in the log.
func registerFailure(err error) failure {
	switch {
	case errors.Is(err, auth.ErrUsernameTaken):
		return failure{http.StatusConflict, "username_taken", "That username is taken"}
	case errors.Is(err, auth.ErrEmailTaken):
		return failure{http.StatusConflict, "email_taken", "An account already uses that email"}
	case errors.Is(err, auth.ErrUserExists):
		return failure{http.StatusConflict, "user_exists", "An account already uses that username or email"}
	case errors.Is(err, auth.ErrWeakPassword):
		return failure{http.StatusBadRequest, "weak_password", "The password doesn't meet the password rules"}
	case errors.Is(err, auth.ErrUserRejected):
		return failure{http.StatusBadRequest, "invalid_user", "The account details weren't accepted"}
	case errors.Is(err, auth.ErrUnavailable):
		return unavailable
	default:
		return failure{http.StatusInternalServerError, "registration_failed", "Registration failed"}
	}
}
