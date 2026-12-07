package gopodder

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
)

// generateCSRFToken derives the token from the session ID. The session ID is a
// secret only the logged-in browser has, so no server-side key is needed and
// tokens stay valid across restarts and instances.
func generateCSRFToken(sessionID string) string {
	sum := sha256.Sum256([]byte("csrf:" + sessionID))
	return hex.EncodeToString(sum[:])
}

func validCSRFToken(token, sessionID string) bool {
	expected := generateCSRFToken(sessionID)
	return hmac.Equal([]byte(token), []byte(expected))
}

func csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if hasAPIPrefix(r.URL.Path) || r.URL.Path == "/login" || r.URL.Path == "/setup" || r.URL.Path == "/register" {
				next.ServeHTTP(w, r)
				return
			}

			cookie, err := r.Cookie("web_session")
			if err != nil || cookie.Value == "" {
				next.ServeHTTP(w, r)
				return
			}

			token := cmp.Or(r.FormValue("csrf_token"), r.Header.Get("X-CSRF-Token"))
			if !validCSRFToken(token, cookie.Value) {
				http.Error(w, "invalid csrf token", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
