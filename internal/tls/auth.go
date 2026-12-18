package tls

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// MultiUserAuthMiddleware adds basic authentication with multiple users to an HTTP handler.
func MultiUserAuthMiddleware(next http.Handler, users map[string]string) http.Handler {
	checks := make(chan struct{}, 4)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()

		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="`+BasicAuthRealm+`"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		storedPassword, userExists := users[user]
		valid := false
		if hash, hashed := strings.CutPrefix(storedPassword, "{bcrypt}"); hashed {
			select {
			case checks <- struct{}{}:
				valid = len(pass) <= 72 && bcrypt.CompareHashAndPassword([]byte(hash), []byte(pass)) == nil
				<-checks
			default:
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
		} else {
			// Compare fixed-length digests for legacy plaintext entries.
			expected, actual := sha256.Sum256([]byte(storedPassword)), sha256.Sum256([]byte(pass))
			valid = subtle.ConstantTimeCompare(expected[:], actual[:]) == 1
		}
		if !userExists || !valid {
			w.Header().Set("WWW-Authenticate", `Basic realm="`+BasicAuthRealm+`"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	})
}
