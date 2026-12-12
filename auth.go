package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// The wizard is for administrators only. With users configured
// (WIZARD_USERS or WIZARD_HTPASSWD) it requires HTTP basic auth itself.
// Otherwise it expects a reverse proxy to authenticate and takes the user
// name from WIZARD_USER_HEADER or the forwarded basic auth header. The user
// name is recorded with every change.

const authCacheLifetime = 10 * time.Minute

type userKey struct{}

type authenticator struct {
	users  map[string][]byte
	decoy  []byte // a configured hash, only used to equalize timing
	header string

	mu    sync.Mutex
	cache map[[32]byte]time.Time
}

func newAuthenticator(users, htpasswdFile, header string) (*authenticator, error) {
	a := &authenticator{users: map[string][]byte{}, header: header, cache: map[[32]byte]time.Time{}}
	add := func(line, origin string) error {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			return nil
		}
		name, hash, ok := strings.Cut(line, ":")
		if !ok || name == "" {
			return fmt.Errorf("%s: expected user:hash", origin)
		}
		if _, err := bcrypt.Cost([]byte(hash)); err != nil {
			return fmt.Errorf("%s: user %s: only bcrypt hashes are supported (htpasswd -B): %w", origin, name, err)
		}
		a.users[name] = []byte(hash)
		return nil
	}
	for _, entry := range strings.Split(users, ",") {
		if err := add(entry, "WIZARD_USERS"); err != nil {
			return nil, err
		}
	}
	if htpasswdFile != "" {
		f, err := os.Open(htpasswdFile)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			if err := add(scanner.Text(), htpasswdFile); err != nil {
				return nil, err
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
	}
	for _, hash := range a.users {
		a.decoy = hash
		break
	}
	return a, nil
}

func (a *authenticator) enabled() bool { return len(a.users) > 0 }

func (a *authenticator) check(user, password string) bool {
	hash, ok := a.users[user]
	if !ok {
		// spend the same time as for a known user, so that response times do
		// not reveal which user names exist
		if a.decoy != nil {
			_ = bcrypt.CompareHashAndPassword(a.decoy, []byte(password))
		}
		return false
	}
	key := sha256.Sum256([]byte(user + "\x00" + password + "\x00" + string(hash)))
	a.mu.Lock()
	valid := time.Since(a.cache[key]) < authCacheLifetime
	a.mu.Unlock()
	if valid {
		return true
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		return false
	}
	a.mu.Lock()
	a.cache[key] = time.Now()
	a.mu.Unlock()
	return true
}

func (a *authenticator) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" || r.URL.Path == "/prometheus" {
			next.ServeHTTP(w, r)
			return
		}
		user := ""
		if a.enabled() {
			name, password, ok := r.BasicAuth()
			if !ok || !a.check(name, password) {
				w.Header().Set("WWW-Authenticate", `Basic realm="MetricQ Wizard", charset="UTF-8"`)
				http.Error(w, "authentication required", http.StatusUnauthorized)
				return
			}
			user = name
		} else {
			if a.header != "" {
				user = strings.TrimSpace(r.Header.Get(a.header))
			}
			if user == "" {
				// a proxy doing basic auth forwards the header
				user, _, _ = r.BasicAuth()
			}
		}
		if user == "" {
			user = "anonymous"
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	})
}

// handleSession answers who is logged in. It is cheap and behind the
// authentication, so the browser asks it when a request failed without an
// answer: a redirect here means the login of an authenticating proxy expired.
func handleSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"user": userFrom(r)})
}

func userFrom(r *http.Request) string {
	if user, ok := r.Context().Value(userKey{}).(string); ok {
		return user
	}
	return "anonymous"
}
